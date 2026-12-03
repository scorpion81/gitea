// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package v29

import (
	"context"

	"gitea.dev/modelmigration/base"
	"gitea.dev/modules/timeutil"
)

func AddPushMirrorSSHKey(_ctx context.Context, engine base.EngineMigration) error {
	type PushMirrorSSHKey struct {
		ID                  int64              `xorm:"pk autoincr"`
		RepoID              int64              `xorm:"INDEX UNIQUE(repo_id_name) NOT NULL"`
		Name                string             `xorm:"VARCHAR(255) UNIQUE(repo_id_name) NOT NULL"`
		EncryptedPrivateKey string             `xorm:"TEXT NOT NULL"`
		PublicKey           string             `xorm:"TEXT NOT NULL"`
		Fingerprint         string             `xorm:"VARCHAR(128) NOT NULL"`
		CreatedUnix         timeutil.TimeStamp `xorm:"created"`
	}
	type PushMirror struct {
		SSHKeyID int64 `xorm:"DEFAULT 0 INDEX"`
	}
	return engine.Sync(new(PushMirrorSSHKey), new(PushMirror))
}
