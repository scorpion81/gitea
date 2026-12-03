// Copyright 2021 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package mirror

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	audit_model "gitea.dev/models/audit"
	"gitea.dev/models/db"
	pull_model "gitea.dev/models/pull"
	repo_model "gitea.dev/models/repo"
	"gitea.dev/modules/git"
	"gitea.dev/modules/git/gitrepo"
	"gitea.dev/modules/lfs"
	"gitea.dev/modules/log"
	"gitea.dev/modules/process"
	"gitea.dev/modules/repository"
	"gitea.dev/modules/setting"
	"gitea.dev/modules/secret"
	"gitea.dev/modules/timeutil"
	"gitea.dev/modules/util"
	"gitea.dev/services/audit"
	"gitea.dev/services/migrations"
	repo_service "gitea.dev/services/repository"
)

var stripExitStatus = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`exit status \d+ - `)
})

// AddPushMirrorRemote registers the push mirror remote.
func AddPushMirrorRemote(ctx context.Context, m *repo_model.PushMirror, addr string) (retErr error) {
	defer func() {
		if retErr != nil {
			if err := repo_model.DeleteRepoPushMirrorByID(ctx, m.RepoID, m.ID); err != nil {
				log.Error("DeletePushMirrorByID %v", err)
			}
		}
	}()
	addRemoteAndConfig := func(storageRepo git.RepositoryFacade, addr string) error {
		if err := git.ManagedRemoteAdd(ctx, storageRepo, m.RemoteName, addr, git.RemoteOptionMirrorPush); err != nil {
			return err
		}
		if err := git.ManagedConfigAdd(ctx, storageRepo, "remote."+m.RemoteName+".push", "+refs/heads/*:refs/heads/*"); err != nil {
			return err
		}
		return git.ManagedConfigAdd(ctx, storageRepo, "remote."+m.RemoteName+".push", "+refs/tags/*:refs/tags/*")
	}

	if err := addRemoteAndConfig(m.Repo.CodeStorageRepo(), addr); err != nil {
		return err
	}

	if repo_service.HasWiki(ctx, m.Repo) {
		wikiRemoteURL := repository.WikiRemoteURL(ctx, addr)
		if len(wikiRemoteURL) > 0 {
			if err := addRemoteAndConfig(m.Repo.WikiStorageRepo(), wikiRemoteURL); err != nil {
				return err
			}
		}
	}

	return nil
}

// RemovePushMirrorRemote removes the push mirror remote.
func RemovePushMirrorRemote(ctx context.Context, m *repo_model.PushMirror) error {
	_ = m.GetRepository(ctx)
	if err := git.ManagedRemoteRemove(ctx, m.Repo, m.RemoteName); err != nil && !git.IsRemoteNotExistError(err) {
		return err
	}

	if repo_service.HasWiki(ctx, m.Repo) {
		if err := git.ManagedRemoteRemove(ctx, m.Repo.WikiStorageRepo(), m.RemoteName); err != nil {
			// The wiki remote may not exist
			log.Warn("Wiki Remote[%d] could not be removed: %v", m.ID, err)
		}
	}

	return nil
}

// DeleteRepoPushMirrorByID removes the push mirror's git remotes, deletes the push mirror record
// and records the audit event. The web UI and the API share it.
func DeleteRepoPushMirrorByID(ctx context.Context, repoID, pushMirrorID int64) error {
	pushMirror, err := repo_model.GetPushMirrorByRepoID(ctx, repoID, pushMirrorID)
	if err != nil {
		return err
	}
	if err := RemovePushMirrorRemote(ctx, pushMirror); err != nil {
		return fmt.Errorf("RemovePushMirrorRemote: %w", err)
	}

	if err := repo_model.DeleteRepoPushMirrorByID(ctx, pushMirror.RepoID, pushMirror.ID); err != nil {
		return fmt.Errorf("DeletePushMirrors: %w", err)
	}

	audit.Record(ctx, audit_model.RepositoryMirrorPushRemove, pushMirror.GetRepository(ctx), "mirror_id", pushMirror.ID, "remote_address", pushMirror.RemoteAddress)
	return nil
}

