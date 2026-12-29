package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jordanbyron/prguide/internal/diff"
	"github.com/jordanbyron/prguide/internal/review"
	"github.com/jordanbyron/prguide/internal/rex"
)

func (a *App) contextCommand() *cobra.Command {
	var role string
	cmd := &cobra.Command{
		Use:   "context",
		Short: "Print the pull request, its changed files and what to do next",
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
			files, err := s.files()
			if err != nil {
				return err
			}
			printPullRequest(a.Stdout, r, files, s.folder.Diff())
			if role == "reviewer" {
				if r.Reviewer.Done {
					write(a.Stdout, "\nYou already finished filing concerns (%d recorded).\n", len(r.Concerns))
					return nil
				}
				return s.say(a.Stdout, r, "concerns")
			}
			phase := effectivePhase(r)
			if phase != review.Planning {
				write(a.Stdout, "\nPhase: %s (%d steps, %d concerns, %d comments).\n",
					phase, len(r.Steps), len(r.ActiveConcerns()), len(r.Comments))
			}
			return a.printPhase(cmd.Context(), s, r)
		},
	}
	cmd.Flags().StringVar(&role, "role", "guide", "who is asking: guide or reviewer")
	return cmd
}

func effectivePhase(r *review.Review) review.Phase {
	if r.Phase != "" {
		return r.Phase
	}
	if len(r.Steps) == 0 {
		return review.Planning
	}
	return review.Walkthrough
}

// printPhase prints the just-in-time inputs and prompt for r's current phase.
// Phase completion commands and `prguide context` both call this, so entering
// a phase and resuming inside it hand the agent the same instructions.
func (a *App) printPhase(ctx context.Context, s *session, r *review.Review) error {
	switch effectivePhase(r) {
	case review.Planning:
		return s.say(a.Stdout, r, "plan")
	case review.Reviewing:
		if r.Reviewer.Harness != "" {
			if r.Reviewer.Done {
				write(a.Stdout, "\n%s has finished reviewing the code. Read its concerns and move on to drafting:\n\n    prguide concern list --wait\n",
					r.Reviewer.Harness)
				return nil
			}
			write(a.Stdout, "\n%s is reviewing the code in another pane. Wait for it to finish:\n\n    prguide concern list --wait\n",
				r.Reviewer.Harness)
			return nil
		}
		return s.say(a.Stdout, r, "concerns")
	case review.Verifying:
		return s.say(a.Stdout, r, "verifying")
	case review.Drafting:
		printConcerns(a.Stdout, r)
		a.printVoice(ctx, s.folder.Workspace())
		return s.say(a.Stdout, r, "comments")
	case review.Walkthrough:
		return s.say(a.Stdout, r, "walkthrough")
	case review.WrapUp:
		approved := r.Approved()
		write(a.Stdout, "\nWrapping up #%d: %d comments approved to post, %d pending.\n",
			r.PR.Number, len(approved), len(r.Comments)-len(approved))
		printApprovedComments(a.Stdout, approved)
		a.printVoice(ctx, s.folder.Workspace())
		return s.say(a.Stdout, r, "wrapup")
	case review.Submitted:
		write(a.Stdout, "\nThis review was already submitted (%s): %s\n", r.Event, r.ReviewURL)
		return nil
	default:
		return s.say(a.Stdout, r, "walkthrough")
	}
}

func printConcerns(w io.Writer, r *review.Review) {
	write(w, "\n## Concerns\n\n")
	active := r.ActiveConcerns()
	if len(active) == 0 {
		write(w, "No concerns.\n")
		return
	}
	for _, c := range active {
		write(w, "%s (step %d)\n", concernLine(c), c.Step)
		if c.Confirmed() && c.Verification.Evidence != "" {
			write(w, "  evidence: %s\n", c.Verification.Evidence)
		}
	}
}

func printApprovedComments(w io.Writer, approved []review.Comment) {
	if len(approved) == 0 {
		write(w, "\n## Approved comments\n\nNone. No inline comments will be posted.\n")
		return
	}
	write(w, "\n## Approved comments\n")
	for _, c := range approved {
		write(w, "\n%s\n", commentLine(c))
	}
}

