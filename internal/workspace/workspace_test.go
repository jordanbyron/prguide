package workspace_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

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
