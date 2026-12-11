package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jordanbyron/prguide/internal/review"
	"github.com/jordanbyron/prguide/internal/workspace"
)

// recordRefusal appends an agent's failed command to the open review's
// refusals.jsonl. Any failure to locate or write the log is ignored so the
// real command error is never masked.
func (a *App) recordRefusal(ctx context.Context, cmd *cobra.Command, cmdErr error) {
	folder, err := a.reviewFolder(ctx)
	if err != nil {
		return
	}
	store := review.Store{Dir: folder.Dir}
	if !store.Exists() {
		return
	}
	var phase review.Phase
	if r, err := store.Load(); err == nil {
		phase = r.Phase
	}
	command := ""
	if cmd != nil {
		command = strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
	}
	_ = store.RecordRefusal(review.Refusal{
		At:      time.Now().UTC(),
		Phase:   phase,
		Command: command,
		Role:    a.Getenv("PRGUIDE_ROLE"),
		Harness: a.Getenv("PRGUIDE_HARNESS"),
		Error:   cmdErr.Error(),
	})
}

func (a *App) refusalsCommand() *cobra.Command {
	var asJSON bool
	var limit int
	cmd := &cobra.Command{
		Use:   "refusals",
		Short: "Show commands prguide refused an agent",
		Long: `Show commands prguide refused an agent.

Inside a review, or with --pr, this prints the refusals recorded for that
review. From the repository root it gathers refusals across every saved
review, newest last.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 0 {
				return fmt.Errorf("--limit cannot be negative (%d)", limit)
			}
			if _, err := workspace.Find(a.Getenv, a.Dir); err != nil && a.pr == 0 {
				return a.allRefusals(cmd, asJSON, limit)
			}
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			refusals, err := s.store.Refusals()
			if err != nil {
				return err
			}
			refusals = tail(refusals, limit)
			if asJSON {
				if refusals == nil {
					refusals = []review.Refusal{}
				}
				return json.NewEncoder(a.Stdout).Encode(refusals)
			}
			if len(refusals) == 0 {
				write(a.Stdout, "No refusals recorded.\n")
				return nil
			}
			for _, rec := range refusals {
				write(a.Stdout, "%s\n", formatRefusal(0, rec))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	cmd.Flags().IntVar(&limit, "limit", 20, "show at most the last N refusals (0 for all)")
	return cmd
}

type repoRefusal struct {
	PR int `json:"pr"`
	review.Refusal
}

func (a *App) allRefusals(cmd *cobra.Command, asJSON bool, limit int) error {
	ws, err := workspace.Locate(cmd.Context(), a.Run, a.Dir)
	if err != nil {
		return err
	}
	entries, _ := os.ReadDir(filepath.Join(ws.Root, "reviews"))
	var all []repoRefusal
	for _, e := range entries {
		number, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		records, err := review.Store{Dir: ws.Review(number).Dir}.Refusals()
		if err != nil {
			continue
		}
		for _, rec := range records {
			all = append(all, repoRefusal{PR: number, Refusal: rec})
		}
	}
	slices.SortStableFunc(all, func(x, y repoRefusal) int {
		return x.At.Compare(y.At)
	})
	all = tail(all, limit)
	if asJSON {
		if all == nil {
			all = []repoRefusal{}
		}
		return json.NewEncoder(a.Stdout).Encode(all)
	}
	if len(all) == 0 {
		write(a.Stdout, "No refusals recorded.\n")
		return nil
	}
	for _, rec := range all {
		write(a.Stdout, "%s\n", formatRefusal(rec.PR, rec.Refusal))
	}
	return nil
}

func tail[T any](items []T, limit int) []T {
	if limit > 0 && len(items) > limit {
		return items[len(items)-limit:]
	}
	return items
}

func formatRefusal(pr int, rec review.Refusal) string {
	var parts []string
	if pr > 0 {
		parts = append(parts, fmt.Sprintf("#%d", pr))
	}
	if !rec.At.IsZero() {
		parts = append(parts, rec.At.UTC().Format(time.RFC3339))
	}
	if rec.Phase != "" {
		parts = append(parts, string(rec.Phase))
	}
	if actor := refusalActor(rec); actor != "" {
		parts = append(parts, actor)
	}
	if rec.Command != "" {
		parts = append(parts, rec.Command)
	}
	if msg := strings.Join(strings.Fields(rec.Error), " "); msg != "" {
		parts = append(parts, msg)
	}
	return strings.Join(parts, "  ")
}

func refusalActor(rec review.Refusal) string {
	switch {
	case rec.Role != "" && rec.Harness != "":
		return rec.Role + "/" + rec.Harness
	case rec.Role != "":
		return rec.Role
	default:
		return rec.Harness
	}
}