func printPullRequest(w io.Writer, r *review.Review, files []diff.File, diffPath string) {
	pr := r.PR
	write(w, "# #%d %s\n\n%s by %s\n%s into %s, %.8s..%.8s\n", pr.Number, pr.Title, pr.URL, pr.Author,
		pr.HeadRef, pr.BaseRef, pr.BaseSHA, pr.HeadSHA)
	if state := prStateLine(pr); state != "" {
		write(w, "State: %s\n", state)
	}
	if pr.Own() {
		write(w, "Self-review: %s opened this pull request.\n", pr.Viewer)
	}
	write(w, "Checks: %s\n", checksLine(pr.Checks))
	if approval := pr.Approval(); approval != "" {
		write(w, "%s\n", approval)
	}
	if body := strings.TrimSpace(pr.Body); body != "" {
		write(w, "\n## Description\n\n%s\n", body)
	}
	if len(pr.Commits) > 0 {
		write(w, "\n## Commits\n\n")
		for i, headline := range pr.Commits {
			write(w, "%d. %s\n", i+1, headline)
		}
	}
	write(w, "\n## Changed files\n\nThe full diff is at %s\n", diffPath)
	for _, f := range files {
		write(w, "\n%s (+%d -%d)\n", f.Path, f.Additions, f.Deletions)
		if f.Binary {
			write(w, "  binary\n")
		}
		for i, h := range f.Hunks {
			write(w, "  hunk %d: new lines %d-%d  %s\n", i+1, h.New[0], h.New[1], h.Header)
		}
	}
	if len(pr.Threads) > 0 {
		printThreads(w, pr.Threads)
	}
}

func printThreads(w io.Writer, threads []review.Thread) {
	write(w, "\n## Existing review threads\n")
	for _, t := range threads {
		write(w, "\n- %s\n", threadHeading(t))
		for _, c := range t.Comments {
			writeThreadComment(w, c)
		}
	}
}

func threadHeading(t review.Thread) string {
	loc := t.Path
	if t.Line > 0 {
		if t.StartLine > 0 && t.StartLine < t.Line {
			loc = fmt.Sprintf("%s:%d-%d", t.Path, t.StartLine, t.Line)
		} else {
			loc = fmt.Sprintf("%s:%d", t.Path, t.Line)
		}
	}
	if t.Side == diff.Old {
		loc += " (old)"
	}
	var tags []string
	if t.Resolved {
		tags = append(tags, "resolved")
	}
	if t.Outdated {
		tags = append(tags, "outdated")
	}
	if len(tags) > 0 {
		return fmt.Sprintf("`%s` [%s]", loc, strings.Join(tags, ", "))
	}
	return fmt.Sprintf("`%s`", loc)
}

func writeThreadComment(w io.Writer, c review.ThreadComment) {
	lines := strings.Split(strings.TrimSpace(c.Body), "\n")
	write(w, "  - @%s: %s\n", c.Author, lines[0])
	for _, line := range lines[1:] {
		if line == "" {
			write(w, "\n")
		} else {
			write(w, "    %s\n", line)
		}
	}
}

