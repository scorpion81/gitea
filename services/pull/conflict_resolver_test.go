// Copyright 2025 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package pull

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	issues_model "gitea.dev/models/issues"
	"gitea.dev/models/unittest"
	user_model "gitea.dev/models/user"
	"gitea.dev/modules/git"
	"gitea.dev/modules/git/gitcmd"
	"gitea.dev/modules/git/gitrepo"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// setupConflictPR creates two branches that have a content conflict and
// returns a PullRequest pointing at them.  The conflict is in "conflict.txt":
// both branches diverge from a common ancestor and each makes an incompatible
// change to the same line.
func setupConflictPR(t *testing.T) (pr *issues_model.PullRequest, conflictFile string) {
	t.Helper()
	pr = unittest.AssertExistsAndLoadBean(t, &issues_model.PullRequest{ID: 2})
	require.NoError(t, pr.LoadBaseRepo(t.Context()))
	require.NoError(t, pr.LoadHeadRepo(t.Context()))

	conflictFile = "conflict.txt"
	baseBranch := "test-cr-base-" + t.Name()
	headBranch := "test-cr-head-" + t.Name()
	// Sanitize branch names (test names may contain '/')
	baseBranch = strings.ReplaceAll(baseBranch, "/", "-")
	headBranch = strings.ReplaceAll(headBranch, "/", "-")

	// Fast-import: common ancestor commit, then diverging changes on each branch.
	repoPath := gitrepo.RepoLocalPath(pr.BaseRepo)
	// the unit test has no internal API server for the git hooks to call
	require.NoError(t, os.RemoveAll(filepath.Join(repoPath, "hooks")))
	fastImport := fmt.Sprintf(`reset refs/heads/%[1]s
from refs/heads/master

commit refs/heads/%[1]s
mark :1
committer Test <test@example.com> 0 +0000
data 17
add conflict.txt
M 100644 inline %[3]s
data 107
ancestor first
context one
context two
context three
context four
context five
context six
ancestor second

commit refs/heads/%[1]s
mark :2
committer Test <test@example.com> 0 +0000
data 16
base branch edit
from :1
M 100644 inline %[3]s
data 106
base version
context one
context two
context three
context four
context five
context six
base version two
M 100644 inline base-only.txt
data 21
base-only from base

reset refs/heads/%[2]s
from :1

commit refs/heads/%[2]s
mark :3
committer Test <test@example.com> 0 +0000
data 16
head branch edit
from :1
M 100644 inline %[3]s
data 106
head version
context one
context two
context three
context four
context five
context six
head version two
`, baseBranch, headBranch, conflictFile)
	require.NoError(t, gitcmd.NewCommand("fast-import").WithDir(repoPath).
		WithStdinBytes([]byte(fastImport)).RunWithStderr(t.Context()))

	pr.BaseBranch = baseBranch
	pr.HeadBranch = headBranch
	// base == head repo for PR ID 2
	pr.HeadRepoID = pr.BaseRepoID
	pr.HeadRepo = pr.BaseRepo
	pr.Status = issues_model.PullRequestStatusConflict
	pr.ConflictedFiles = []string{conflictFile}
	pr.MergeBase = ""
	pr.HeadCommitID = ""
	return pr, conflictFile
}

func deleteFileOnBranch(t *testing.T, pr *issues_model.PullRequest, branch, filePath string) {
	t.Helper()
	repoPath := gitrepo.RepoLocalPath(pr.BaseRepo)
	parent, _, err := gitcmd.NewCommand("rev-parse").
		AddDynamicArguments(git.BranchPrefix + branch).
		WithDir(repoPath).RunStdString(t.Context())
	require.NoError(t, err)
	parent = strings.TrimSpace(parent)

	message := "delete conflicted file"
	fastImport := fmt.Sprintf(
		"commit refs/heads/%s\ncommitter Test <test@example.com> 0 +0000\ndata %d\n%s\nfrom %s\nD %s\n",
		branch, len(message), message, parent, filePath,
	)
	require.NoError(t, gitcmd.NewCommand("fast-import").
		WithDir(repoPath).
		WithStdinBytes([]byte(fastImport)).RunWithStderr(t.Context()))
}

