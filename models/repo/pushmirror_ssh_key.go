// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package repo

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gitea.dev/models/db"
	"gitea.dev/modules/timeutil"
	"gitea.dev/modules/util"
	"gitea.dev/modules/setting"

	"xorm.io/builder"
	"xorm.io/xorm"
)

var ErrPushMirrorSSHKeyInUse = errors.New("push mirror SSH identity is used by a push mirror")

// PushMirrorSSHKey stores an SSH identity scoped to a single repository.
// The private key must only ever be stored in EncryptedPrivateKey.
type PushMirrorSSHKey struct {
	ID                  int64              `xorm:"pk autoincr"`
	RepoID              int64              `xorm:"INDEX UNIQUE(repo_id_name) NOT NULL"`
	Name                string             `xorm:"VARCHAR(255) UNIQUE(repo_id_name) NOT NULL"`
	EncryptedPrivateKey string             `xorm:"TEXT NOT NULL"`
	PublicKey           string             `xorm:"TEXT NOT NULL"`
	Fingerprint         string             `xorm:"VARCHAR(128) NOT NULL"`
	CreatedUnix         timeutil.TimeStamp `xorm:"created"`
}

func init() {
	db.RegisterModel(new(PushMirrorSSHKey))
}

// CreatePushMirrorSSHKey stores a new encrypted SSH identity.
func CreatePushMirrorSSHKey(ctx context.Context, key *PushMirrorSSHKey) error {
	if key == nil || key.RepoID <= 0 {
		return fmt.Errorf("invalid repository SSH identity")
	}
	key.Name = strings.TrimSpace(key.Name)
	if key.Name == "" || key.EncryptedPrivateKey == "" || key.PublicKey == "" || key.Fingerprint == "" {
		return fmt.Errorf("SSH identity name, encrypted private key, public key and fingerprint are required")
	}
	_, err := db.GetEngine(ctx).Insert(key)
	return err
}

// GetPushMirrorSSHKeyByID returns an SSH identity belonging to the given repository.
func GetPushMirrorSSHKeyByID(ctx context.Context, repoID, keyID int64) (*PushMirrorSSHKey, error) {
	var key PushMirrorSSHKey
	has, err := db.GetEngine(ctx).Where(builder.Eq{"repo_id": repoID, "id": keyID}).Get(&key)
	if err != nil {
		return nil, err
	}
	if !has {
		return nil, util.NewNotExistErrorf("push mirror SSH identity does not exist [repo_id: %d, key_id: %d]", repoID, keyID)
	}
	return &key, nil
}

// GetPushMirrorSSHKeysByRepoID returns the SSH identities belonging to a repository.
func GetPushMirrorSSHKeysByRepoID(ctx context.Context, repoID int64) ([]*PushMirrorSSHKey, error) {
	keys := make([]*PushMirrorSSHKey, 0)
	if err := db.GetEngine(ctx).Where("repo_id = ?", repoID).OrderBy("id").Find(&keys); err != nil {
		return nil, err
	}
	return keys, nil
}

// lockPushMirrorSSHKey serializes assigning an SSH identity with deleting it.
// The no-op UPDATE obtains a write lock on the identity row for the duration of
// the surrounding transaction. It works with SQLite as well as row-locking
// databases, without relying on dialect-specific SELECT FOR UPDATE syntax.
func lockPushMirrorSSHKey(ctx context.Context, repoID, keyID int64) error {
	// This helper is only called from a transaction. FOR UPDATE is supported
	// by XORM for MySQL and PostgreSQL. The no-op UPDATE obtains a write lock
	// on SQLite and MSSQL, where XORM does not support FOR UPDATE.
	sess, ok := db.GetEngine(ctx).(*xorm.Session)
	if !ok {
		return fmt.Errorf("push mirror SSH identity lock requires a database transaction")
	}
	var key PushMirrorSSHKey
	query := sess.Where(builder.Eq{"repo_id": repoID, "id": keyID})
	if setting.Database.Type.IsMySQL() || setting.Database.Type.IsPostgreSQL() {
		query = query.ForUpdate()
	}
	has, err := query.Get(&key)
	if err != nil {
		return err
	}
	if !has {
		return util.NewNotExistErrorf("push mirror SSH identity does not exist [repo_id: %d, key_id: %d]", repoID, keyID)
	}
	_, err = sess.Where(builder.Eq{"repo_id": repoID, "id": keyID}).
		Cols("name").
		Update(&PushMirrorSSHKey{Name: key.Name})
	return err
}

// DeletePushMirrorSSHKey deletes an unused identity belonging to the given repository.
func DeletePushMirrorSSHKey(ctx context.Context, repoID, keyID int64) (int64, error) {
	var deleted int64
	err := db.WithTx(ctx, func(ctx context.Context) error {
		if err := lockPushMirrorSSHKey(ctx, repoID, keyID); err != nil {
			return err
		}
		inUse, err := db.GetEngine(ctx).Where("repo_id = ? AND ssh_key_id = ?", repoID, keyID).Count(new(PushMirror))
		if err != nil {
			return err
		}
		if inUse > 0 {
			return ErrPushMirrorSSHKeyInUse
		}
		deleted, err = db.GetEngine(ctx).Where(builder.Eq{"repo_id": repoID, "id": keyID}).Delete(new(PushMirrorSSHKey))
		return err
	})
	return deleted, err
}