// SyncPushMirror starts the sync of the push mirror and schedules the next run.
func SyncPushMirror(ctx context.Context, mirrorID int64) bool {
	log.Trace("SyncPushMirror [mirror: %d]", mirrorID)
	defer func() {
		err := recover()
		if err == nil {
			return
		}
		// There was a panic whilst syncPushMirror...
		log.Error("PANIC whilst syncPushMirror[%d] Panic: %v\nStacktrace: %s", mirrorID, err, log.Stack(2))
	}()

	// TODO: Handle "!exist" better
	m, exist, err := db.GetByID[repo_model.PushMirror](ctx, mirrorID)
	if err != nil || !exist {
		log.Error("GetPushMirrorByID [%d]: %v", mirrorID, err)
		return false
	}

	_ = m.GetRepository(ctx)

	m.LastError = ""

	ctx, _, finished := process.GetManager().AddContext(ctx, fmt.Sprintf("Syncing PushMirror %s/%s to %s", m.Repo.OwnerName, m.Repo.Name, m.RemoteName))
	defer finished()

	log.Trace("SyncPushMirror [mirror: %d][repo: %-v]: Running Sync", m.ID, m.Repo)
	err = runPushSync(ctx, m)
	if err != nil {
		err = util.SanitizeErrorCredentialURLs(err)
		log.Error("SyncPushMirror [mirror: %d][repo: %-v]: %v", m.ID, m.Repo, err)
		m.LastError = stripExitStatus().ReplaceAllLiteralString(err.Error(), "")
	}

	m.LastUpdateUnix = timeutil.TimeStampNow()

	if err := repo_model.UpdatePushMirrorSyncStatus(ctx, m); err != nil {
		log.Error("UpdatePushMirrorSyncStatus [%d]: %v", m.ID, err)
		return false
	}

	log.Trace("SyncPushMirror [mirror: %d][repo: %-v]: Finished", m.ID, m.Repo)

	return err == nil
}


func newValidatedPushRemoteName() (string, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return "gitea-validated-" + hex.EncodeToString(random[:]), nil
}