// TestGetConflictedFileContent verifies that the function returns content with
// standard git conflict markers when the two branches have incompatible changes.
func TestGetConflictedFileContent(t *testing.T) {
	require.NoError(t, unittest.PrepareTestDatabase())
	pr, conflictFile := setupConflictPR(t)
	_ = conflictFile

	content, err := GetConflictedFileContent(t.Context(), pr, conflictFile)
	require.NoError(t, err)
	assert.NotEmpty(t, content)

	// The output must contain the git conflict delimiters.
	assert.Contains(t, content, "<<<<<<<", "expected opening conflict marker")
	assert.Contains(t, content, "=======", "expected conflict separator")
	assert.Contains(t, content, ">>>>>>>", "expected closing conflict marker")

	// Labels come from the branch names.
	assert.Contains(t, content, pr.HeadBranch, "<<<<<<< label should be head branch")
	assert.Contains(t, content, pr.BaseBranch, ">>>>>>> label should be base branch")

	// Both sides' content must appear.
	assert.Contains(t, content, "head version")
	assert.Contains(t, content, "base version")
	assert.Equal(t, 2, strings.Count(content, "<<<<<<<"), "both conflict blocks must be returned")
	assert.Equal(t, 2, strings.Count(content, "======="), "both conflict separators must be returned")
	assert.Equal(t, 2, strings.Count(content, ">>>>>>>"), "both conflict endings must be returned")
	assert.Contains(t, content, "head version two")
	assert.Contains(t, content, "base version two")
}

// TestGetConflictedFileContentNotConflicted verifies that an error is returned
// when the requested file does not exist on one of the branches.
func TestGetConflictedFileContentNotConflicted(t *testing.T) {
	require.NoError(t, unittest.PrepareTestDatabase())
	pr, _ := setupConflictPR(t)

	_, err := GetConflictedFileContent(t.Context(), pr, "nonexistent.txt")
	assert.Error(t, err, "should fail for a file not present in the branches")
}

// TestGetConflictedFileContentModifyDelete verifies that modify/delete conflicts
// can be displayed regardless of which branch deleted the file.
func TestGetConflictedFileContentModifyDelete(t *testing.T) {
	for _, deletedBranch := range []string{"base", "head"} {
		t.Run(deletedBranch+"-deleted", func(t *testing.T) {
			require.NoError(t, unittest.PrepareTestDatabase())
			pr, conflictFile := setupConflictPR(t)
			branch := pr.BaseBranch
			if deletedBranch == "head" {
				branch = pr.HeadBranch
			}
			deleteFileOnBranch(t, pr, branch, conflictFile)

			content, err := GetConflictedFileContent(t.Context(), pr, conflictFile)
			require.NoError(t, err)
			assert.Contains(t, content, "<<<<<<<")
			assert.Contains(t, content, "=======")
			assert.Contains(t, content, ">>>>>>>")
			if deletedBranch == "base" {
				assert.Contains(t, content, "head version")
				assert.NotContains(t, content, "base version")
			} else {
				assert.Contains(t, content, "base version")
				assert.NotContains(t, content, "head version")
			}
		})
	}
}

// TestCommitConflictResolution verifies that CommitConflictResolution produces
// a proper merge commit and that the PR conflict check subsequently reports the
// PR as mergeable.
func TestCommitConflictResolution(t *testing.T) {
	require.NoError(t, unittest.PrepareTestDatabase())
	mockCheckQueue(t)
	pr, conflictFile := setupConflictPR(t)

	doer := unittest.AssertExistsAndLoadBean(t, &user_model.User{ID: 2})

	// Resolve the conflict by keeping content from both sides.
	resolved := []ResolvedFile{
		{Path: conflictFile, Content: "resolved content\n"},
	}
	commitMsg := "Resolve merge conflicts"
	commitEnv := buildTestCommitEnv(doer)

	err := CommitConflictResolution(t.Context(), pr, doer, resolved, commitMsg, commitEnv)
	require.NoError(t, err)

	// After the merge commit, the conflict check must pass.
	pr.Status = issues_model.PullRequestStatusChecking
	pr.ConflictedFiles = nil
	pr.MergeBase = ""
	pr.HeadCommitID = ""
	require.NoError(t, checkPullRequestMergeableByTmpRepo(t.Context(), pr))
	assert.Equal(t, issues_model.PullRequestStatusMergeable, pr.Status,
		"PR should be mergeable after conflict resolution merge commit")
	assert.Empty(t, pr.ConflictedFiles)

	// A non-conflicting file added on the base branch must survive resolution.
	baseOnlyContent, _, err := gitcmd.NewCommand("show").
		AddDynamicArguments(pr.HeadBranch + ":base-only.txt").
		WithDir(gitrepo.RepoLocalPath(pr.BaseRepo)).RunStdString(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "base-only from base", strings.TrimSpace(baseOnlyContent))
}

