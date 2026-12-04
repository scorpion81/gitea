// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package git

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseRemoteAddrSSHUsername(t *testing.T) {
	cases := []struct {
		name         string
		remoteAddr   string
		authUsername string
		want         string
	}{
		{
			name:         "separate username for SSH URL",
			remoteAddr:   "ssh://127.0.0.1:2222/home/git/repos/mirror-test.git",
			authUsername: "git",
			want:         "ssh://git@127.0.0.1:2222/home/git/repos/mirror-test.git",
		},
		{
			name:         "existing SSH URL username takes precedence",
			remoteAddr:   "ssh://existing@example.com/team/repo.git",
			authUsername: "ignored",
			want:         "ssh://existing@example.com/team/repo.git",
		},
		{
			name:       "username remains optional",
			remoteAddr: "ssh://example.com/team/repo.git",
			want:       "ssh://example.com/team/repo.git",
		},
		{
			name:       "remove empty SSH password",
			remoteAddr: "ssh://git:@127.0.0.1:2222/home/git/repos/repo.git",
			want:       "ssh://git@127.0.0.1:2222/home/git/repos/repo.git",
		},
		{
			name:       "preserve non-empty SSH password",
			remoteAddr: "ssh://git:secret@example.com/team/repo.git",
			want:       "ssh://git:secret@example.com/team/repo.git",
		},
 		{
			name:       "normalize DNS SCP syntax",
			remoteAddr: "git@example.com:team/repo.git",
			want:       "ssh://git@example.com/team/repo.git",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseRemoteAddr(tc.remoteAddr, tc.authUsername, "")
			assert.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestIsRemoteNotExistError(t *testing.T) {
	_, err := GetRemoteAddress(t.Context(), mockRepository("repo1_bare"), "no-such-remote")
	assert.True(t, IsRemoteNotExistError(err))
}
