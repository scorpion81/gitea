// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package setting

import (
	"errors"
	"net/http"
	"strings"

	repo_model "gitea.dev/models/repo"
	"gitea.dev/modules/secret"
	"gitea.dev/modules/setting"
	"gitea.dev/modules/templates"
	"gitea.dev/services/context"
)

const tplPushMirrorSSHKeys templates.TplName = "repo/settings/push_mirror_ssh_keys"

// PushMirrorSSHKeys shows the repository-scoped outgoing SSH identities.
func PushMirrorSSHKeys(ctx *context.Context) {
	ctx.Data["Title"] = "Push mirror SSH identities"
	ctx.Data["PageIsSettingsPushMirrorSSHKeys"] = true
	keys, err := repo_model.GetPushMirrorSSHKeysByRepoID(ctx, ctx.Repo.Repository.ID)
	if err != nil {
		ctx.ServerErrorAuto(err)
		return
	}
	ctx.Data["PushMirrorSSHKeys"] = keys
	ctx.Data["CanCreatePushMirrorSSHKey"] = setting.SecretKeyIsSet
	ctx.HTML(http.StatusOK, tplPushMirrorSSHKeys)
}

// PushMirrorSSHKeysPost creates a new repository-scoped Ed25519 identity.
func PushMirrorSSHKeysPost(ctx *context.Context) {
	if !setting.SecretKeyIsSet || setting.SecretKey == "" {
		ctx.JSONError("A configured security.SECRET_KEY is required before creating SSH identities.")
		return
	}
	name := strings.TrimSpace(ctx.FormString("name"))
	if name == "" || len(name) > 255 {
		ctx.JSONErrorWithField("The name must contain between 1 and 255 characters.", "name")
		return
	}

	encrypted, publicKey, fingerprint, err := secret.GenerateSSHPrivateKey(setting.SecretKey, name)
	if err != nil {
		ctx.ServerErrorAuto(err)
		return
	}
	key := &repo_model.PushMirrorSSHKey{
		RepoID:              ctx.Repo.Repository.ID,
		Name:                name,
		EncryptedPrivateKey: encrypted,
		PublicKey:           publicKey,
		Fingerprint:         fingerprint,
	}
	if err := repo_model.CreatePushMirrorSSHKey(ctx, key); err != nil {
		ctx.ServerErrorAuto(err)
		return
	}
	ctx.Flash.Success("SSH identity created. Add the public key to the remote Git host.")
	ctx.JSONRedirect(ctx.Repo.RepoLink + "/settings/push-mirror-ssh-keys")
}

// DeletePushMirrorSSHKey removes an identity belonging to the current repository.
func DeletePushMirrorSSHKey(ctx *context.Context) {
	_, err := repo_model.DeletePushMirrorSSHKey(ctx, ctx.Repo.Repository.ID, ctx.FormInt64("id"))
	if errors.Is(err, repo_model.ErrPushMirrorSSHKeyInUse) {
		ctx.JSONError("This SSH identity is assigned to a push mirror. Select another identity before deleting it.")
		return
	}
	if err != nil {
		ctx.ServerErrorAuto(err)
		return
	}
	ctx.Flash.Success("SSH identity deleted.")
	ctx.JSONRedirect(ctx.Repo.RepoLink + "/settings/push-mirror-ssh-keys")
}
