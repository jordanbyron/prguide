package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jordanbyron/prguide/internal/config"
	"github.com/jordanbyron/prguide/internal/diff"
	"github.com/jordanbyron/prguide/internal/hunk"
	"github.com/jordanbyron/prguide/internal/prompt"
	"github.com/jordanbyron/prguide/internal/pull"
	"github.com/jordanbyron/prguide/internal/review"
	"github.com/jordanbyron/prguide/internal/rex"
	"github.com/jordanbyron/prguide/internal/status"
	"github.com/jordanbyron/prguide/internal/workspace"
)

// panes records the Rex panes a review opened, so a later command can reach
// the guide or split the editor beside the viewer.
type panes struct {
	Mobile bool   `json:"mobile,omitempty"`
	Viewer string `json:"viewer"`
	Guide  string `json:"guide,omitempty"`
	// GuideLayer is the floating layer the guide sits in, when it floats.
	GuideLayer string `json:"guideLayer,omitempty"`
	Reviewer   string `json:"reviewer,omitempty"`
}

func panesPath(folder workspace.Review) string { return filepath.Join(folder.Dir, "panes.json") }

func loadPanes(folder workspace.Review) panes {
	var p panes
	if data, err := os.ReadFile(panesPath(folder)); err == nil {
		_ = json.Unmarshal(data, &p)
	}
	return p
}

