package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/command"
	"github.com/jordanbyron/prguide/internal/workspace"
)

func TestBySession(t *testing.T) {
	ws := workspace.Workspace{Root: t.TempDir()}
	for number, id := range map[int]string{7: "aaa", 9: "bbb"} {
		folder := ws.Review(number)
		require.NoError(t, os.MkdirAll(folder.Dir, 0o755))
		require.NoError(t, os.WriteFile(folder.Session(), []byte(id+"\n"), 0o644))
	}
	require.NoError(t, os.MkdirAll(ws.Review(11).Dir, 0o755))

	found, ok := ws.BySession("bbb")
	require.True(t, ok)
	require.Equal(t, "9", found.Number())
	require.Equal(t, filepath.Join(ws.Root, "reviews", "9"), found.Dir)

	_, ok = ws.BySession("ccc")
	require.False(t, ok)
}

func TestScratchWorktreeLeavesReviewWorktreeClean(t *testing.T) {
	ctx := context.Background()
	git := command.Exec{}
	repo := t.TempDir()

	_, err := git.Run(ctx, repo, "git", "init", "-q")
	require.NoError(t, err)
	_, err = git.Run(ctx, repo, "git", "config", "user.email", "test@example.com")
	require.NoError(t, err)
	_, err = git.Run(ctx, repo, "git", "config", "user.name", "Test")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644))
	_, err = git.Run(ctx, repo, "git", "add", "a.go")
	require.NoError(t, err)
	_, err = git.Run(ctx, repo, "git", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "init")
	require.NoError(t, err)
	out, err := git.Run(ctx, repo, "git", "rev-parse", "HEAD")
	require.NoError(t, err)
	head := strings.TrimSpace(string(out))

	ws, err := workspace.Open(ctx, git, repo)
	require.NoError(t, err)
	folder := ws.Review(7)
	require.NoError(t, os.MkdirAll(folder.Dir, 0o755))
	_, err = git.Run(ctx, repo, "git", "worktree", "add", "--quiet", "--detach", folder.Worktree(), head)
	require.NoError(t, err)

	scratch, err := folder.CreateScratchWorktree(ctx, git, "k1", head)
	require.NoError(t, err)
	require.DirExists(t, scratch)
	require.NotEqual(t, folder.Worktree(), scratch)

	// Dirtying the scratch worktree must not touch the viewer's worktree.
	require.NoError(t, os.WriteFile(filepath.Join(scratch, "repro_test.go"), []byte("package a\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(scratch, "a.go"), []byte("package a // modified\n"), 0o644))

	status, err := git.Run(ctx, folder.Worktree(), "git", "status", "--porcelain")
	require.NoError(t, err)
	require.Empty(t, strings.TrimSpace(string(status)))

	require.NoError(t, folder.RemoveScratchWorktree(ctx, git, scratch))
	require.NoDirExists(t, scratch)

	status, err = git.Run(ctx, folder.Worktree(), "git", "status", "--porcelain")
	require.NoError(t, err)
	require.Empty(t, strings.TrimSpace(string(status)))
}
