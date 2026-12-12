package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jordanbyron/prguide/internal/prompt"
	"github.com/jordanbyron/prguide/internal/pull"
	"github.com/jordanbyron/prguide/internal/review"
	"github.com/jordanbyron/prguide/internal/rex"
	"github.com/jordanbyron/prguide/internal/voice"
	"github.com/jordanbyron/prguide/internal/workspace"
)

func (a *App) voiceCommand() *cobra.Command {
	var refresh bool
	cmd := &cobra.Command{
		Use:   "voice",
		Short: "Print how you write review comments, for an agent drafting as you",
		Long: `Print how you write review comments, for an agent drafting as you.

Two sources are printed. The first is voice.md in your prguide config folder,
where you describe your style in your own words. The second is a sample of
review comments you have posted, read from GitHub once and kept in the
repository's .prguide folder; --refresh reads it again.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ws, err := workspace.Open(cmd.Context(), a.Run, a.Dir)
			if err != nil {
				return err
			}
			described, sample, err := a.readVoice(cmd.Context(), ws, refresh)
			if err != nil {
				return err
			}
			writeVoice(a.Stdout, described, sample)
			return nil
		},
	}
	cmd.Flags().BoolVar(&refresh, "refresh", false, "read your recent comments from GitHub again")
	return cmd
}

func (a *App) readVoice(ctx context.Context, ws workspace.Workspace, refresh bool) (described, sample string, err error) {
	if data, readErr := os.ReadFile(filepath.Join(a.userConfigDir(), "voice.md")); readErr == nil {
		described = strings.TrimSpace(string(data))
	}
	data, readErr := os.ReadFile(ws.Voice())
	if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
		return described, "", fmt.Errorf("reading the voice sample: %w", readErr)
	}
	if readErr != nil || refresh {
		collected, collectErr := voice.Collect(ctx, a.Run, a.Dir)
		if collectErr != nil {
			return described, "", collectErr
		}
		if err := os.MkdirAll(ws.Root, 0o755); err != nil {
			return described, "", fmt.Errorf("creating %s: %w", ws.Root, err)
		}
		if err := os.WriteFile(ws.Voice(), []byte(collected), 0o644); err != nil {
			return described, "", fmt.Errorf("saving the voice sample: %w", err)
		}
		data = []byte(collected)
	}
	return described, strings.TrimSpace(string(data)), nil
}

func writeVoice(w io.Writer, described, sample string) {
	if described != "" {
		write(w, "How they describe their own review style:\n\n%s\n\n", described)
	}
	if sample == "" {
		write(w, "No posted review comments were found to learn from.\n")
		return
	}
	write(w, "%s\n", sample)
}

// printVoice prints the person's review voice inline when entering a phase
// that writes as them. A GitHub failure does not block the phase: whatever is
// already on disk is still shown.
func (a *App) printVoice(ctx context.Context, ws workspace.Workspace) {
	described, sample, err := a.readVoice(ctx, ws, false)
	if err != nil {
		write(a.Stderr, "could not load voice sample: %v\n", err)
	}
	write(a.Stdout, "\n## Review voice\n\n")
	if err != nil {
		if described != "" {
			write(a.Stdout, "How they describe their own review style:\n\n%s\n", described)
		} else {
			write(a.Stdout, "No voice sample is available.\n")
		}
		return
	}
	writeVoice(a.Stdout, described, sample)
}

func (a *App) promptsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "prompts",
		Short: "See and change what prguide tells the agents",
		Long: `See and change what prguide tells the agents.

Every instruction an agent gets is a Markdown template. To change how reviews
are run, eject a prompt and edit the copy: one in the repository's
.prguide/prompts folder applies to that repository, and one in your config
folder applies everywhere.`,
	}
	user := prompt.Library{Dirs: []string{filepath.Join(a.userConfigDir(), "prompts")}}
	library := func(cmd *cobra.Command) prompt.Library {
		ws, err := workspace.Locate(cmd.Context(), a.Run, a.Dir)
		if err != nil {
			return user
		}
		return prompt.Library{Dirs: append([]string{ws.Prompts()}, user.Dirs...)}
	}
	var repo bool
	eject := &cobra.Command{
		Use:   "eject <name>",
		Short: "Copy a built-in prompt to where you can edit it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			text, err := prompt.Default(args[0])
			if err != nil {
				return err
			}
			dir := filepath.Join(a.userConfigDir(), "prompts")
			if repo {
				ws, err := workspace.Open(cmd.Context(), a.Run, a.Dir)
				if err != nil {
					return err
				}
				dir = ws.Prompts()
			}
			path := filepath.Join(dir, args[0]+".md")
			if _, err := os.Stat(path); err == nil {
				return fmt.Errorf("%s already exists", path)
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("creating %s: %w", dir, err)
			}
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				return fmt.Errorf("writing %s: %w", path, err)
			}
			write(a.Stdout, "%s\n", path)
			return nil
		},
	}
	eject.Flags().BoolVar(&repo, "repo", false, "put the copy in this repository's .prguide/prompts")
	cmd.AddCommand(eject, &cobra.Command{
		Use:   "list",
		Short: "List the prompts and where each comes from",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			lib := library(cmd)
			names := prompt.Names()
			for _, lens := range lib.Lenses() {
				if !slices.Contains(names, prompt.Lens(lens)) {
					names = append(names, prompt.Lens(lens))
				}
			}
			sort.Strings(names)
			for _, name := range names {
				_, path, err := lib.Source(name)
				if err != nil {
					return err
				}
				if path == "" {
					path = "built in"
				}
				write(a.Stdout, "%-14s %s\n", name, path)
			}
			return nil
		},
	}, &cobra.Command{
		Use:   "show <name>",
		Short: "Print a prompt as it stands",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			lib := library(cmd)
			text, _, err := lib.Source(args[0])
			if err != nil {
				return err
			}
			write(a.Stdout, "%s", text)
			return nil
		},
	})
	return cmd
}

// prStateLine describes a pull request's state when it is draft, closed or
// merged, or "" for an ordinary open pull request.
func prStateLine(pr review.PullRequest) string {
	switch {
	case pr.Closed() && pr.IsDraft:
		return pr.State + " (draft)"
	case pr.Closed():
		return pr.State
	case pr.IsDraft && pr.State != "":
		return pr.State + " (draft)"
	case pr.IsDraft:
		return "draft"
	default:
		return ""
	}
}

// checksLine sums the CI checks up in a line, failures first and by name.
func checksLine(checks []review.Check) string {
	if len(checks) == 0 {
		return "no checks reported"
	}
	names := map[string][]string{}
	for _, c := range checks {
		names[c.State] = append(names[c.State], c.Name)
	}
	var parts []string
	if failed := names["fail"]; len(failed) > 0 {
		parts = append(parts, fmt.Sprintf("%d failing (%s)", len(failed), strings.Join(failed, ", ")))
	}
	if pending := names["pending"]; len(pending) > 0 {
		parts = append(parts, fmt.Sprintf("%d running (%s)", len(pending), strings.Join(pending, ", ")))
	}
	if n := len(names["pass"]); n > 0 {
		parts = append(parts, fmt.Sprintf("%d passed", n))
	}
	if n := len(names["skipped"]); n > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", n))
	}
	return strings.Join(parts, ", ")
}

func (a *App) checksCommand() *cobra.Command {
	var quiet bool
	cmd := &cobra.Command{
		Use:   "checks",
		Short: "Read the pull request's CI checks and approvals from GitHub again",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			r, err := s.store.Load()
			if err != nil {
				return err
			}
			standing, err := pull.Stand(ctx, a.Run, s.folder.Worktree(), r.PR)
			if err != nil {
				return err
			}
			if _, err := s.store.Update(func(r *review.Review) error {
				r.PR.Standing = standing
				return nil
			}); err != nil {
				return err
			}
			if !quiet {
				write(a.Stdout, "Checks: %s\n", checksLine(standing.Checks))
				if approval := standing.Approval(); approval != "" {
					write(a.Stdout, "%s\n", approval)
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&quiet, "quiet", false, "print nothing")
	return cmd
}

func (a *App) webCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "web",
		Short: "Open the pull request in your browser, or the review once it is posted",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			r, err := s.store.Load()
			if err != nil {
				return err
			}
			if r.Phase == review.Submitted {
				return rex.Open(cmd.Context(), a.Run, r.ReviewURL)
			}
			if _, err := a.Run.Run(cmd.Context(), s.folder.Worktree(), "gh", "pr", "view", r.PR.URL, "--web"); err != nil {
				return fmt.Errorf("opening the pull request: %w", err)
			}
			return nil
		},
	}
}

func (a *App) statusCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show where the review stands, or list the reviews in this repository",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := workspace.Find(a.Getenv, a.Dir); err != nil && a.pr == 0 {
				return a.listReviews(cmd)
			}
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			r, err := s.store.Load()
			if err != nil {
				return err
			}
			write(a.Stdout, "#%d %s\nphase: %s\nchecks: %s\n", r.PR.Number, r.PR.Title, r.Phase, checksLine(r.PR.Checks))
			if state := prStateLine(r.PR); state != "" {
				write(a.Stdout, "state: %s\n", state)
			}
			if r.PR.Own() {
				write(a.Stdout, "self-review: you opened this pull request\n")
			}
			if approval := r.PR.Approval(); approval != "" {
				write(a.Stdout, "%s\n", approval)
			}
			if len(r.Lenses) > 0 {
				write(a.Stdout, "looking for: %s, %s depth\n", strings.Join(r.Lenses, ", "), r.Depth)
			}
			if r.Reviewer.Harness != "" {
				write(a.Stdout, "reviewer: %s (done: %t)\n", r.Reviewer.Harness, r.Reviewer.Done)
			}
			if refusals, err := s.store.Refusals(); err == nil && len(refusals) > 0 {
				write(a.Stdout, "refusals: %d\n", len(refusals))
			}
			if settled, total := r.VerificationProgress(); total > 0 {
				confirmed, refuted := 0, 0
				for _, c := range r.Concerns {
					if c.Confirmed() {
						confirmed++
					} else if c.Refuted() {
						refuted++
					}
				}
				write(a.Stdout, "verification: %d/%d settled (%d confirmed, %d refuted)\n", settled, total, confirmed, refuted)
			}
			if len(r.Steps) == 0 {
				return nil
			}
			write(a.Stdout, "\n")
			printStep(a.Stdout, r, r.Current)
			approved := len(r.Approved())
			write(a.Stdout, "\n%d steps, %d concerns, %d comments approved to post, %d pending\n",
				len(r.Steps), len(r.ActiveConcerns()), approved, len(r.Comments)-approved)
			if r.Event != "" {
				write(a.Stdout, "decision: %s\n", r.Event)
			}
			if at, ok := s.viewer.Selection(cmd.Context()); ok {
				write(a.Stdout, "the person's cursor: %s\n", at)
			}
			if r.Summary != "" {
				write(a.Stdout, "\nSummary:\n%s\n", r.Summary)
			}
			return nil
		},
	}
}

func (a *App) listReviews(cmd *cobra.Command) error {
	ws, err := workspace.Locate(cmd.Context(), a.Run, a.Dir)
	if err != nil {
		return err
	}
	entries, _ := os.ReadDir(filepath.Join(ws.Root, "reviews"))
	if len(entries) == 0 {
		write(a.Stdout, "No reviews here. Start one with `prguide start <pr>`.\n")
		return nil
	}
	for _, e := range entries {
		number, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		r, err := review.Store{Dir: ws.Review(number).Dir}.Load()
		if err != nil {
			continue
		}
		write(a.Stdout, "#%d %-11s %s\n", number, r.Phase, r.PR.Title)
	}
	return nil
}

func (a *App) cleanCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "clean <number>",
		Short: "Remove a review's worktree and everything saved about it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			number, err := strconv.Atoi(strings.TrimPrefix(args[0], "#"))
			if err != nil {
				return fmt.Errorf("%q is not a pull request number", args[0])
			}
			ws, err := workspace.Locate(cmd.Context(), a.Run, a.Dir)
			if err != nil {
				return err
			}
			folder := ws.Review(number)
			if _, err := os.Stat(folder.Dir); err != nil {
				return fmt.Errorf("no review of #%d here", number)
			}
			if err := folder.Remove(cmd.Context(), a.Run); err != nil {
				return err
			}
			write(a.Stdout, "Removed the review of #%d.\n", number)
			return nil
		},
	}
}
