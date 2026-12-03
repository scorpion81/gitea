// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package repo_test

import (
	"fmt"
	"sync"
	"testing"

	repo_model "gitea.dev/models/repo"
	"gitea.dev/models/unittest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPushMirrorSSHKeyRepositoryScope(t *testing.T) {
	require.NoError(t, unittest.PrepareTestDatabase())

	key := &repo_model.PushMirrorSSHKey{
		RepoID:              1,
		Name:                "backup",
		EncryptedPrivateKey: "gitea-ssh-private-key:v1:encrypted",
		PublicKey:           "ssh-ed25519 AAAATEST",
		Fingerprint:         "SHA256:test",
	}
	require.NoError(t, repo_model.CreatePushMirrorSSHKey(t.Context(), key))
	require.NotZero(t, key.ID)

	found, err := repo_model.GetPushMirrorSSHKeyByID(t.Context(), 1, key.ID)
	require.NoError(t, err)
	assert.Equal(t, key.Name, found.Name)
	assert.Equal(t, key.EncryptedPrivateKey, found.EncryptedPrivateKey)

	_, err = repo_model.GetPushMirrorSSHKeyByID(t.Context(), 2, key.ID)
	assert.Error(t, err)

	keys, err := repo_model.GetPushMirrorSSHKeysByRepoID(t.Context(), 1)
	require.NoError(t, err)
	assert.Contains(t, keys, found)

	mirror := &repo_model.PushMirror{RepoID: 1, RemoteName: "uses-backup-key", SSHKeyID: key.ID}
	require.NoError(t, repo_model.CreatePushMirror(t.Context(), mirror))

	_, err = repo_model.DeletePushMirrorSSHKey(t.Context(), 1, key.ID)
	require.ErrorIs(t, err, repo_model.ErrPushMirrorSSHKeyInUse)

	mirror.SSHKeyID = 0
	require.NoError(t, repo_model.UpdatePushMirrorSettings(t.Context(), 1, mirror))
	deleted, err := repo_model.DeletePushMirrorSSHKey(t.Context(), 1, key.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 1, deleted)
}

func TestPushMirrorSSHKeyConcurrentCreateAndDelete(t *testing.T) {
	require.NoError(t, unittest.PrepareTestDatabase())

	type operationResult struct {
		deleted int64
		err     error
	}

	// Race creation against deletion repeatedly. Either operation may win, or
	// SQLite may reject one transaction because the other holds a write lock.
	// What must never happen is a push mirror referencing a deleted identity.
	for i := range 20 {
		key := &repo_model.PushMirrorSSHKey{
			RepoID:              1,
			Name:                fmt.Sprintf("concurrent-%d", i),
			EncryptedPrivateKey: "gitea-ssh-private-key:v1:encrypted",
			PublicKey:           "ssh-ed25519 AAAATEST",
			Fingerprint:         fmt.Sprintf("SHA256:concurrent-%d", i),
		}
		require.NoError(t, repo_model.CreatePushMirrorSSHKey(t.Context(), key))

		mirror := &repo_model.PushMirror{
			RepoID:     1,
			RemoteName: fmt.Sprintf("concurrent-mirror-%d", i),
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
			require.NoError(t, deleteErr, "delete must not fail after create committed")
			require.ErrorIs(t, deleteErr, repo_model.ErrPushMirrorSSHKeyInUse)
			require.Zero(t, deleted)
			require.NoError(t, keyErr)
			require.NoError(t, mirrorErr)
		case deleteErr == nil:
			require.EqualValues(t, 1, deleted)
			require.Error(t, keyErr)
			require.Error(t, mirrorErr, "a mirror must not reference a deleted identity")
		default:
			// A lock/busy error may abort either competing transaction. In
			// that case neither operation may leave a dangling reference.
			require.NoError(t, keyErr, "identity must remain if neither operation committed")
			require.Error(t, mirrorErr, "mirror creation must not commit without its identity")
		}
	}
}

func TestCreatePushMirrorRejectsForeignSSHIdentity(t *testing.T) {
	require.NoError(t, unittest.PrepareTestDatabase())

	key := &repo_model.PushMirrorSSHKey{
		RepoID:              1,
		Name:                "owned-by-one",
		EncryptedPrivateKey: "gitea-ssh-private-key:v1:encrypted",
		PublicKey:           "ssh-ed25519 AAAATEST",
		Fingerprint:         "SHA256:foreign-test",
	}
	require.NoError(t, repo_model.CreatePushMirrorSSHKey(t.Context(), key))

	mirror := &repo_model.PushMirror{
		RepoID:     2,
		RemoteName: "foreign-key",
		SSHKeyID:   key.ID,
	}
	require.Error(t, repo_model.CreatePushMirror(t.Context(), mirror))
}
