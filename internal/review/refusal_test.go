package review_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/review"
)

func TestStoreRefusals(t *testing.T) {
	t.Run("missing log returns nil", func(t *testing.T) {
		store := review.Store{Dir: t.TempDir()}
		got, err := store.Refusals()
		require.NoError(t, err)
		require.Empty(t, got)
	})

	t.Run("does not create missing directory", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "reviews", "9")
		err := review.Store{Dir: missing}.RecordRefusal(review.Refusal{
			At: time.Now().UTC(), Command: "plan set", Error: "bad plan",
		})
		require.Error(t, err)
		require.NoDirExists(t, missing)
	})

	t.Run("round trips JSONL without escaping angle brackets", func(t *testing.T) {
		dir := t.TempDir()
		store := review.Store{Dir: dir}
		t1 := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
		t2 := time.Date(2026, 4, 1, 12, 1, 0, 0, time.UTC)

		want := []review.Refusal{
			{At: t1, Phase: review.Planning, Command: "plan set", Role: "guide", Harness: "claude", Error: "start one with `prguide start <pr>`"},
			{At: t2, Phase: review.Walkthrough, Command: "concern add", Error: "a.go:99 is not in the diff"},
		}
		for _, rec := range want {
			require.NoError(t, store.RecordRefusal(rec))
		}

		raw, err := os.ReadFile(filepath.Join(dir, review.RefusalsFile))
		require.NoError(t, err)
		require.Contains(t, string(raw), "<pr>")

		got, err := store.Refusals()
		require.NoError(t, err)
		require.Equal(t, want, got)
	})

	t.Run("skips malformed lines", func(t *testing.T) {
		dir := t.TempDir()
		store := review.Store{Dir: dir}
		logPath := filepath.Join(dir, review.RefusalsFile)
		content := "not json\n\n{\"at\":\"2026-04-01T12:00:00Z\",\"phase\":\"planning\",\"command\":\"plan set\",\"error\":\"bad\"}\n"
		require.NoError(t, os.WriteFile(logPath, []byte(content), 0o644))

		got, err := store.Refusals()
		require.NoError(t, err)
		require.Len(t, got, 1)
		require.Equal(t, "plan set", got[0].Command)
	})

	t.Run("concurrent appends stay valid JSONL", func(t *testing.T) {
		store := review.Store{Dir: t.TempDir()}
		const workers = 16
		errs := make(chan error, workers)
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				errs <- store.RecordRefusal(review.Refusal{
					At: time.Now().UTC(), Phase: review.Walkthrough, Command: "concern add", Error: "off diff",
				})
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}

		got, err := store.Refusals()
		require.NoError(t, err)
		require.Len(t, got, workers)
	})
}