func runPushSync(ctx context.Context, m *repo_model.PushMirror) error {
	timeout := time.Duration(setting.Git.Timeout.Mirror) * time.Second

	performPush := func(storageRepo gitrepo.RepositoryFacade, excludeRefs []string) error {
		remoteURL, err := git.ParseRemotePushAddressURL(ctx, storageRepo, m.RemoteName)
		if err != nil {
			return fmt.Errorf("ParseRemotePushAddressURL failed: %w", err)
		}
		// Re-validate every sync, the allow/block lists may have changed since
		// the mirror was added. For SSH, retain the exact checked IP and pass it
		// to OpenSSH so it does not resolve the hostname a second time.
		var checkedIPs []netip.Addr
		var selectedIdentityPath string
		switch remoteURL.URL.Scheme {
		case "http", "https", "git":
			if err := migrations.IsPushMirrorURLAllowed(remoteURL.String(), nil); err != nil {
				return fmt.Errorf("remote address is not allowed: %w", err)
			}
		case "ssh":
			checkedIPs, err = migrations.ResolvePushMirrorSSHHost(ctx, remoteURL.String())
			if err != nil {
				return fmt.Errorf("remote address is not allowed: %w", err)
			}
			if len(checkedIPs) == 0 {
				return fmt.Errorf("remote address is not allowed: no checked SSH addresses returned")
			}
		case "file":
			localPath := remoteURL.URL.Host + remoteURL.URL.Path
			if !filepath.IsAbs(localPath) {
				return fmt.Errorf("local push mirror path must be absolute")
			}
			isDir, err := util.IsDir(localPath)
			if err != nil {
				return fmt.Errorf("check local push mirror path: %w", err)
			}
			if !isDir {
				return fmt.Errorf("local push mirror path is not a directory")
			}
		default:
			return fmt.Errorf("unsupported push mirror URL scheme %q", remoteURL.URL.Scheme)
		}

		if m.SSHKeyID != 0 {
			if remoteURL.URL.Scheme != "ssh" {
				return fmt.Errorf("an SSH identity can only be used with an SSH push-mirror URL")
			}
			identity, err := repo_model.GetPushMirrorSSHKeyByID(ctx, m.RepoID, m.SSHKeyID)
			if err != nil {
				return fmt.Errorf("load selected push-mirror SSH identity: %w", err)
			}
			if !setting.SecretKeyIsSet || setting.SecretKey == "" {
				return fmt.Errorf("cannot use push-mirror SSH identity without configured SECRET_KEY")
			}
			privateKey, err := secret.DecryptSSHPrivateKey(setting.SecretKey, identity.EncryptedPrivateKey)
			if err != nil {
				return fmt.Errorf("decrypt selected push-mirror SSH identity: %w", err)
			}
			identityFile, err := os.CreateTemp("", "gitea-push-mirror-ssh-*")
			if err != nil {
				return fmt.Errorf("create temporary SSH identity file: %w", err)
			}
			selectedIdentityPath = identityFile.Name()
			if _, err := identityFile.WriteString(privateKey); err != nil {
					_ = identityFile.Close()
					_ = os.Remove(selectedIdentityPath)
					return fmt.Errorf("write temporary SSH identity file: %w", err)
			}
			if err := identityFile.Chmod(0o600); err != nil {
				_ = identityFile.Close()
				_ = os.Remove(selectedIdentityPath)
				return fmt.Errorf("secure temporary SSH identity file: %w", err)
			}
			if err := identityFile.Close(); err != nil {
				_ = os.Remove(selectedIdentityPath)
				return fmt.Errorf("close temporary SSH identity file: %w", err)
			}
			defer os.Remove(selectedIdentityPath)
		}

		// Use a fresh temporary remote with only the URL checked above. This
		// prevents Git from selecting a different pushurl from the stored remote.
		pushRemoteName, err := newValidatedPushRemoteName()
		if err != nil {
			return fmt.Errorf("create validated push remote name: %w", err)
		}
		if err := git.ManagedRemoteAdd(ctx, storageRepo, pushRemoteName, remoteURL.String(), git.RemoteOptionMirrorPush); err != nil {
			return fmt.Errorf("create validated push remote: %w", err)
		}
		// Push mirrors intentionally publish branches and tags only. Preserve
		// the managed remote's explicit refspec scope on the isolated remote;
		// otherwise --mirror would also publish internal refs such as refs/pull.
		for _, refspec := range []string{
			"+refs/heads/*:refs/heads/*",
			"+refs/tags/*:refs/tags/*",
		} {
			if err := git.ManagedConfigAdd(ctx, storageRepo, "remote."+pushRemoteName+".push", refspec); err != nil {
				_ = git.ManagedRemoteRemove(context.Background(), storageRepo, pushRemoteName)
				return fmt.Errorf("configure validated push remote refspec: %w", err)
			}
		}
		defer func() {
			if err := git.ManagedRemoteRemove(context.Background(), storageRepo, pushRemoteName); err != nil {
				log.Error("Remove validated push remote %s: %v", pushRemoteName, err)
			}
		}()

		var pushEnv []string
		var pushSSH func() error
		if remoteURL.URL.Scheme == "ssh" {
			pushSSH = func() error {
				return pushWithSSHAddresses(checkedIPs, func(checkedIP netip.Addr) error {
					sshCommand, err := buildPushMirrorSSHCommandWithIdentity(remoteURL.String(), checkedIP, filepath.Join(setting.Git.HomePath, ".ssh"), filepath.Join(setting.Git.HomePath, ".ssh", "known_hosts"), selectedIdentityPath)
					if err != nil {
						return fmt.Errorf("build SSH push command for %s: %w", checkedIP, err)
					}
					pushEnv = pushMirrorSSHEnvironment(sshCommand)
					return git.PushToExternal(ctx, storageRepo, git.PushOptions{
						Remote:        pushRemoteName,
						Force:         true,
						Mirror:        true,
						MirrorExclude: excludeRefs,
						Env:           pushEnv,
						Timeout:       timeout,
					})
				})
			}
		}

		if setting.LFS.StartServer && remoteURL.URL.Scheme != "ssh" {
			log.Trace("SyncMirrors [repo: %-v]: syncing LFS objects...", m.Repo)

			gitRepo, err := git.OpenRepository(ctx, storageRepo)
			if err != nil {
				return fmt.Errorf("OpenRepository failed: %w", err)
			}
			defer gitRepo.Close()

			lfsClient, err := lfs.NewClientFromEndpoint(remoteURL.String(), "", migrations.NewMigrationHTTPTransport())
			if err != nil {
				return fmt.Errorf("NewClientFromEndpoint failed: %w", err)
			}
			if err := pushAllLFSObjects(ctx, gitRepo, lfsClient); err != nil {
				return fmt.Errorf("pushAllLFSObjects failed: %w", err)
			}
		}

		log.Trace("Pushing mirror %d repo %s to remote %s", m.ID, storageRepo.LogString(), m.RemoteName)

		if pushSSH != nil {
			if err := pushSSH(); err != nil {
				return fmt.Errorf("PushToExternal failed: %w", err)
			}
			return nil
		}

		if err := git.PushToExternal(ctx, storageRepo, git.PushOptions{
			Remote:        pushRemoteName,
			Force:         true,
			Mirror:        true,
			MirrorExclude: excludeRefs,
			Env:           pushEnv,
			Timeout:       timeout,
		}); err != nil {
			return fmt.Errorf("PushToExternal failed: %w", err)
		}

		return nil
	}

	queueRefs, err := pull_model.GetMergeQueueGroupRefs(ctx, m.Repo.ID)
	if err != nil {
		return fmt.Errorf("GetMergeQueueGroupRefs failed: %w", err)
	}
	if err := performPush(m.Repo.CodeStorageRepo(), queueRefs); err != nil {
		return fmt.Errorf("performPush(code) failed: %w", err)
	}

	if repo_service.HasWiki(ctx, m.Repo) {
		err := performPush(m.Repo.WikiStorageRepo(), nil)
		if err != nil && !errors.Is(err, util.ErrNotExist) {
			return fmt.Errorf("performPush(wiki) failed: %w", err)
		}
	}

	return nil
}

