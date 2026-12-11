package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jordanbyron/prguide/internal/pull"
	"github.com/jordanbyron/prguide/internal/review"
	"github.com/jordanbyron/prguide/internal/rex"
)

func (a *App) wrapupCommand() *cobra.Command {
	var quiet bool
	cmd := &cobra.Command{
		Use:   "wrapup",
		Short: "Finish the walkthrough and move on to the summary",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			a.sync(ctx, s)
			r, err := s.store.Update(func(r *review.Review) error {
				if len(r.Steps) == 0 {
					return errors.New("the review has no plan yet")
				}
				if r.Phase == review.Submitted {
					return fmt.Errorf("this review was already submitted: %s", r.ReviewURL)
				}
				r.Phase = review.WrapUp
				return nil
			})
			if err != nil {
				return err
			}
			a.sync(ctx, s)
			if a.fromViewer() {
				a.nudge(ctx, s, r, "nudge-wrapup")
			}
			if quiet {
				return nil
			}
			approved := len(r.Approved())
			write(a.Stdout, "Wrapping up #%d: %d comments approved to post, %d pending.\n",
				r.PR.Number, approved, len(r.Comments)-approved)
			return s.say(a.Stdout, r, "wrapup")
		},
	}
	cmd.Flags().BoolVar(&quiet, "quiet", false, "print nothing")
	return cmd
}

func (a *App) summaryCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "summary", Short: "Write, show or edit the review summary"}
	save := func(s *session, text string) error {
		_, err := s.store.Update(func(r *review.Review) error {
			r.Summary = strings.TrimSpace(text)
			return nil
		})
		return err
	}
	var body string
	set := &cobra.Command{
		Use:   "set",
		Short: "Save the summary",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			text, err := a.body(body, cmd.Flags().Changed("body"))
			if err != nil {
				return err
			}
			if err := save(s, text); err != nil {
				return err
			}
			write(a.Stdout, "Saved the summary. The viewer shows it. The person posts with W there, or tells you to: see `prguide submit --help`.\n")
			return nil
		},
	}
	set.Flags().StringVar(&body, "body", "", "the summary (- or omitted reads standard input)")
	cmd.AddCommand(set, &cobra.Command{
		Use:   "show",
		Short: "Print the summary",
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
			write(a.Stdout, "%s\n", r.Summary)
			return nil
		},
	}, &cobra.Command{
		Use:   "edit",
		Short: "Open the summary in your editor, in a Rex pane beside the viewer",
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
			text, saved, err := a.editText(cmd.Context(), s, "summary", r.Summary, "The summary that opens your review.")
			if err != nil || !saved {
				return err
			}
			return save(s, text)
		},
	})
	return cmd
}

func (a *App) decideCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "decide approve|comment|request-changes",
		Short: "Choose how the review will conclude, without posting it",
		Long: `Choose how the review will conclude, without posting it.

The viewer offers the decision first when the person posts, and submit
posts it. This is the person's call. An agent records it
only when the person has said which one they want.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			if _, err := s.store.Update(func(r *review.Review) error {
				if r.Phase == review.Submitted {
					return fmt.Errorf("this review was already submitted: %s", r.ReviewURL)
				}
				if _, err := pull.Event(r.PR, args[0]); err != nil {
					return err
				}
				r.Event = args[0]
				return nil
			}); err != nil {
				return err
			}
			write(a.Stdout, "Decision: %s. Nothing is posted until you submit.\n", args[0])
			return nil
		},
	}
}

func (a *App) submitCommand() *cobra.Command {
	var event, report string
	var only []string
	var yes, dryRun bool
	cmd := &cobra.Command{
		Use:   "submit [--event approve|comment|request-changes]",
		Short: "Post the summary and comments to GitHub as one review",
		Long: `Post the summary and comments to GitHub as one review.

Only approved comments are posted; pending ones stay behind as drafts.

