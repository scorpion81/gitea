// Copyright 2025 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package git

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gitea.dev/modules/git/gitcmd"
	giturl "gitea.dev/modules/git/url"
	"gitea.dev/modules/util"
)

type RemoteOption string

const (
	RemoteOptionMirrorPush  RemoteOption = "--mirror=push"
	RemoteOptionMirrorFetch RemoteOption = "--mirror=fetch"
)

func ManagedRemoteAdd(ctx context.Context, repo RepositoryFacade, remoteName, remoteURL string, options ...RemoteOption) error {
	return LockConfigAndDo(ctx, repo, func(ctx context.Context) error {
		cmd := gitcmd.NewCommand("remote", "add")
		if len(options) > 0 {
			switch options[0] {
			case RemoteOptionMirrorPush:
				cmd.AddArguments("--mirror=push")
			case RemoteOptionMirrorFetch:
				cmd.AddArguments("--mirror=fetch")
			default:
				return errors.New("unknown remote option: " + string(options[0]))
			}
		}
		_, _, err := cmd.AddDynamicArguments(remoteName, remoteURL).WithRepo(repo).RunStdString(ctx)
		return err
	})
}

func ManagedRemoteRemove(ctx context.Context, repo RepositoryFacade, remoteName string) error {
	return LockConfigAndDo(ctx, repo, func(ctx context.Context) error {
		cmd := gitcmd.NewCommand("remote", "rm").AddDynamicArguments(remoteName)
		_, _, err := cmd.WithRepo(repo).RunStdString(ctx)
		return err
	})
}

func ParseRemoteAddressURL(ctx context.Context, repo RepositoryFacade, remoteName string) (*giturl.GitURL, error) {
	addr, err := GetRemoteAddress(ctx, repo, remoteName)
	if (addr == "" && err == nil) || IsRemoteNotExistError(err) {
		return nil, util.NewNotExistErrorf("remote '%s' does not exist", remoteName)
	}
	if err != nil {
		return nil, err
	}
	return giturl.ParseGitURL(addr)
}

// ParseRemotePushAddressURL returns the single effective push URL for a remote.
// It rejects URL rewrite rules because they could change the destination again
 // when Git performs the push using the returned URL.
func ParseRemotePushAddressURL(ctx context.Context, repo RepositoryFacade, remoteName string) (*giturl.GitURL, error) {
	rewriteCheck := gitcmd.NewCommand("config", "--get-regexp").
		AddDynamicArguments(`^url\..*\.(insteadof|pushinsteadof)// Copyright 2025 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package git

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gitea.dev/modules/git/gitcmd"
	giturl "gitea.dev/modules/git/url"
	"gitea.dev/modules/util"
)

type RemoteOption string

const (
	RemoteOptionMirrorPush  RemoteOption = "--mirror=push"
	RemoteOptionMirrorFetch RemoteOption = "--mirror=fetch"
)

func ManagedRemoteAdd(ctx context.Context, repo RepositoryFacade, remoteName, remoteURL string, options ...RemoteOption) error {
	return LockConfigAndDo(ctx, repo, func(ctx context.Context) error {
		cmd := gitcmd.NewCommand("remote", "add")
		if len(options) > 0 {
			switch options[0] {
			case RemoteOptionMirrorPush:
				cmd.AddArguments("--mirror=push")
			case RemoteOptionMirrorFetch:
				cmd.AddArguments("--mirror=fetch")
			default:
				return errors.New("unknown remote option: " + string(options[0]))
			}
		}
		_, _, err := cmd.AddDynamicArguments(remoteName, remoteURL).WithRepo(repo).RunStdString(ctx)
		return err
	})
}

func ManagedRemoteRemove(ctx context.Context, repo RepositoryFacade, remoteName string) error {
	return LockConfigAndDo(ctx, repo, func(ctx context.Context) error {
		cmd := gitcmd.NewCommand("remote", "rm").AddDynamicArguments(remoteName)
		_, _, err := cmd.WithRepo(repo).RunStdString(ctx)
		return err
	})
}

func ParseRemoteAddressURL(ctx context.Context, repo RepositoryFacade, remoteName string) (*giturl.GitURL, error) {
	addr, err := GetRemoteAddress(ctx, repo, remoteName)
	if (addr == "" && err == nil) || IsRemoteNotExistError(err) {
		return nil, util.NewNotExistErrorf("remote '%s' does not exist", remoteName)
	}
	if err != nil {
		return nil, err
	}
	return giturl.ParseGitURL(addr)
}

// ParseRemotePushAddressURL returns the single effective push URL for a remote.
 // It rejects URL rewrite rules because they could change the destination again
 // when Git performs the push using the returned URL.
func ParseRemotePushAddressURL(ctx context.Context, repo RepositoryFacade, remoteName string) (*giturl.GitURL, error) {
	rewriteCheck := gitcmd.NewCommand("config", "--get-regexp").
		AddDynamicArguments()
	_, _, err := rewriteCheck.WithRepo(repo).RunStdString(ctx)
	if err == nil {
		return nil, fmt.Errorf("Git URL rewrite rules are not supported for push mirrors")
	}
	if !gitcmd.IsErrorExitCode(err, 1) {
		return nil, fmt.Errorf("check Git URL rewrite rules: %w", err)
	}

	cmd := gitcmd.NewCommand("remote", "get-url", "--push", "--all").AddDynamicArguments(remoteName)
	result, _, err := cmd.WithRepo(repo).RunStdString(ctx)
	if err != nil {
		if IsRemoteNotExistError(err) {
			return nil, util.NewNotExistErrorf("remote '%s' does not exist", remoteName)
		}
		return nil, err
	}
	result = strings.TrimSuffix(result, "\n")
	if result == "" || strings.Contains(result, "\n") {
		return nil, fmt.Errorf("push mirror remote '%s' must have exactly one push URL", remoteName)
	}
	return giturl.ParseGitURL(result)
}
