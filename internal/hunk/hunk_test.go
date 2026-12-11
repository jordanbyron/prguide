package hunk_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/diff"
	"github.com/jordanbyron/prguide/internal/hunk"
)

type fakeRunner struct {
	worktree string
	session  string
	navErr   error
	calls    [][]string
}

func (f *fakeRunner) Run(_ context.Context, _, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if len(args) >= 2 && args[0] == "session" && args[1] == "list" {
		if f.session == "" {
			return []byte(`{"sessions":[]}`), nil
		}
		return fmt.Appendf(nil, `{"sessions":[{"sessionId":%q,"repoRoot":%q,"launchedAt":"2026-01-01T00:00:00Z"}]}`, f.session, f.worktree), nil
	}
	if len(args) >= 2 && args[0] == "session" && args[1] == "navigate" {
		return nil, f.navErr
	}
	return nil, fmt.Errorf("unexpected command %s %v", name, args)
}

func TestNavigateMovesToTheRequestedSideAndLine(t *testing.T) {
	cases := []struct {
		name     string
		side     diff.Side
		line     int
		wantFlag string
	}{
		{"new side", diff.New, 42, "--new-line"},
		{"old side", diff.Old, 17, "--old-line"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			worktree := t.TempDir()
			r := &fakeRunner{worktree: worktree, session: "sess-1"}
			s := hunk.Session{Run: r, Worktree: worktree}

			require.NoError(t, s.Navigate(context.Background(), "pkg/app.go", tc.side, tc.line))
			require.Len(t, r.calls, 2)
			require.Equal(t, []string{
				"hunk", "session", "navigate", "sess-1",
				"--file", "pkg/app.go", tc.wantFlag, fmt.Sprint(tc.line), "--json",
			}, r.calls[1])
		})
	}
}

func TestNavigateErrorsWithoutASessionOrOnFailure(t *testing.T) {
	worktree := t.TempDir()
	s := hunk.Session{Run: &fakeRunner{worktree: worktree}, Worktree: worktree}
	require.ErrorContains(t, s.Navigate(context.Background(), "a.go", diff.New, 2), "no Hunk window")

	boom := errors.New("outside scope")
	s = hunk.Session{Run: &fakeRunner{worktree: worktree, session: "sess-1", navErr: boom}, Worktree: worktree}
	err := s.Navigate(context.Background(), "a.go", diff.New, 2)
	require.ErrorContains(t, err, "moving Hunk to a.go:2")
	require.ErrorIs(t, err, boom)
}
