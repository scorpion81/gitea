// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package git

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsRemoteNotExistError(t *testing.T) {
	_, err := GetRemoteAddress(t.Context(), mockRepository("repo1_bare"), "no-such-remote")
	assert.True(t, IsRemoteNotExistError(err))
}

func TestParseRemoteAddrSSHUsername(t *testing.T) {
	tests := []struct {
		name         string
		remoteAddr   string
		authUsername string
		want         string
	}{
		{
			name:         "username from separate field",
			remoteAddr:   "ssh://127.0.0.1:2222/home/git/repos/mirror-test.git",
			authUsername: "git",
			want:         "ssh://git@127.0.0.1:2222/home/git/repos/mirror-test.git",
		},
		{
			name:         "URL username takes precedence",
			remoteAddr:   "ssh://existing@example.com/team/repo.git",
			authUsername: "other",
			want:         "ssh://existing@example.com/team/repo.git",
		},
		{
			name:         "no username remains absent",
			remoteAddr:   "ssh://example.com/team/repo.git",
			want:         "ssh://example.com/team/repo.git",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseRemoteAddr(tt.remoteAddr, tt.authUsername, "")
			assert.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
