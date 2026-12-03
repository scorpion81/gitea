// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package mirror

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kballard/go-shellquote"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildPushMirrorSSHCommand(t *testing.T) {
	checkedIP := netip.MustParseAddr("203.0.113.17")
	sshDir := t.TempDir()
	knownHostsPath := filepath.Join(sshDir, "known_hosts")
	require.NoError(t, os.WriteFile(filepath.Join(sshDir, "id_ecdsa"), []byte("test-key"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(sshDir, "id_rsa"), 0o700)) // Non-regular paths are ignored.
	command, err := buildPushMirrorSSHCommand("ssh://git@git.example.com:2222/team/repo.git", checkedIP, sshDir, knownHostsPath)
	require.NoError(t, err)

	args, err := shellquote.Split(command)
	require.NoError(t, err)
	require.NotEmpty(t, args)
	assert.Equal(t, "ssh", args[0])
	assert.Contains(t, args, "-F")
	assert.Contains(t, args, "none")
	assert.Contains(t, args, "HostName=203.0.113.17")
	assert.Contains(t, args, "HostKeyAlias=[git.example.com]:2222")
	assert.Contains(t, args, "UserKnownHostsFile="+knownHostsPath)
	assert.Contains(t, args, "IdentityFile=none")
	assert.Contains(t, args, sshDir+"/id_ecdsa")
	assert.NotContains(t, args, sshDir+"/id_ed25519")
	assert.NotContains(t, args, sshDir+"/id_rsa")
	assert.NotContains(t, args, sshDir+"/id_ed25519_sk")
	assert.NotContains(t, args, sshDir+"/id_ecdsa_sk")
	assert.Contains(t, args, "StrictHostKeyChecking=yes")
	assert.Contains(t, args, "CheckHostIP=no")
	assert.Contains(t, args, "VerifyHostKeyDNS=no")
	assert.Contains(t, args, "BatchMode=yes")
	assert.Contains(t, args, "IdentityAgent=none")
	assert.Contains(t, args, "ProxyCommand=none")
	assert.Contains(t, args, "ProxyJump=none")
	assert.Contains(t, args, "ControlMaster=no")
	assert.Contains(t, args, "ControlPath=none")
	assert.Contains(t, args, "ControlPersist=no")
}

func TestBuildPushMirrorSSHCommandIPv6(t *testing.T) {
	checkedIP := netip.MustParseAddr("2001:4860:4860::8888")
	sshDir := t.TempDir()
	knownHostsPath := filepath.Join(sshDir, "known_hosts")
	command, err := buildPushMirrorSSHCommand("ssh://git@git.example.com:2222/team/repo.git", checkedIP, sshDir, knownHostsPath)
	require.NoError(t, err)

	args, err := shellquote.Split(command)
	require.NoError(t, err)
	assert.Contains(t, args, "HostName=2001:4860:4860::8888")
	assert.Contains(t, args, "HostKeyAlias=[git.example.com]:2222")
	assert.Contains(t, args, "UserKnownHostsFile="+knownHostsPath)
}


func TestBuildPushMirrorSSHCommandDefaultPortHostKeyAlias(t *testing.T) {
	sshDir := t.TempDir()
	knownHostsPath := filepath.Join(sshDir, "known_hosts")

	for _, remoteURL := range []string{
		"ssh://git@git.example.com/team/repo.git",
		"ssh://git@git.example.com:22/team/repo.git",
	} {
		command, err := buildPushMirrorSSHCommand(remoteURL, netip.MustParseAddr("203.0.113.17"), sshDir, knownHostsPath)
		require.NoError(t, err)
		args, err := shellquote.Split(command)
		require.NoError(t, err)
		assert.Contains(t, args, "HostKeyAlias=git.example.com")
	}
}

