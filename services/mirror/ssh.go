// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package mirror

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	giturl "gitea.dev/modules/git/url"

	"github.com/kballard/go-shellquote"
)

// buildPushMirrorSSHCommand builds an isolated OpenSSH command for one
// push-mirror connection. The remote URL keeps its original host name so Git
// continues to pass the intended SSH user and port. HostName pins the network
// connection to the address already checked by the egress policy, while
// HostKeyAlias keeps host-key verification tied to the original host.
func buildPushMirrorSSHCommand(remoteURL string, checkedIP netip.Addr, sshDir, knownHostsPath string) (string, error) {
	return buildPushMirrorSSHCommandWithIdentity(remoteURL, checkedIP, sshDir, knownHostsPath, "")
}

func buildPushMirrorSSHCommandWithIdentity(remoteURL string, checkedIP netip.Addr, sshDir, knownHostsPath, identityFile string) (string, error) {
	if !checkedIP.IsValid() || checkedIP.Zone() != "" {
		return "", fmt.Errorf("invalid checked SSH destination address")
	}
	if sshDir == "" || knownHostsPath == "" {
		return "", fmt.Errorf("SSH identity directory or known-hosts path is empty")
	}

	remote, err := giturl.ParseGitURL(remoteURL)
	if err != nil || remote.Scheme != "ssh" {
		return "", fmt.Errorf("invalid SSH push-mirror URL")
	}
	host := remote.Hostname()
	if host == "" {
		return "", fmt.Errorf("SSH push-mirror URL has no host")
	}

	// OpenSSH uses a distinct known_hosts identity for non-default ports.
	// Keep the conventional bare hostname for port 22, and use the
	// bracketed known_hosts form for every other port.
	hostKeyAlias := host
	if port := remote.Port(); port != "" {
		portNumber, err := strconv.ParseUint(port, 10, 16)
		if err != nil || portNumber == 0 {
			return "", fmt.Errorf("invalid SSH push-mirror port %q", port)
		}
		if portNumber != 22 {
			hostKeyAlias = fmt.Sprintf("[%s]:%d", host, portNumber)
		}
	}

	args := []string{
		"ssh",
		"-F", "none",
		"-o", "BatchMode=yes",
		"-o", "CanonicalizeHostname=no",
		"-o", "HostName=" + checkedIP.String(),
		"-o", "HostKeyAlias=" + hostKeyAlias,
		"-o", "UserKnownHostsFile=" + knownHostsPath,
		"-o", "StrictHostKeyChecking=yes",
		"-o", "CheckHostIP=no",
		"-o", "VerifyHostKeyDNS=no",
		"-o", "IdentitiesOnly=yes",
		"-o", "IdentityFile=none",
	}

	if identityFile != "" {
		if !filepath.IsAbs(identityFile) {
			return "", fmt.Errorf("selected SSH identity path must be absolute")
		}
		info, err := os.Stat(identityFile)
		if err != nil {
			return "", fmt.Errorf("stat selected SSH identity file %q: %w", identityFile, err)
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("selected SSH identity path %q is not a regular file", identityFile)
		}
		args = append(args, "-i", identityFile)
	} else {
		// Only pass identity files that exist. IdentityFile=none above prevents
		// implicit identities from the account's real home directory.
		for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa", "id_ed25519_sk", "id_ecdsa_sk"} {
			path := filepath.Join(sshDir, name)
			info, err := os.Stat(path)
			if err != nil {
				if os.IsNotExist(err) { continue }
				return "", fmt.Errorf("stat SSH identity file %q: %w", path, err)
			}
			if info.Mode().IsRegular() { args = append(args, "-i", path) }
		}
	}

	args = append(args,
		"-o", "IdentityAgent=none",
		"-o", "ProxyCommand=none",
		"-o", "ProxyJump=none",
		"-o", "ControlMaster=no",
		"-o", "ControlPath=none",
		"-o", "ControlPersist=no",
		"-o", "ForwardAgent=no",
		"-o", "ClearAllForwardings=yes",
		"-o", "PermitLocalCommand=no",
	)
	return shellquote.Join(args...), nil
}

// withGitSSHCommand replaces any inherited GIT_SSH_COMMAND so the per-push
// pinned command cannot be overridden by the process environment.
func withGitSSHCommand(env []string, command string) []string {
	result := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if !strings.HasPrefix(entry, "GIT_SSH_COMMAND=") && !strings.HasPrefix(entry, "GIT_SSH_VARIANT=") {
			result = append(result, entry)
		}
	}
	result = append(result, "GIT_SSH_COMMAND="+command)
	return append(result, "GIT_SSH_VARIANT=ssh")
}

// pushMirrorSSHEnvironment returns the current process environment with the
// isolated SSH command installed for this Git process only.
func pushMirrorSSHEnvironment(command string) []string {
	return withGitSSHCommand(os.Environ(), command)
}


// pushWithSSHAddresses retries a push only against addresses that were already
// resolved and approved by the egress policy. It never performs DNS resolution.
func pushWithSSHAddresses(ips []netip.Addr, push func(netip.Addr) error) error {
	if len(ips) == 0 {
		return fmt.Errorf("no checked SSH destination addresses")
	}

	var attemptErrors []error
	for _, ip := range ips {
		if !ip.IsValid() || ip.Zone() != "" {
			return fmt.Errorf("invalid checked SSH destination address %q", ip)
		}
		if err := push(ip); err != nil {
			attemptErrors = append(attemptErrors, fmt.Errorf("SSH push via %s failed: %w", ip, err))
			continue
		}
		return nil
	}
	return errors.Join(attemptErrors...)
}