func (a *App) planCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "plan", Short: "Save or show the walkthrough plan"}
	var pane bool
	current := &cobra.Command{
		Use: "current", Short: "Read the current page of the review guide", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			if pane {
				viewer := a.Getenv("REX_BLOCK")
				if viewer == "" {
					return fmt.Errorf("opening the guide needs a Rex pane")
				}
				page := rex.Pane{
					Label: "Review guide", Dir: s.folder.Worktree(),
					Env:     map[string]string{"PRGUIDE_REVIEW": s.folder.Dir},
					Command: []string{"sh", "-c", `"$0" plan current | LESS= LESSSECURE=1 less -~ -P' q  Back to diff '`, a.Self},
				}
				split := rex.Split{Anchor: viewer, Ratio: s.cfg.Layout.EditorRatio, Focus: true}
				_, err = a.runFloating(ctx, page, split, s.cfg.Layout.FloatBounds())
				return err
			}
			r, err := s.store.Load()
			if err != nil {
				return err
			}
			printGuidePage(a.Stdout, r)
			return nil
		},
	}
	current.Flags().BoolVar(&pane, "pane", false, "open over the diff in Rex")
	cmd.AddCommand(current)
	cmd.AddCommand(&cobra.Command{
		Use:   "set",
		Short: "Save the plan read as JSON from standard input",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			files, err := s.files()
			if err != nil {
				return err
			}
			var plan review.Plan
			decoder := json.NewDecoder(a.Stdin)
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&plan); err != nil {
				return fmt.Errorf("the plan is not the JSON prguide expects: %w", err)
			}
			r, err := s.store.Update(func(r *review.Review) error { return r.SetPlan(plan, files) })
			if err != nil {
				return err
			}
			// A new plan starts at the overview, which shows no notes.
			a.sync(cmd.Context(), s)
			write(a.Stdout, "Saved the plan: %d steps. The viewer now shows the overview.\n", len(r.Steps))
			if last := r.Steps[len(r.Steps)-1]; last.Leftover {
				write(a.Stdout, "\nThe plan put these in no step, so they are in a last step, \"%s\":\n", last.Title)
				for _, change := range last.Changes {
					write(a.Stdout, "  - %s\n", changeLine(change))
				}
				write(a.Stdout, "Save the plan again if any of them belongs in a step of yours.\n")
			}
			if r.Phase == review.Reviewing {
				return a.printPhase(cmd.Context(), s, r)
			}
			return nil
		},
	}, &cobra.Command{
		Use:   "show",
		Short: "Print the plan",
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
			write(a.Stdout, "%s\n", r.Overview)
			for i := range r.Steps {
				write(a.Stdout, "\n")
				printStep(a.Stdout, r, i+1)
			}
			return nil
		},
	})
	return cmd
}

func changeLine(ch review.Change) string {
	if len(ch.Hunks) == 0 {
		return ch.Path
	}
	numbers := make([]string, 0, len(ch.Hunks))
	for _, h := range ch.Hunks {
		numbers = append(numbers, fmt.Sprint(h.Number))
	}
	return ch.Path + " hunks " + strings.Join(numbers, ", ")
}

func printStep(w io.Writer, r *review.Review, number int) {
	printStepWithConcerns(w, r, number, func(c review.Concern) bool { return c.Step == number && !c.Hidden() })
}

func printStepWithConcerns(w io.Writer, r *review.Review, number int, visible func(review.Concern) bool) {
	if number == 0 {
		write(w, "Overview\n\n%s\n", r.Overview)
		return
	}
	step := r.Steps[number-1]
	write(w, "Step %d of %d: %s\n\n%s\n\n", number, len(r.Steps), step.Title, step.Description)
	if len(step.Context) > 0 {
		for _, c := range step.Context {
			write(w, "%s: %s\n", c.Label, c.Text)
		}
		write(w, "\n")
	}
	for _, ch := range step.Changes {
		write(w, "  %s\n", changeLine(ch))
	}
	for _, c := range r.Concerns {
		if visible(c) {
			write(w, "  %s\n", concernLine(c))
		}
	}
	for _, c := range r.Comments {
		if c.Step == number {
			write(w, "  %s\n", commentLine(c))
		}
	}
}

func (a *App) nitsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "nits [show|hide]",
		Short: "Unfold or fold the current step's minor concerns",
		Long: `Unfold or fold the current step's minor concerns.

A concern filed with --severity low is a nit. Nits stay folded so each step
opens on what matters; with no argument this switches between the two.`,
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{"show", "hide"},
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			r, err := s.store.Update(func(r *review.Review) error {
				switch {
				case len(args) == 0:
					r.Nits = !r.Nits
				case args[0] == "show" || args[0] == "hide":
					r.Nits = args[0] == "show"
				default:
					return fmt.Errorf("%q is not show or hide", args[0])
				}
				return nil
			})
			if err != nil {
				return err
			}
			a.sync(cmd.Context(), s)
			if r.Nits {
				write(a.Stdout, "Showing this step's nits.\n")
			} else {
				write(a.Stdout, "Nits are folded.\n")
			}
			return nil
		},
	}
}