How a review concludes is the person's call. This asks for confirmation at a
terminal, and --yes is honored only from the viewer's own submit dialog. Run by
an agent, it opens that question in a pane of its own over the viewer and
waits for the person to answer it, so an agent cannot post a review on its
own.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			a.sync(ctx, s)
			r, err := s.store.Load()
			if err != nil {
				return err
			}
			if r.Phase == review.Submitted {
				return fmt.Errorf("this review was already submitted: %s", r.ReviewURL)
			}
			if event == "" {
				event = r.Event
			}
			if event == "" {
				return errors.New("no decision yet: pass --event, or choose one with `prguide decide`")
			}
			sub, err := pull.NewSubmission(r, event, s.cfg.Submit.Footer)
			if err != nil {
				return err
			}
			if dryRun {
				encoder := json.NewEncoder(a.Stdout)
				encoder.SetIndent("", "  ")
				return encoder.Encode(sub)
			}
			// The viewer names the comments its dialog showed, so approvals
			// made while the dialog was open are not posted unseen.
			if cmd.Flags().Changed("only") {
				var approved []string
				for _, c := range r.Approved() {
					approved = append(approved, c.ID)
				}
				if !slices.Equal(approved, only) {
					return errors.New("the approved comments changed since you confirmed, so nothing was posted: look again and confirm")
				}
			}
			// The pane an agent asked for reports back how the person answered.
			tell := func(outcome string) {
				if report != "" {
					_ = os.WriteFile(report, []byte(outcome), 0o644)
				}
			}
			if !yes || !a.fromViewer() {
				if a.byAgent() || !a.IsTerminal() {
					return a.askToSubmit(ctx, s, event)
				}
				// CI and pull request state may have changed since they were last read.
				if standing, err := pull.Stand(ctx, a.Run, s.folder.Worktree(), r.PR); err == nil {
					r.PR.Standing = standing
					_, _ = s.store.Update(func(r *review.Review) error {
						r.PR.Standing = standing
						return nil
					})
					if sub, err = pull.NewSubmission(r, event, s.cfg.Submit.Footer); err != nil {
						return err
					}
				}
				approved := r.Approved()
				offDiff := len(approved) - len(sub.Comments)
				write(a.Stdout, "%s\n\n", sub.Body)
				for _, c := range approved {
					if !c.OffDiff {
						write(a.Stdout, "%s\n\n", commentLine(c))
					}
				}
				if pending := len(r.Comments) - len(approved); pending > 0 {
					write(a.Stdout, "%d pending comments are not approved and stay behind.\n", pending)
				}
				write(a.Stdout, "Checks: %s\n\n", checksLine(r.PR.Checks))
				if offDiff > 0 {
					write(a.Stdout, "Post this to #%d as %q with %d comments (%d in summary)? [y/N] ", r.PR.Number, event, len(approved), offDiff)
				} else {
					write(a.Stdout, "Post this to #%d as %q with %d comments? [y/N] ", r.PR.Number, event, len(approved))
				}
				answer, _ := bufio.NewReader(a.Stdin).ReadString('\n')
				if strings.ToLower(strings.TrimSpace(answer)) != "y" {
					if report != "" {
						tell("declined")
						return nil
					}
					return errors.New("not submitted")
				}
			}
			reviewURL, err := pull.Post(ctx, a.Run, s.folder.Worktree(), r.PR, sub)
			if err != nil {
				tell("failed: " + err.Error())
				return err
			}
			if _, err := s.store.Update(func(r *review.Review) error {
				r.Phase, r.Event, r.ReviewURL = review.Submitted, event, reviewURL
				return nil
			}); err != nil {
				return err
			}
			write(a.Stdout, "Submitted (%s): %s\n", event, reviewURL)
			return nil
		},
	}
	cmd.Flags().StringVar(&event, "event", "", "approve, comment or request-changes")
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the confirmation (honored only from the viewer)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print what would be posted and post nothing")
	cmd.Flags().StringSliceVar(&only, "only", nil, "post only if exactly these comments are approved")
	cmd.Flags().StringVar(&report, "report", "", "write how the person answered to this file")
	_ = cmd.Flags().MarkHidden("only")
	_ = cmd.Flags().MarkHidden("report")
	return cmd
}

// askToSubmit puts submit's question to the person in a pane of its own over
// the viewer, and reports what they answered. It is how an agent the person
// told to post gets the review posted without being able to post it.
func (a *App) askToSubmit(ctx context.Context, s *session, event string) error {
	opened := loadPanes(s.folder)
	if opened.Viewer == "" || !s.viewer.Running(ctx) {
		return errors.New("submitting needs the person: they submit from the viewer with W, or run this in their own terminal")
	}
	report := filepath.Join(s.folder.Dir, "submit.outcome")
	_ = os.Remove(report)
	defer func() { _ = os.Remove(report) }()
	pane := rex.Pane{
		Label: "Post the review", Dir: s.folder.Worktree(),
		Env: map[string]string{"PRGUIDE_REVIEW": s.folder.Dir},
		// A failure stays on screen until the person has read it.
		Command: []string{
			"sh", "-c", `"$0" submit --event "$1" --report "$2" || { printf '\nPress Return to close. '; read -r _; }`,
			a.Self, event, report,
		},
	}
	split := rex.Split{Anchor: opened.Viewer, Ratio: s.cfg.Layout.EditorRatio, Focus: true}
	block, err := a.runFloating(ctx, pane, split, s.cfg.Layout.FloatBounds())
	if err != nil {
		return err
	}
	_ = rex.Close(ctx, a.Run, block)
	r, err := s.store.Load()
	if err != nil {
		return err
	}
	if r.Phase != review.Submitted {
		outcome, _ := os.ReadFile(report)
		if failure, failed := strings.CutPrefix(string(outcome), "failed: "); failed {
			return fmt.Errorf("the person said yes, and posting failed: %s", failure)
		}
		return errors.New("the person did not post the review")
	}
	write(a.Stdout, "Submitted (%s): %s\n", r.Event, r.ReviewURL)
	return nil
}
