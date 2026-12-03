// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package integration

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	auth_model "gitea.dev/models/auth"
	"gitea.dev/models/db"
	repo_model "gitea.dev/models/repo"
	"gitea.dev/models/unittest"
	user_model "gitea.dev/models/user"
	"gitea.dev/modules/git"
	"gitea.dev/modules/setting"
	"gitea.dev/modules/test"
	mirror_service "gitea.dev/services/mirror"
	repo_service "gitea.dev/services/repository"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gossh "golang.org/x/crypto/ssh"
)

func TestMirrorPushSSH(t *testing.T) {
	onGiteaRun(t, func(t *testing.T, _ *url.URL) {
		_ = db.TruncateBeans(t.Context(), &repo_model.PushMirror{})

		user := unittest.AssertExistsAndLoadBean(t, &user_model.User{ID: 2})
		sourceRepo := unittest.AssertExistsAndLoadBean(t, &repo_model.Repository{ID: 1})
		targetRepo, err := repo_service.CreateRepositoryDirectly(t.Context(), user, user, repo_service.CreateRepoOptions{
			Name: "test-ssh-push-mirror",
		}, true)
		require.NoError(t, err)

		// Isolate OpenSSH's HOME so the test cannot use keys or known_hosts from
		// the developer's or CI runner's environment.
		gitHome := t.TempDir()
		restoreGitHome := test.MockVariableValue(&setting.Git.HomePath, gitHome)
		defer restoreGitHome()

		// Resolve localhost through the real system resolver. The integration
		// SSH listener is IPv4-only, so an IPv6 result (if returned first) also
		// exercises fallback to the next already-checked address.
		restoreAllowedHosts := test.MockVariableValue(&setting.Migrations.AllowedHostList, "loopback")
		defer restoreAllowedHosts()

		sshDir := filepath.Join(gitHome, ".ssh")
		require.NoError(t, os.MkdirAll(sshDir, 0o700))

		session := loginUser(t, user.Name)
		keyName := "push-mirror-test-key"
		ctx := NewAPITestContext(t, user.Name, sourceRepo.Name, auth_model.AccessTokenScopeWriteUser)
		withKeyFile(t, keyName, func(keyFile string) {
			t.Run("CreateUserKey", doAPICreateUserKey(ctx, keyName, keyFile))

			// OpenSSH's default identity search includes id_ecdsa. The production
			// command deliberately disables agents and external SSH config.
			privateKey, err := os.ReadFile(keyFile)
			require.NoError(t, err)
			identityFile := filepath.Join(sshDir, "id_ecdsa")
			require.NoError(t, os.WriteFile(identityFile, privateKey, 0o600))

			knownHosts := filepath.Join(sshDir, "known_hosts")
			require.NoError(t, os.WriteFile(knownHosts, nil, 0o600))

			host := "localhost"
			port := strconv.Itoa(setting.SSH.ListenPort)
			remote := fmt.Sprintf("ssh://git@%s/%s/%s.git",
				net.JoinHostPort(host, port), url.PathEscape(user.Name), url.PathEscape(targetRepo.Name))

			testCreatePushMirror(t, session, user.Name, sourceRepo.Name, remote, "", "", "0")
			mirrors, _, err := repo_model.GetPushMirrorsByRepoID(t.Context(), sourceRepo.ID, db.ListOptions{})
			require.NoError(t, err)
			require.Len(t, mirrors, 1)

			// The push URL, not the fetch URL, is the actual destination for
			// "git push". Make the fetch URL deliberately unusable to verify
			// that push-mirror validation and transport use the effective push URL.
			remoteConfig := "remote." + mirrors[0].RemoteName
			decoyRemote := "ssh://git@127.0.0.1:1/decoy/repo.git"
			require.NoError(t, git.ManagedConfigSet(t.Context(), sourceRepo.CodeStorageRepo(), remoteConfig+".url", decoyRemote))
			require.NoError(t, git.ManagedConfigAdd(t.Context(), sourceRepo.CodeStorageRepo(), remoteConfig+".pushurl", remote))

			// An unknown server host key must fail closed before authentication.
			assert.False(t, mirror_service.SyncPushMirror(t.Context(), mirrors[0].ID),
				"SSH push must reject an unknown host key")

			// HostKeyAlias replaces the lookup name entirely. Non-default
			// ports use OpenSSH's bracketed known_hosts identity.
			knownHost := fmt.Sprintf("[%s]:%s", host, port)
			var knownHostLines []string
			for _, hostKeyFile := range setting.SSH.ServerHostKeys {
				keyBytes, readErr := os.ReadFile(hostKeyFile)
				if readErr != nil {
					continue
				}
				signer, parseErr := gossh.ParsePrivateKey(keyBytes)
				if parseErr != nil {
					continue
				}
				publicKey := signer.PublicKey()
				knownHostLines = append(knownHostLines,
					knownHost+" "+strings.TrimSpace(string(gossh.MarshalAuthorizedKey(publicKey))))
			}
			require.NotEmpty(t, knownHostLines, "embedded SSH server host keys must be available")
			require.NoError(t, os.WriteFile(knownHosts, []byte(strings.Join(knownHostLines, "\n")+"\n"), 0o600))
			assert.True(t, mirror_service.SyncPushMirror(t.Context(), mirrors[0].ID),
				"SSH push should succeed with a trusted host key and registered user key")

			sourceGitRepo, err := git.OpenRepository(t.Context(), sourceRepo)
			require.NoError(t, err)
			defer sourceGitRepo.Close()
			targetGitRepo, err := git.OpenRepository(t.Context(), targetRepo)
			require.NoError(t, err)
			defer targetGitRepo.Close()

			sourceCommit, err := sourceGitRepo.GetBranchCommit(t.Context(), sourceRepo.DefaultBranch)
			require.NoError(t, err)
			targetCommit, err := targetGitRepo.GetBranchCommit(t.Context(), sourceRepo.DefaultBranch)
			require.NoError(t, err)
			assert.Equal(t, sourceCommit.ID, targetCommit.ID)

			// Git supports multiple push URLs, but this implementation deliberately
			// rejects them rather than allowing an unchecked secondary destination.
			require.NoError(t, git.ManagedConfigAdd(t.Context(), sourceRepo.CodeStorageRepo(), remoteConfig+".pushurl", decoyRemote))
			assert.False(t, mirror_service.SyncPushMirror(t.Context(), mirrors[0].ID),
				"SSH push must reject multiple configured push URLs")

			// URL rewrite rules are rejected as well: otherwise Git could rewrite
			// the checked URL to a different destination during the actual push.
			rewriteKey := "url.ssh://127.0.0.1:1/rewritten/.insteadOf"
			require.NoError(t, git.ManagedConfigAdd(t.Context(), sourceRepo.CodeStorageRepo(), rewriteKey, remote))
			_, err = git.ParseRemotePushAddressURL(t.Context(), sourceRepo.CodeStorageRepo(), mirrors[0].RemoteName)
			require.ErrorContains(t, err, "URL rewrite rules are not supported")
		})
	})
}