func pushAllLFSObjects(ctx context.Context, gitRepo *git.Repository, lfsClient lfs.Client) error {
	contentStore := lfs.NewContentStore()

	pointerChan := make(chan lfs.PointerBlob)
	errChan := make(chan error, 1)
	go func() {
		errChan <- lfs.SearchPointerBlobs(ctx, gitRepo, pointerChan)
	}()

	uploadObjects := func(pointers []lfs.Pointer) error {
		err := lfsClient.Upload(ctx, pointers, func(p lfs.Pointer, objectError error) (io.ReadCloser, error) {
			if objectError != nil {
				return nil, objectError
			}

			content, err := contentStore.Get(p)
			if err != nil {
				log.Error("Error reading LFS object %v: %v", p, err)
			}
			return content, err
		})
		if err != nil {
			select {
			case <-ctx.Done():
				return nil
			default:
			}
		}
		return err
	}

	var batch []lfs.Pointer
	for pointerBlob := range pointerChan {
		exists, err := contentStore.Exists(pointerBlob.Pointer)
		if err != nil {
			log.Error("Error checking if LFS object %v exists: %v", pointerBlob.Pointer, err)
			return err
		}
		if !exists {
			log.Trace("Skipping missing LFS object %v", pointerBlob.Pointer)
			continue
		}

		batch = append(batch, pointerBlob.Pointer)
		if len(batch) >= lfsClient.BatchSize() {
			if err := uploadObjects(batch); err != nil {
				return err
			}
			batch = nil
		}
	}
	if len(batch) > 0 {
		if err := uploadObjects(batch); err != nil {
			return err
		}
	}

	err := <-errChan
	if err != nil {
		log.Error("Error enumerating LFS objects for repository: %v", err)
	}

	return err
}

func syncPushMirrorWithSyncOnCommit(ctx context.Context, repoID int64) {
	pushMirrors, err := repo_model.GetPushMirrorsSyncedOnCommit(ctx, repoID)
	if err != nil {
		log.Error("repo_model.GetPushMirrorsSyncedOnCommit failed: %v", err)
		return
	}

	for _, mirror := range pushMirrors {
		AddPushMirrorToQueue(mirror.ID)
	}
}