// TestCommitConflictResolutionCanDeleteFile verifies that an explicit deletion
// removes all unmerged index stages and leaves the path absent from the merge tree.
func TestCommitConflictResolutionCanDeleteFile(t *testing.T) {
	require.NoError(t, unittest.PrepareTestDatabase())
	mockCheckQueue(t)
	pr, conflictFile := setupConflictPR(t)
	doer := unittest.AssertExistsAndLoadBean(t, &user_model.User{ID: 2})

	deleteFileOnBranch(t, pr, pr.BaseBranch, conflictFile)
	require.NoError(t, CommitConflictResolution(
		t.Context(), pr, doer,
		[]ResolvedFile{{Path: conflictFile, Delete: true}},
		"resolve by deleting file",
		buildTestCommitEnv(doer),
	))

	pr.Status = issues_model.PullRequestStatusChecking
	pr.ConflictedFiles = nil
	pr.MergeBase = ""
	pr.HeadCommitID = ""
	require.NoError(t, checkPullRequestMergeableByTmpRepo(t.Context(), pr))
	assert.True(t, pr.IsStatusMergeable(), "PR should be mergeable or empty after deleting the conflicted file")
	assert.Empty(t, pr.ConflictedFiles)

	treeEntry, _, err := gitcmd.NewCommand("ls-tree").
		AddDynamicArguments(pr.HeadBranch, conflictFile).
		WithDir(gitrepo.RepoLocalPath(pr.BaseRepo)).RunStdString(t.Context())
	require.NoError(t, err)
	assert.Empty(t, strings.TrimSpace(treeEntry), "deleted path must not be present in the resolved tree")
}

// TestCommitConflictResolutionMergeCommitParents verifies that the resulting
// commit has exactly two parents: the old head tip and the base branch tip.
func TestCommitConflictResolutionMergeCommitParents(t *testing.T) {
	require.NoError(t, unittest.PrepareTestDatabase())
	mockCheckQueue(t)
	pr, conflictFile := setupConflictPR(t)
	doer := unittest.AssertExistsAndLoadBean(t, &user_model.User{ID: 2})

	// Record the tip SHAs before the resolution commit.
	repoPath := gitrepo.RepoLocalPath(pr.BaseRepo)
	oldHeadTip, _, err := gitcmd.NewCommand("rev-parse").
		AddDynamicArguments(pr.HeadBranch).
		WithDir(repoPath).RunStdString(t.Context())
	require.NoError(t, err)
	oldHeadTip = strings.TrimSpace(oldHeadTip)

	baseTip, _, err := gitcmd.NewCommand("rev-parse").
		AddDynamicArguments(pr.BaseBranch).
		WithDir(repoPath).RunStdString(t.Context())
	require.NoError(t, err)
	baseTip = strings.TrimSpace(baseTip)

	require.NoError(t, CommitConflictResolution(
		t.Context(), pr, doer,
		[]ResolvedFile{{Path: conflictFile, Content: "resolved\n"}},
		"resolve",
		buildTestCommitEnv(doer),
	))

	// The new head tip must have two parents.
	newHeadTip, _, err := gitcmd.NewCommand("rev-parse").
		AddDynamicArguments(pr.HeadBranch).
		WithDir(repoPath).RunStdString(t.Context())
	require.NoError(t, err)
	newHeadTip = strings.TrimSpace(newHeadTip)
	assert.NotEqual(t, oldHeadTip, newHeadTip, "head tip should advance after merge commit")

	parents, _, err := gitcmd.NewCommand("log", "--pretty=%P", "-1").
		AddDynamicArguments(newHeadTip).
		WithDir(repoPath).RunStdString(t.Context())
	require.NoError(t, err)
	parentList := strings.Fields(strings.TrimSpace(parents))
	require.Len(t, parentList, 2, "merge commit must have exactly two parents")
	assert.Equal(t, oldHeadTip, parentList[0], "first parent should be the old head tip")
	assert.Equal(t, baseTip, parentList[1], "second parent should be the base branch tip")
}

func buildTestCommitEnv(doer *user_model.User) []string {
	sig := doer.NewGitSig()
	return []string{
		"GIT_AUTHOR_NAME=" + sig.Name,
		"GIT_AUTHOR_EMAIL=" + sig.Email,
		"GIT_AUTHOR_DATE=2025-01-01T00:00:00+00:00",
		"GIT_COMMITTER_NAME=" + sig.Name,
		"GIT_COMMITTER_EMAIL=" + sig.Email,
		"GIT_COMMITTER_DATE=2025-01-01T00:00:00+00:00",
	}
}

