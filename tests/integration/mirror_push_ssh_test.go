// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package integration

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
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

		// The integration SSH listener binds localhost through IPv4 on this
		// test setup. Use that address explicitly instead of allowing the
		// resolver to select ::1, and permit loopback in the migration policy.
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

			host := "127.0.0.1"
			port := strconv.Itoa(setting.SSH.ListenPort)
			remote := fmt.Sprintf("ssh://git@%s/%s/%s.git",
				net.JoinHostPort(host, port), url.PathEscape(user.Name), url.PathEscape(targetRepo.Name))

			testCreatePushMirror(t, session, user.Name, sourceRepo.Name, remote, "", "", "0")
			mirrors, _, err := repo_model.GetPushMirrorsByRepoID(t.Context(), sourceRepo.ID, db.ListOptions{})
			require.NoError(t, err)
			require.Len(t, mirrors, 1)

			// An unknown server host key must fail closed before authentication.
			assert.False(t, mirror_service.SyncPushMirror(t.Context(), mirrors[0].ID),
				"SSH push must reject an unknown host key")

			// HostKeyAlias replaces the lookup name entirely, including the
			// normal non-default-port decoration. Therefore known_hosts must
			// contain the plain alias, not [host]:port.
			knownHost := host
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
				t.Logf("Adding SSH server host key: file=%s type=%s fingerprint=%s", hostKeyFile, publicKey.Type(), gossh.FingerprintSHA256(publicKey))
				knownHostLines = append(knownHostLines,
					knownHost+" "+strings.TrimSpace(string(gossh.MarshalAuthorizedKey(publicKey))))
			}
			require.NotEmpty(t, knownHostLines, "embedded SSH server host keys must be available")
			require.NoError(t, os.WriteFile(knownHosts, []byte(strings.Join(knownHostLines, "\n")+"\n"), 0o600))
			knownHostsContent, err := os.ReadFile(knownHosts)
			require.NoError(t, err)
			t.Logf("SSH trust diagnostics: gitHome=%s setting.Git.HomePath=%s known_hosts=%s content=%q", gitHome, setting.Git.HomePath, knownHosts, string(knownHostsContent))
			sshConfig := exec.Command("ssh", "-G", "-F", "none", "-o", "HostKeyAlias="+knownHost, "git@"+host)
			sshConfig.Env = append(os.Environ(), "HOME="+setting.Git.HomePath)
			sshConfigOutput, sshConfigErr := sshConfig.CombinedOutput()
			require.NoError(t, sshConfigErr, "ssh -G should resolve the isolated SSH configuration: %s", sshConfigOutput)
			for _, line := range strings.Split(string(sshConfigOutput), "\\n") {
				if strings.HasPrefix(line, "userknownhostsfile ") {
					t.Logf("OpenSSH effective known-hosts setting: %s", line)
				}
			}
			keyLookup := exec.Command("ssh-keygen", "-F", knownHost, "-f", knownHosts)
			keyLookupOutput, keyLookupErr := keyLookup.CombinedOutput()
			t.Logf("ssh-keygen known-host lookup: err=%v output=%s", keyLookupErr, keyLookupOutput)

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
		})
	})
}