func (a *App) stepCommand() *cobra.Command {
	var quiet bool
	show := &cobra.Command{
		Use:   "show <overview|next|prev|number>",
		Short: "Move the viewer to a step",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			r, err := s.store.Update(func(r *review.Review) error { return r.Go(args[0]) })
			if err != nil {
				return err
			}
			a.sync(cmd.Context(), s)
			if a.fromViewer() {
				a.nudge(cmd.Context(), s, r, "nudge-step")
			}
			if !quiet {
				printStep(a.Stdout, r, r.Current)
			}
			return nil
		},
	}
	show.Flags().BoolVar(&quiet, "quiet", false, "print nothing")
	cmd := &cobra.Command{Use: "step", Short: "Move between the steps of the walkthrough"}
	cmd.AddCommand(show)
	return cmd
}

func (a *App) showCommand() *cobra.Command {
	var side string
	cmd := &cobra.Command{
		Use:   "show <path:line>",
		Short: "Scroll the viewer to a specific file and line",
		Long: `Scroll the viewer to a specific file and line.

Bring a line into sight while answering a question in chat. Pass --side old
for a line on the old side of the diff.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			path, line, err := parseLocation(args[0])
			if err != nil {
				return err
			}
			parsedSide, err := diff.ParseSide(side)
			if err != nil {
				return err
			}
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			files, err := s.files()
			if err != nil {
				return err
			}
			file, ok := diff.Find(files, path)
			if !ok {
				return fmt.Errorf("%s is not in the diff", path)
			}
			if file.Binary {
				return fmt.Errorf("%s is a binary file", file.Path)
			}
			if err := s.viewer.Navigate(ctx, file.Path, parsedSide, line); err != nil {
				if r, loadErr := s.store.Load(); loadErr == nil && r.Current > 0 &&
					(r.Phase == review.Reviewing || r.Phase == review.Verifying || r.Phase == review.Drafting || r.Phase == review.Walkthrough) {
					if step := r.StepAt(files, file.Path, parsedSide, line); step > 0 && step != r.Current {
						return fmt.Errorf("%w (that line is in step %d; move there with `prguide step show %d`)", err, step, step)
					}
				}
				return err
			}
			write(a.Stdout, "Showing %s.\n", where(file.Path, parsedSide, line))
			return nil
		},
	}
	cmd.Flags().StringVar(&side, "side", "new", "new for the changed file, old for a removed line")
	return cmd
}

func parseLocation(arg string) (string, int, error) {
	i := strings.LastIndex(arg, ":")
	if i <= 0 || i == len(arg)-1 {
		return "", 0, fmt.Errorf("%q is not path:line", arg)
	}
	line, err := strconv.Atoi(arg[i+1:])
	if err != nil || line < 1 {
		return "", 0, fmt.Errorf("%q is not path:line", arg)
	}
	return arg[:i], line, nil
}

func printGuidePage(w io.Writer, r *review.Review) {
	phase := effectivePhase(r)
	write(w, "#%d  %s\n\n", r.PR.Number, phase)
	switch phase {
	case review.Planning:
		write(w, "%s\n\nWaiting for the plan.\n", r.PR.Title)
	case review.WrapUp, review.Submitted:
		write(w, "Checks: %s\n\n", checksLine(r.PR.Checks))
		if r.Summary == "" && phase == review.WrapUp {
			write(w, "Waiting for the summary.\n")
		} else {
			write(w, "%s\n", r.Summary)
		}
		approved := r.Approved()
		printApprovedComments(w, approved)
		if len(r.Comments) > len(approved) {
			write(w, "\n## Pending comments (excluded)\n")
			for _, c := range r.Comments {
				if !c.Approved {
					write(w, "\n%s\n", commentLine(c))
				}
			}
		}
		if r.Phase == review.Submitted {
			write(w, "\n%s\n", r.ReviewURL)
		}
	default:
		printStepWithConcerns(w, r, r.Current, r.ShowsConcern)
		if r.Current == 0 {
			for i, step := range r.Steps {
				write(w, "\n%d. %s\n", i+1, step.Title)
			}
		}
	}
}