// mockCheckQueue replaces AddPullRequestToCheckQueue with a no-op for the
// duration of the test (the real queue is uninitialized in unit tests and
// panics on Push).
func mockCheckQueue(t *testing.T) {
	t.Helper()
	orig := AddPullRequestToCheckQueue
	AddPullRequestToCheckQueue = func(int64) {}
	t.Cleanup(func() { AddPullRequestToCheckQueue = orig })
}

// TestCommitConflictResolutionRejectsUntrustedPaths verifies that callers
// cannot modify files outside the pull request's conflict list or exploit the
// line-oriented update-index input format.
func TestCommitConflictResolutionRejectsUntrustedPaths(t *testing.T) {
	require.NoError(t, unittest.PrepareTestDatabase())
	pr, conflictFile := setupConflictPR(t)
	doer := unittest.AssertExistsAndLoadBean(t, &user_model.User{ID: 2})

	tests := []struct {
		name  string
		files []ResolvedFile
	}{
		{
			name:  "non-conflicted file",
			files: []ResolvedFile{{Path: "base-only.txt", Content: "overwritten"}},
		},
		{
			name: "duplicate path",
			files: []ResolvedFile{
				{Path: conflictFile, Content: "first"},
				{Path: conflictFile, Content: "second"},
			},
		},
		{
			name:  "newline in path",
			files: []ResolvedFile{{Path: conflictFile + "\nbase-only.txt", Content: "overwritten"}},
		},
		{
			name:  "path traversal",
			files: []ResolvedFile{{Path: "../base-only.txt", Content: "overwritten"}},
		},
		{
			name:  "empty path",
			files: []ResolvedFile{{Path: "", Content: "overwritten"}},
		},
		{
			name:  "empty resolution list",
			files: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CommitConflictResolution(
				t.Context(), pr, doer, tt.files, "must not commit", buildTestCommitEnv(doer),
			)
			require.Error(t, err)
		})
	}
}

// TestConflictResolutionPushRejectsStaleHead verifies that the lease used by
// conflict resolution rejects a push if the target branch moved after its
// original tip was read.
func TestConflictResolutionPushRejectsStaleHead(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	sourcePath := filepath.Join(root, "source")
	targetPath := filepath.Join(root, "target.git")

	require.NoError(t, git.InitRepositoryLocal(ctx, sourcePath, false, "sha1", "main"))
	require.NoError(t, git.InitRepositoryLocal(ctx, targetPath, true, "sha1", "main"))

	for _, setting := range [][]string{
		{"user.name", "Gitea Test"},
		{"user.email", "gitea-test@example.com"},
	} {
		require.NoError(t, gitcmd.NewCommand("config").AddDynamicArguments(setting...).
			WithDir(sourcePath).RunWithStderr(ctx))
	}

	commitFile := func(content string) string {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(sourcePath, "file.txt"), []byte(content), 0o644))
		require.NoError(t, gitcmd.NewCommand("add", "file.txt").WithDir(sourcePath).RunWithStderr(ctx))
		require.NoError(t, gitcmd.NewCommand("commit", "-m").AddDynamicArguments(content).WithDir(sourcePath).RunWithStderr(ctx))
		sha, _, err := gitcmd.NewCommand("rev-parse", "HEAD").WithDir(sourcePath).RunStdString(ctx)
		require.NoError(t, err)
		return strings.TrimSpace(sha)
	}

	originalTip := commitFile("original")
	target := gitrepo.RepositoryUnmanaged(targetPath)
	require.NoError(t, git.PushFromLocal(ctx, sourcePath, target, git.PushOptions{
		Branch: originalTip + ":" + git.BranchPrefix + "main",
	}))

	advancedTip := commitFile("advanced")
	require.NoError(t, git.PushFromLocal(ctx, sourcePath, target, git.PushOptions{
		Branch: advancedTip + ":" + git.BranchPrefix + "main",
	}))

	resolutionTip := commitFile("resolution")
	err := git.PushFromLocal(ctx, sourcePath, target, git.PushOptions{
		Branch:         resolutionTip + ":" + git.BranchPrefix + "main",
		ForceWithLease: git.BranchPrefix + "main:" + originalTip,
	})
	require.Error(t, err, "push must fail when the target branch no longer matches the expected tip")

	actualTip, _, err := gitcmd.NewCommand("rev-parse", git.BranchPrefix+"main").
		WithDir(targetPath).RunStdString(ctx)
	require.NoError(t, err)
	assert.Equal(t, advancedTip, strings.TrimSpace(actualTip), "the concurrent branch update must remain intact")
}
