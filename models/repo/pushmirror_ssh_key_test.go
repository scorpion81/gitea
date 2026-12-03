// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package repo_test

import (
	"testing"

	"gitea.dev/models/db"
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

	_, err = db.GetEngine(t.Context()).Delete(&repo_model.PushMirrorSSHKey{ID: key.ID, RepoID: 1})
	require.NoError(t, err)
}