func (a *App) startCommand() *cobra.Command {
	var guide, reviewer, depth string
	var lenses []string
	var noLaunch, restart, here, mobile bool
	var sessionID string
	cmd := &cobra.Command{
		Use:   "start [pull-request]",
		Short: "Check out a pull request and open the guided review in a new Rex tab",
		Long: `Check out a pull request and open the guided review in a new Rex tab.

The pull request is a number, a URL or a branch, as gh pr view takes it.
Starting a review that already exists picks it up where it stood.

With --here the viewer runs in the pane the command was typed in and the
command stays until the viewer closes, reporting where the review stands as
OSC 7501 program status. That is what lets a launcher such as agent-inbox
start a review and track it like an agent. --session gives the review an id
of the launcher's choosing, and a later start with the same id and no pull
request picks that review up.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			ctx := cmd.Context()
			viewerBlock := ""
			title := ""
			if here {
				if noLaunch {
					return errors.New("--here opens the viewer, so it cannot go with --no-launch")
				}
				if viewerBlock = a.Getenv("REX_BLOCK"); viewerBlock == "" {
					return errors.New("--here needs a Rex pane to run in, and REX_BLOCK is not set")
				}
				a.report(status.Record{State: status.Working, Msg: "Opening the review"})
				defer func() {
					if err != nil {
						a.report(status.Record{State: status.Failed, Title: title, Msg: err.Error()})
						a.pauseOnError(ctx, err)
					}
				}()
			}
			ws, err := workspace.Locate(ctx, a.Run, a.Dir)
			if err != nil {
				return err
			}
			ref, err := reference(ws, args, sessionID)
			if err != nil {
				return err
			}
			cfg, library, err := a.settings(ws)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("guide") {
				cfg.Roles.Guide = guide
			}
			if cmd.Flags().Changed("reviewer") {
				cfg.Roles.Reviewer = reviewer
			}
			for _, name := range []string{cfg.Roles.Guide, cfg.Roles.Reviewer} {
				if name != "" && name != "none" && len(cfg.Harnesses[name].Command) == 0 {
					return fmt.Errorf("no harness named %q in the config", name)
				}
			}

			pr, err := pull.Fetch(ctx, a.Run, a.Dir, ref)
			if err != nil {
				return err
			}
			title = status.Title(pr)
			if err := a.checkRemote(ctx, cfg.Remote, pr); err != nil {
				return err
			}
			folder := ws.Review(pr.Number)
			store := review.Store{Dir: folder.Dir}
			if err := checkResumable(store, pr, restart); err != nil {
				return err
			}
			look := cfg.Review
			if !store.Exists() || restart {
				if wanted, err := a.stillWanted(pr, here); err != nil || !wanted {
					return err
				}
				if here && a.asksLook(cmd, look) {
					a.report(status.Record{State: status.Blocked, Kind: "question", Title: title, Msg: "What should the review look for?"})
				}
				if look, err = a.chooseLook(cmd, library, cfg.Review, lenses, depth); err != nil {
					return err
				}
				if here {
					a.report(status.Record{State: status.Working, Title: title, Msg: "Checking out the pull request"})
				}
			} else if cmd.Flags().Changed("lens") || cmd.Flags().Changed("depth") {
				write(a.Stderr, "This review is already under way, so it keeps what it was looking for. Run again with --restart to change that.\n")
			}
			if _, err = workspace.Open(ctx, a.Run, a.Dir); err != nil {
				return err
			}
			write(a.Stderr, "Checking out #%d %s\n", pr.Number, pr.Title)
			if pr.BaseSHA, err = folder.Checkout(ctx, a.Run, cfg.Remote, pr.Number, pr.BaseRef, pr.HeadSHA, pr.MergeCommit); err != nil {
				return err
			}
			patch, err := folder.SaveDiff(ctx, a.Run, pr.BaseSHA, pr.HeadSHA)
			if err != nil {
				return err
			}
			if strings.TrimSpace(patch) == "" {
				return errors.New("the pull request has no changes to review")
			}
			if pr.Threads, err = pull.Threads(ctx, a.Run, a.Dir, pr); err != nil {
				return err
			}

			r, err := beginReview(store, pr, harnessName(cfg.Roles.Reviewer), look, restart)
			if err != nil {
				return err
			}
			if sessionID != "" {
				if err := os.WriteFile(folder.Session(), []byte(sessionID+"\n"), 0o644); err != nil {
					return fmt.Errorf("saving the session id: %w", err)
				}
			}

			extensionPath, err := hunk.WriteExtension(folder.Extension())
			if err != nil {
				return err
			}
			env := map[string]string{
				"PRGUIDE_REVIEW": folder.Dir,
				"PRGUIDE_BIN":    a.Self,
				"PATH":           filepath.Dir(a.Self) + string(os.PathListSeparator) + a.Getenv("PATH"),
			}
			if mobile {
				cfg.UseMobileLayout()
				env["PRGUIDE_MOBILE"] = "1"
			}
			viewerPane := rex.Pane{
				Label: fmt.Sprintf("PR #%d", pr.Number), Dir: folder.Worktree(), Env: env,
				Command: hunk.Command(pr.BaseSHA, pr.HeadSHA, extensionPath, cfg.Viewer.Args),
			}
			if noLaunch {
				prefix := ""
				if mobile {
					prefix = "PRGUIDE_MOBILE=1 "
				}
				write(a.Stdout, "Review ready in %s\nOpen the viewer with:\n  cd %s && %sPRGUIDE_REVIEW=%s PRGUIDE_BIN=%s %s\n",
					folder.Dir, folder.Worktree(), prefix, folder.Dir, a.Self, strings.Join(viewerPane.Command, " "))
				return nil
			}
			s := &session{folder: folder, store: store, cfg: cfg, prompts: library}
			opened, err := a.launch(ctx, s, r, viewerPane, env, viewerBlock)
			if err != nil {
				return err
			}
			opened.Mobile = mobile
			data, _ := json.MarshalIndent(opened, "", "  ")
			if err := os.WriteFile(panesPath(folder), data, 0o644); err != nil {
				return fmt.Errorf("saving the panes: %w", err)
			}
			if here {
				return a.view(ctx, store, viewerPane, opened)
			}
			write(a.Stdout, "Opened the review of #%d in a new Rex tab.\n", pr.Number)
			return nil
		},
	}
	cmd.Flags().StringVar(&guide, "guide", "", "harness that plans the steps and drafts comments (default from config)")
	cmd.Flags().StringVar(&reviewer, "reviewer", "", "harness that reads the code for concerns; none leaves that to the guide")
	cmd.Flags().StringSliceVar(&lenses, "lens", nil, "what to look for, such as bugs,design,questions (default from config, or asked)")
	cmd.Flags().StringVar(&depth, "depth", "", "how hard to look: quick, standard or deep (default from config, or asked)")
	cmd.Flags().BoolVar(&noLaunch, "no-launch", false, "prepare the review without opening any panes")
	cmd.Flags().BoolVar(&mobile, "mobile", false, "wrap the diff and use full-width panes for phones (P reads the current step)")
	cmd.Flags().BoolVar(&here, "here", false, "run the viewer in this pane and stay until it closes, reporting status to Rex")
	cmd.Flags().StringVar(&sessionID, "session", "", "an id to know this review by; given alone, it picks that review up")
	cmd.Flags().BoolVar(&restart, "restart", false, "discard the saved review and begin again")
	return cmd
}

func harnessName(name string) string {
	if name == "none" {
		return ""
	}
	return name
}

// beginReview returns the saved review of pr when it is still about the same
// commit, and a new one otherwise. A review of an older commit is kept until
// the person asks to restart, because its comments may no longer sit on lines
// the new diff shows.
// checkResumable refuses a saved review whose pull request has moved on. It
// runs before the checkout, so a refusal leaves the worktree and the saved
// diff on the commit the saved review is about.
func checkResumable(store review.Store, pr review.PullRequest, restart bool) error {
	if !store.Exists() || restart {
		return nil
	}
	saved, err := store.Load()
	if err != nil {
		return err
	}
	if saved.PR.HeadSHA != pr.HeadSHA {
		return fmt.Errorf("#%d has new commits since this review began (%.8s, now %.8s): run again with --restart to review it afresh",
			pr.Number, saved.PR.HeadSHA, pr.HeadSHA)
	}
	return nil
}

// chooseLook settles what a new review looks for and how hard. The flags
// decide when given. Otherwise a person at a terminal is asked, with the
// config's answer as the default, because the right depth differs from one
// pull request to the next.
func (a *App) chooseLook(cmd *cobra.Command, library prompt.Library, look config.Review, lenses []string, depth string) (config.Review, error) {
	available := library.Lenses()
	if cmd.Flags().Changed("lens") {
		look.Lenses = lenses
	}
	if cmd.Flags().Changed("depth") {
		look.Depth = depth
	}
	if a.asksLook(cmd, look) {
		chosen, err := a.ask(fmt.Sprintf("Look for which of %s?", strings.Join(available, ", ")), strings.Join(look.Lenses, ","))
		if err != nil {
			return look, err
		}
		look.Lenses = []string{chosen}
		if look.Depth, err = a.ask(fmt.Sprintf("How deep: %s?", strings.Join(review.Depths, ", ")), look.Depth); err != nil {
			return look, err
		}
	}
	// However they were given, the names are split on commas and spaces and
	// each lens is kept once.
	var named []string
	for _, lens := range strings.FieldsFunc(strings.Join(look.Lenses, ","), func(r rune) bool { return r == ',' || r == ' ' }) {
		if !slices.Contains(named, lens) {
			named = append(named, lens)
		}
	}
	look.Lenses = named
	if len(look.Lenses) == 0 {
		return look, fmt.Errorf("the review has nothing to look for: choose from %s", strings.Join(available, ", "))
	}
	for _, lens := range look.Lenses {
		if !slices.Contains(available, lens) {
			return look, fmt.Errorf("no lens named %q: there are %s", lens, strings.Join(available, ", "))
		}
	}
	if !slices.Contains(review.Depths, look.Depth) {
		return look, fmt.Errorf("%q is not a depth: use %s", look.Depth, strings.Join(review.Depths, ", "))
	}
	return look, nil
}

// stillWanted tells the person, before a new review begins, that someone has
// already approved the pull request. When it is also ready to merge, a person
// at a terminal is asked whether to review it anyway, and Return says yes.
func (a *App) stillWanted(pr review.PullRequest, here bool) (bool, error) {
	approval := pr.Approval()
	if approval == "" {
		return true, nil
	}
	write(a.Stderr, "#%d %s\n", pr.Number, approval)
	if !pr.ReadyToMerge() || a.IsTerminal == nil || !a.IsTerminal() {
		return true, nil
	}
	if here {
		a.report(status.Record{State: status.Blocked, Kind: "question", Title: status.Title(pr), Msg: approval})
	}
	answer, err := a.ask("Review it anyway?", "yes")
	if err != nil {
		return false, err
	}
	if answer = strings.ToLower(answer); answer == "n" || answer == "no" {
		write(a.Stderr, "No review started.\n")
		if here {
			a.report(status.Record{State: status.Idle, Title: status.Title(pr), Msg: approval})
		}
		return false, nil
	}
	return true, nil
}

var errNoAnswer = errors.New("no answer, so no review was started")

// ask puts a question to the person before a review starts and returns their
// answer, or fallback when they press Return. Closing the input calls the
// review off. It reads one byte at a time so that nothing past the answer is
// taken from the next question.
func (a *App) ask(question, fallback string) (string, error) {
	write(a.Stderr, "%s [%s]: ", question, fallback)
	var line []byte
	b := make([]byte, 1)
	var err error
	for {
		var n int
		if n, err = a.Stdin.Read(b); n == 1 {
			if b[0] == '\n' {
				break
			}
			line = append(line, b[0])
		}
		if err != nil {
			break
		}
	}
	answer := strings.TrimSpace(string(line))
	if err != nil && answer == "" {
		write(a.Stderr, "\n")
		return "", errNoAnswer
	}
	if answer == "" {
		return fallback, nil
	}
	return answer, nil
}

// pauseOnError keeps a --here failure on screen until the person has read it;
// otherwise the pane closes the instant prguide exits and the error disappears
// with it.
func (a *App) pauseOnError(ctx context.Context, err error) {
	if a.IsTerminal == nil || !a.IsTerminal() || ctx.Err() != nil || errors.Is(err, errNoAnswer) {
		return
	}
	write(a.Stderr, "prguide: %s\n\nPress Return to close. ", err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		b := make([]byte, 1)
		for {
			n, readErr := a.Stdin.Read(b)
			if (n == 1 && b[0] == '\n') || readErr != nil {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-ctx.Done():
		write(a.Stderr, "\n")
	}
}

// asksLook reports whether chooseLook will put its questions to the person.
func (a *App) asksLook(cmd *cobra.Command, look config.Review) bool {
	asked := cmd.Flags().Changed("lens") || cmd.Flags().Changed("depth")
	return !asked && look.Ask && a.IsTerminal != nil && a.IsTerminal()
}

// reference returns what names the pull request to review: the argument, or
// with none the review saved under the session id.
func reference(ws workspace.Workspace, args []string, sessionID string) (string, error) {
	if len(args) == 1 {
		return args[0], nil
	}
	if sessionID == "" {
		return "", errors.New("name a pull request: a number, a URL or a branch")
	}
	saved, ok := ws.BySession(sessionID)
	if !ok {
		return "", fmt.Errorf("no review was started under session %s in this repository", sessionID)
	}
	return saved.Number(), nil
}

// checkRemote refuses a pull request from another repository than the one
// the remote points at. A link can come from anywhere, and the checkout would
// otherwise fetch that number from the wrong place.
func (a *App) checkRemote(ctx context.Context, remote string, pr review.PullRequest) error {
	out, err := a.Run.Run(ctx, a.Dir, "git", "remote", "get-url", remote)
	if err != nil {
		// The checkout reports a missing remote in its own words.
		return nil
	}
	here := pull.RemoteRepo(strings.TrimSpace(string(out)))
	if here == "" || strings.EqualFold(here, pr.Repo) {
		return nil
	}
	return fmt.Errorf("#%d belongs to %s, and this checkout's %s remote is %s: start the review from a clone of %s",
		pr.Number, pr.Repo, remote, here, pr.Repo)
}

// report writes a status record to the pane's terminal.
func (a *App) report(rec status.Record) { write(a.Stdout, "%s", rec.Sequence()) }

// view runs the viewer in this pane until the person closes it. While it
// runs, the review's standing is reported whenever another command changes
// it; the viewer owns the screen, and a status record draws nothing on it.
func (a *App) view(ctx context.Context, store review.Store, pane rex.Pane, opened panes) error {
	watching, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		var last status.Record
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			if r, err := store.Load(); err == nil {
				if rec := status.Of(r); rec != last {
					a.report(rec)
					last = rec
				}
			}
			select {
			case <-watching.Done():
				return
			case <-tick.C:
			}
		}
	}()
	err := a.Foreground(ctx, pane.Dir, pane.Env, pane.Command)
	stop()
	<-stopped
	// The agents were opened for this viewer and have nothing to guide
	// without it. A later start opens them again from the saved review.
	closing := context.WithoutCancel(ctx)
	for _, block := range []string{opened.Guide, opened.Reviewer} {
		if block != "" {
			_ = rex.Close(closing, a.Run, block)
		}
	}
	if err != nil {
		return err
	}
	if r, loadErr := store.Load(); loadErr == nil {
		a.report(status.Closed(r))
	}
	return nil
}

func beginReview(store review.Store, pr review.PullRequest, reviewer string, look config.Review, restart bool) (*review.Review, error) {
	if store.Exists() && !restart {
		return store.Update(func(r *review.Review) error {
			r.PR.Standing = pr.Standing
			r.PR.Threads = pr.Threads
			if pr.Viewer != "" {
				r.PR.Viewer = pr.Viewer
			}
			if len(r.PR.Commits) == 0 {
				r.PR.Commits = pr.Commits
			}
			return nil
		})
	}
	r := &review.Review{
		PR: pr, Phase: review.Planning, Reviewer: review.Reviewer{Harness: reviewer},
		Lenses: look.Lenses, Depth: look.Depth,
	}
	return r, store.Create(r)
}

// launch opens the review's panes. viewerBlock is the pane the viewer will
// run in when the caller runs it itself; with none, the viewer gets a new tab.
func (a *App) launch(ctx context.Context, s *session, r *review.Review, viewerPane rex.Pane, env map[string]string, viewerBlock string) (panes, error) {
	opened := panes{Viewer: viewerBlock}
	var err error
	if opened.Viewer == "" {
		if opened.Viewer, err = rex.OpenTab(ctx, a.Run, viewerPane); err != nil {
			return opened, err
		}
	}
	agentPane := func(role, harness, promptName string) (rex.Pane, error) {
		brief, err := s.render(promptName, r)
		if err != nil {
			return rex.Pane{}, err
		}
		paneEnv := map[string]string{
			"PRGUIDE_AGENT":   "1",
			"PRGUIDE_ROLE":    promptName,
			"PRGUIDE_HARNESS": harness,
		}
		maps.Copy(paneEnv, env)
		return rex.Pane{Label: role, Dir: s.folder.Worktree(), Env: paneEnv, Command: s.cfg.Command(harness, brief)}, nil
	}
	layout := s.cfg.Layout
	anchor := opened.Viewer
	if guide := harnessName(s.cfg.Roles.Guide); guide != "" {
		pane, err := agentPane("Guide", guide, "guide")
		if err != nil {
			return opened, err
		}
		floating := layout.Guide == "float"
		split := rex.Split{Anchor: opened.Viewer, Direction: layout.Guide, Ratio: layout.GuideRatio, Focus: !floating}
		if floating {
			split.Direction = "below"
		}
		if opened.Guide, err = rex.OpenSplit(ctx, a.Run, pane, split); err != nil {
			return opened, err
		}
		anchor = opened.Guide
		if floating {
			anchor = opened.Viewer
			if opened.GuideLayer, err = rex.Float(ctx, a.Run, opened.Guide, layout.FloatBounds()); err != nil {
				return opened, err
			}
			if err := rex.ShowLayer(ctx, a.Run, opened.Viewer, opened.GuideLayer, false); err != nil {
				return opened, err
			}
		}
	}
	if r.Reviewer.Harness != "" && !r.Reviewer.Done {
		pane, err := agentPane("Reviewer", r.Reviewer.Harness, "reviewer")
		if err != nil {
			return opened, err
		}
		split := rex.Split{Anchor: anchor, Direction: layout.Reviewer, Ratio: layout.ReviewerRatio}
		if opened.Reviewer, err = rex.OpenSplit(ctx, a.Run, pane, split); err != nil {
			return opened, err
		}
	}
	return opened, nil
}

func (a *App) chatCommand() *cobra.Command {
	var file, side string
	var line int
	var draft bool
	cmd := &cobra.Command{
		Use:   "chat [show|hide]",
		Short: "Summon, focus or dismiss the guide's pane",
		Long: `Summon, focus or dismiss the guide's pane.

With the default layout the guide floats over the viewer and starts out of
sight. This brings it forward to ask it something and puts it away again; the
guide keeps working either way. With no argument it switches between the two,
or focuses the guide when it sits in a split pane.

With --file, or with --draft, --file and --line, it brings the guide forward
and types the location into its input without pressing Return, so you can
finish the sentence yourself.`,
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{"show", "hide"},
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			prefill, err := chatPrefill(file, side, line, cmd.Flags().Changed("line"), cmd.Flags().Changed("side"), draft)
			if err != nil {
				return err
			}
			action := ""
			if len(args) == 1 {
				action = args[0]
				if action != "show" && action != "hide" {
					return fmt.Errorf("%q is not show or hide", action)
				}
			}
			if action == "hide" && prefill != "" {
				return errors.New("cannot pre-fill a prompt while hiding the guide")
			}
			opened := loadPanes(s.folder)
			if opened.Guide == "" {
				return errors.New("this review has no guide pane")
			}
			if opened.GuideLayer == "" {
				if action == "hide" {
					return errors.New("the guide is not in a floating pane: set guide = \"float\" under [layout] and start the review again")
				}
				if err := rex.Focus(ctx, a.Run, opened.Guide); err != nil {
					return err
				}
				if prefill != "" {
					return rex.Type(ctx, a.Run, opened.Guide, prefill)
				}
				return nil
			}
			inside := opened.Viewer
			if inside == "" {
				inside = opened.Guide
			}
			show := action == "show" || prefill != ""
			if action == "" && prefill == "" {
				showing, err := rex.LayerShowing(ctx, a.Run, inside, opened.GuideLayer)
				if err != nil {
					return err
				}
				show = !showing
			}
			if show {
				// The layout may have changed since the review opened.
				_ = rex.MoveLayer(ctx, a.Run, inside, opened.GuideLayer, s.cfg.Layout.FloatBounds())
			}
			if err := rex.ShowLayer(ctx, a.Run, inside, opened.GuideLayer, show); err != nil {
				return err
			}
			if prefill != "" {
				return rex.Type(ctx, a.Run, opened.Guide, prefill)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "pre-fill this file path in the guide's input")
	cmd.Flags().IntVar(&line, "line", 0, "pre-fill this line number with --file")
	cmd.Flags().StringVar(&side, "side", "new", "new for the changed file, old for a removed line")
	cmd.Flags().BoolVar(&draft, "draft", false, "pre-fill a request to draft a comment on --file and --line")
	return cmd
}

func chatPrefill(file, side string, line int, lineGiven, sideGiven, draft bool) (string, error) {
	if lineGiven && line < 1 {
		return "", errors.New("--line must be positive")
	}
	if line > 0 && file == "" {
		return "", errors.New("--line needs --file")
	}
	if sideGiven && line == 0 {
		return "", errors.New("--side needs --line")
	}
	if draft && (file == "" || line == 0) {
		return "", errors.New("--draft needs --file and --line")
	}
	if file == "" {
		return "", nil
	}
	parsedSide, err := diff.ParseSide(side)
	if err != nil {
		return "", err
	}
	if draft {
		return fmt.Sprintf("Draft a comment on %s: ", where(file, parsedSide, line)), nil
	}
	if line > 0 {
		return fmt.Sprintf("%s: ", where(file, parsedSide, line)), nil
	}
	return fmt.Sprintf("%s: ", file), nil
}

// nudge types a prompt into the guide's pane. An empty prompt says nothing,
// which is how a person turns a nudge off.
func (a *App) nudge(ctx context.Context, s *session, r *review.Review, promptName string) {
	guide := loadPanes(s.folder).Guide
	if guide == "" {
		return
	}
	text, err := s.render(promptName, r)
	if err != nil || text == "" {
		return
	}
	if err := rex.Say(ctx, a.Run, guide, strings.Join(strings.Fields(text), " ")); err != nil {
		write(a.Stderr, "%s\n", err)
	}
}
