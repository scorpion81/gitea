// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package integration

import (
	"fmt"
	"net/url"
	"sync"
	"testing"

	repo_model "gitea.dev/models/repo"
	"gitea.dev/models/unittest"

	"github.com/stretchr/testify/require"
)

func TestPushMirrorSSHKeyConcurrentCreateAndUpdateAgainstDelete(t *testing.T) {
	onGiteaRun(t, func(t *testing.T, _ *url.URL) {
		require.NoError(t, unittest.PrepareTestDatabase())

		for i := range 20 {
			key := &repo_model.PushMirrorSSHKey{
				RepoID:              1,
				Name:                fmt.Sprintf("db-concurrent-%d", i),
				EncryptedPrivateKey: "gitea-ssh-private-key:v1:encrypted",
				PublicKey:           "ssh-ed25519 AAAATEST",
				Fingerprint:         fmt.Sprintf("SHA256:db-concurrent-%d", i),
			}
			require.NoError(t, repo_model.CreatePushMirrorSSHKey(t.Context(), key))

			mirror := &repo_model.PushMirror{
				RepoID:     1,
				RemoteName: fmt.Sprintf("db-concurrent-create-%d", i),
				SSHKeyID:   key.ID,
			}
			start := make(chan struct{})
			var wg sync.WaitGroup
			var createErr, deleteErr error
			var deleted int64
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				createErr = repo_model.CreatePushMirror(t.Context(), mirror)
			}()
			go func() {
				defer wg.Done()
				<-start
				deleted, deleteErr = repo_model.DeletePushMirrorSSHKey(t.Context(), 1, key.ID)
			}()
			close(start)
			wg.Wait()

			_, keyErr := repo_model.GetPushMirrorSSHKeyByID(t.Context(), 1, key.ID)
			_, mirrorErr := repo_model.GetRepoPushMirrorByRemoteName(t.Context(), 1, mirror.RemoteName)
			switch {
			case createErr == nil:
				require.Error(t, deleteErr)
				require.Zero(t, deleted)
				require.NoError(t, keyErr)
				require.NoError(t, mirrorErr)
			case deleteErr == nil:
				require.EqualValues(t, 1, deleted)
				require.Error(t, keyErr)
				require.Error(t, mirrorErr)
			default:
				require.NoError(t, keyErr)
				require.Error(t, mirrorErr)
			}

			updateKey := &repo_model.PushMirrorSSHKey{
				RepoID:              1,
				Name:                fmt.Sprintf("db-concurrent-update-%d", i),
				EncryptedPrivateKey: "gitea-ssh-private-key:v1:encrypted",
				PublicKey:           "ssh-ed25519 AAAATEST",
				Fingerprint:         fmt.Sprintf("SHA256:db-concurrent-update-%d", i),
			}
			require.NoError(t, repo_model.CreatePushMirrorSSHKey(t.Context(), updateKey))
			updateMirror := &repo_model.PushMirror{
				RepoID:     1,
				RemoteName: fmt.Sprintf("db-concurrent-update-mirror-%d", i),
			}
			require.NoError(t, repo_model.CreatePushMirror(t.Context(), updateMirror))
			updatedMirror := &repo_model.PushMirror{ID: updateMirror.ID, SSHKeyID: updateKey.ID}

			start = make(chan struct{})
			var updateErr error
			deleted = 0
			deleteErr = nil
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				updateErr = repo_model.UpdatePushMirrorSettings(t.Context(), 1, updatedMirror)
			}()
			go func() {
				defer wg.Done()
				<-start
				deleted, deleteErr = repo_model.DeletePushMirrorSSHKey(t.Context(), 1, updateKey.ID)
			}()
			close(start)
			wg.Wait()

			storedMirror, mirrorErr := repo_model.GetRepoPushMirrorByRemoteName(t.Context(), 1, updateMirror.RemoteName)
			require.NoError(t, mirrorErr)
			_, keyErr = repo_model.GetPushMirrorSSHKeyByID(t.Context(), 1, updateKey.ID)
			switch {
			case updateErr == nil:
				require.Error(t, deleteErr)
				require.Zero(t, deleted)
				require.NoError(t, keyErr)
				require.Equal(t, updateKey.ID, storedMirror.SSHKeyID)
			case deleteErr == nil:
				require.EqualValues(t, 1, deleted)
				require.Error(t, keyErr)
				require.Zero(t, storedMirror.SSHKeyID)
			default:
				require.NoError(t, keyErr)
				require.Zero(t, storedMirror.SSHKeyID)
			}
		}
	})
}
