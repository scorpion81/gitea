// Copyright 2021 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package repo_test

import (
	"testing"
	"time"

	"gitea.dev/models/db"
	repo_model "gitea.dev/models/repo"
	"gitea.dev/models/unittest"
	"gitea.dev/modules/timeutil"

	"github.com/stretchr/testify/assert"
)

func TestUpdatePushMirrorSettings(t *testing.T) {
	assert.NoError(t, unittest.PrepareTestDatabase())

	key := &repo_model.PushMirrorSSHKey{
		RepoID:              1,
		Name:                "settings-test",
		EncryptedPrivateKey: "gitea-ssh-private-key:v1:encrypted",
		PublicKey:           "ssh-ed25519 AAAATEST",
		Fingerprint:         "SHA256:settings-test",
	}
	assert.NoError(t, repo_model.CreatePushMirrorSSHKey(t.Context(), key))

	mirror := &repo_model.PushMirror{
		RepoID:     1,
		RemoteName: "test-update-settings",
		Interval:   time.Hour,
	}
	err := db.Insert(t.Context(), mirror)
	assert.NoError(t, err)

	mirror.Interval = 2 * time.Hour
	mirror.SSHKeyID = key.ID
	assert.NoError(t, repo_model.UpdatePushMirrorSettings(t.Context(), 1, mirror))

	updated, err := repo_model.GetPushMirrorByRepoID(t.Context(), 1, mirror.ID)
	assert.NoError(t, err)
	assert.Equal(t, 2*time.Hour, updated.Interval)
	assert.Equal(t, key.ID, updated.SSHKeyID)

	mirror.Interval = 3 * time.Hour
	mirror.SSHKeyID = key.ID
	assert.Error(t, repo_model.UpdatePushMirrorSettings(t.Context(), 2, mirror))

	updated, err = repo_model.GetPushMirrorByRepoID(t.Context(), 1, mirror.ID)
	assert.NoError(t, err)
	assert.Equal(t, 2*time.Hour, updated.Interval)
	assert.Equal(t, key.ID, updated.SSHKeyID)
}

func TestPushMirrorsIterate(t *testing.T) {
	assert.NoError(t, unittest.PrepareTestDatabase())

	now := timeutil.TimeStampNow()

	db.Insert(t.Context(), &repo_model.PushMirror{
		RemoteName:     "test-1",
		LastUpdateUnix: now,
		Interval:       1,
	})

	long, _ := time.ParseDuration("24h")
	for _, mirror := range []*repo_model.PushMirror{
		{RemoteName: "test-2", LastUpdateUnix: now, Interval: long},
		{RemoteName: "test-3", LastUpdateUnix: now, Interval: 0},
	} {
		db.Insert(t.Context(), mirror)
	}

	repo_model.PushMirrorsIterate(t.Context(), 1, func(idx int, bean any) error {
		m, ok := bean.(*repo_model.PushMirror)
		assert.True(t, ok)
		assert.Equal(t, "test-1", m.RemoteName)
		assert.Equal(t, m.RemoteName, m.GetRemoteName())
		return nil
	})
}
