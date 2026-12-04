// Copyright 2021 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package git

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"

	"gitea.dev/modules/git/gitcmd"
	giturl "gitea.dev/modules/git/url"
	"gitea.dev/modules/util"
)

// GetRemoteAddress returns remote url of git repository in the repoPath with special remote name
func GetRemoteAddress(ctx context.Context, repo RepositoryFacade, remoteName string) (string, error) {
	cmd := gitcmd.NewCommand("remote", "get-url").AddDynamicArguments(remoteName)
	result, _, err := cmd.WithRepo(repo).RunStdString(ctx)
	if err != nil {
		return "", err
	}

	if len(result) > 0 {
		result = result[:len(result)-1]
	}
	return result, nil
}

// ErrInvalidCloneAddr represents a "InvalidCloneAddr" kind of error.
type ErrInvalidCloneAddr struct {
	Host               string
	IsURLError         bool
	IsInvalidPath      bool
	IsProtocolInvalid  bool
	IsPermissionDenied bool
	LocalPath          bool
}

// IsErrInvalidCloneAddr checks if an error is a ErrInvalidCloneAddr.
func IsErrInvalidCloneAddr(err error) bool {
	_, ok := err.(*ErrInvalidCloneAddr)
	return ok
}

func (err *ErrInvalidCloneAddr) Error() string {
	if err.IsInvalidPath {
		return fmt.Sprintf("migration/cloning from '%s' is not allowed: the provided path is invalid", err.Host)
	}
	if err.IsProtocolInvalid {
		return fmt.Sprintf("migration/cloning from '%s' is not allowed: the provided url protocol is not allowed", err.Host)
	}
	if err.IsPermissionDenied {
		return fmt.Sprintf("migration/cloning from '%s' is not allowed.", err.Host)
	}
	if err.IsURLError {
		return fmt.Sprintf("migration/cloning from '%s' is not allowed: the provided url is invalid", err.Host)
	}

	return fmt.Sprintf("migration/cloning from '%s' is not allowed", err.Host)
}

func (err *ErrInvalidCloneAddr) Unwrap() error {
	return util.ErrInvalidArgument
}

// IsRemoteNotExistError checks whether a "git remote" subcommand failed because the remote does not exist
func IsRemoteNotExistError(err error) bool {
	return gitcmd.IsErrorExitCode(err, 2)
}

// ParseRemoteAddr checks if given remote address is valid,
// and returns composed URL with needed username and password.
func ParseRemoteAddr(remoteAddr, authUsername, authPassword string) (string, error) {
	remoteAddr = strings.TrimSpace(remoteAddr)
	// Remote address can be HTTP/HTTPS/Git URL or local path.
	if strings.HasPrefix(remoteAddr, "http://") ||
		strings.HasPrefix(remoteAddr, "https://") ||
		strings.HasPrefix(remoteAddr, "git://") {
		u, err := url.Parse(remoteAddr)
		if err != nil {
			return "", &ErrInvalidCloneAddr{IsURLError: true, Host: remoteAddr}
		}
		if len(authUsername)+len(authPassword) > 0 {
			u.User = url.UserPassword(authUsername, authPassword)
		}
		remoteAddr = u.String()
	}

	// Normalize SSH IP-literal destinations to an explicit port. This also
	// converts SCP syntax to an ssh:// URL, so the checked port is the port
	// passed to OpenSSH instead of a potentially overridden default.
	if parsed, err := giturl.ParseGitURL(remoteAddr); err == nil && parsed.Scheme == "ssh" {
		// Drop an explicitly empty password from SSH URL userinfo. Git
		// misinterprets ssh://user:@host:port/path as SCP-like syntax and
		// passes "host:port" to OpenSSH as the hostname.
		if parsed.User != nil {
			if password, hasPassword := parsed.User.Password(); hasPassword && password == "" {
				parsed.User = url.User(parsed.User.Username())
			}
		}

		// The migration username field also supplies the SSH account when the
		// remote address does not already specify one.
		if parsed.User == nil && authUsername != "" {
			parsed.User = url.User(authUsername)
			remoteAddr = parsed.URL.String()
		}

		host := parsed.Hostname()
		if net.ParseIP(host) != nil {
			port := parsed.Port()
			if port == "" {
				port = "22"
			}
			parsed.Host = net.JoinHostPort(host, port)
		}
		// Normalize SCP syntax to an ssh:// URL as well, so URL validation
		// sees the SSH scheme for both IP literals and DNS names.
		remoteAddr = parsed.URL.String()
	}

	return remoteAddr, nil
}