func TestBuildPushMirrorSSHCommandRejectsInvalidInput(t *testing.T) {
	_, err := buildPushMirrorSSHCommand("https://git@example.com/team/repo.git", netip.MustParseAddr("203.0.113.17"), "/tmp/.ssh", "/tmp/known_hosts")
	assert.Error(t, err)

	_, err = buildPushMirrorSSHCommand("ssh://git@example.com/team/repo.git", netip.Addr{}, "/tmp/.ssh", "/tmp/known_hosts")
	assert.Error(t, err)
}

func TestBuildPushMirrorSSHCommandUsesOnlySelectedIdentity(t *testing.T) {
	sshDir := t.TempDir()
	knownHostsPath := filepath.Join(sshDir, "known_hosts")
	defaultIdentity := filepath.Join(sshDir, "id_ed25519")
	require.NoError(t, os.WriteFile(defaultIdentity, []byte("default-key"), 0o600))
	selectedIdentity := filepath.Join(t.TempDir(), "selected")
	require.NoError(t, os.WriteFile(selectedIdentity, []byte("selected-key"), 0o600))

	command, err := buildPushMirrorSSHCommandWithIdentity("ssh://git@git.example.com/team/repo.git", netip.MustParseAddr("203.0.113.17"), sshDir, knownHostsPath, selectedIdentity)
	require.NoError(t, err)
	args, err := shellquote.Split(command)
	require.NoError(t, err)
	assert.Contains(t, args, selectedIdentity)
	assert.NotContains(t, args, defaultIdentity)
	assert.Contains(t, args, "IdentityFile=none")
}

func TestWithGitSSHCommand(t *testing.T) {
	env := []string{
		"PATH=/usr/bin",
		"GIT_SSH_COMMAND=ssh -o StrictHostKeyChecking=no",
		"GIT_SSH_VARIANT=plink",
		"OTHER=value",
		"GIT_SSH_COMMAND=ssh old",
	}
	got := withGitSSHCommand(env, "ssh -F none")
	assert.Equal(t, []string{
		"PATH=/usr/bin",
		"OTHER=value",
		"GIT_SSH_COMMAND=ssh -F none",
		"GIT_SSH_VARIANT=ssh",
	}, got)

	for _, entry := range got {
		if strings.HasPrefix(entry, "GIT_SSH_COMMAND=") {
			assert.Equal(t, "GIT_SSH_COMMAND=ssh -F none", entry)
		}
	}
}


func TestPushWithSSHAddressesFallsBackToNextCheckedAddress(t *testing.T) {
	ips := []netip.Addr{
		netip.MustParseAddr("192.0.2.10"),
		netip.MustParseAddr("2001:db8::10"),
	}
	firstErr := errors.New("connection refused")
	var attempted []netip.Addr

	err := pushWithSSHAddresses(ips, func(ip netip.Addr) error {
		attempted = append(attempted, ip)
		if ip == ips[0] {
			return firstErr
		}
		return nil
	})

	require.NoError(t, err)
	assert.Equal(t, ips, attempted, "the second checked address should be tried after the first fails")
}

func TestPushWithSSHAddressesReturnsAllAttemptErrors(t *testing.T) {
	ips := []netip.Addr{
		netip.MustParseAddr("192.0.2.10"),
		netip.MustParseAddr("2001:db8::10"),
	}
	firstErr := errors.New("connection refused")
	secondErr := errors.New("connection timed out")

	err := pushWithSSHAddresses(ips, func(ip netip.Addr) error {
		if ip == ips[0] {
			return firstErr
		}
		return secondErr
	})

	require.Error(t, err)
	assert.ErrorIs(t, err, firstErr)
	assert.ErrorIs(t, err, secondErr)
	assert.Contains(t, err.Error(), "192.0.2.10")
	assert.Contains(t, err.Error(), "2001:db8::10")
}

func TestPushWithSSHAddressesRejectsEmptyOrInvalidAddresses(t *testing.T) {
	called := false
	push := func(netip.Addr) error {
		called = true
		return nil
	}

	assert.Error(t, pushWithSSHAddresses(nil, push))
	assert.Error(t, pushWithSSHAddresses([]netip.Addr{{}}, push))
	assert.False(t, called, "invalid address lists must not start a push")
}
