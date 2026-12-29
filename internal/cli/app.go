// Package cli is the prguide command: the commands a person, the agents and
// the viewer's key bindings all run to move a review along.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jordanbyron/prguide/internal/config"
	"github.com/jordanbyron/prguide/internal/diff"
	"github.com/jordanbyron/prguide/internal/hunk"
	"github.com/jordanbyron/prguide/internal/prompt"
	"github.com/jordanbyron/prguide/internal/review"
	"github.com/jordanbyron/prguide/internal/workspace"
)

// Runner runs the outside programs: git, gh, rex and the viewer.
type Runner interface {
	Run(ctx context.Context, dir, name string, args ...string) ([]byte, error)
	RunInput(ctx context.Context, dir string, stdin []byte, name string, args ...string) ([]byte, error)
}

// Viewer is the diff viewer a review is read in. Hunk is the one
// implementation; another viewer joins by implementing this and a launch
// command.
type Viewer interface {
	Running(ctx context.Context) bool
	PutNote(ctx context.Context, n hunk.Note) (string, error)
	RemoveNote(ctx context.Context, id string) error
	Notes(ctx context.Context, kind string) ([]hunk.Note, error)
	Selection(ctx context.Context) (hunk.Selection, bool)
	Navigate(ctx context.Context, path string, side diff.Side, line int) error
}

// App is the command with everything it reaches outside itself.
type App struct {
	Run    Runner
	Getenv func(string) string
	Dir    string
	Home   string
	Self   string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// IsTerminal reports whether a person is at the keyboard to confirm.
	IsTerminal func() bool
	// Foreground runs a program on this terminal until it exits, which is
	// how start --here puts the viewer in the pane it was run in.
	Foreground func(ctx context.Context, dir string, env map[string]string, argv []string) error
	// RunWithEnv runs a non-interactive program with extra environment
	// variables, used to invoke verifier harnesses in a scratch worktree.
	RunWithEnv func(ctx context.Context, dir string, env map[string]string, argv []string) ([]byte, error)
	// NewViewer builds the viewer for a worktree; tests replace it.
	NewViewer func(worktree string) Viewer

	pr int
}

// Command builds the prguide command tree.
func (a *App) Command() *cobra.Command {
	if a.NewViewer == nil {
		a.NewViewer = func(worktree string) Viewer { return hunk.Session{Run: a.Run, Worktree: worktree} }
	}
	root := &cobra.Command{
		Use:           "prguide",
		Short:         "Walk through a pull request with an agent as your guide",
		Version:       version(),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().IntVar(&a.pr, "pr", 0, "act on this pull request's review instead of the one you are in")
	root.SetIn(a.Stdin)
	root.SetOut(a.Stdout)
	root.SetErr(a.Stderr)
	root.AddCommand(
		a.startCommand(), a.contextCommand(), a.chatCommand(), a.planCommand(), a.stepCommand(), a.showCommand(), a.nitsCommand(),
		a.concernCommand(), a.commentCommand(), a.noteCommand(), a.syncCommand(),
		a.wrapupCommand(), a.summaryCommand(), a.decideCommand(), a.submitCommand(),
		a.checksCommand(), a.webCommand(),
		a.voiceCommand(), a.promptsCommand(), a.statusCommand(), a.refusalsCommand(), a.cleanCommand(), a.versionCommand(),
	)
	return root
}

// Execute runs the command tree and records agent command refusals in the
// active review's log without changing the error returned to the caller.
func (a *App) Execute(ctx context.Context, args []string) error {
	root := a.Command()
	if args == nil {
		args = []string{}
	}
	root.SetArgs(args)
	cmd, err := root.ExecuteContextC(ctx)
	if err != nil && a.byAgent() && !errors.Is(err, context.Canceled) {
		a.recordRefusal(ctx, cmd, err)
	}
	return err
}

// stampedVersion is set with -ldflags -X by the Homebrew formula, whose
// build from a release tarball has no VCS info for Go to stamp.
var stampedVersion string

func version() string {
	if stampedVersion != "" {
		return stampedVersion
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	return info.Main.Version
}

func (a *App) versionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		Run: func(_ *cobra.Command, _ []string) {
			write(a.Stdout, "%s\n", version())
		},
	}
}

// session is one review opened for a command.
type session struct {
	folder  workspace.Review
	store   review.Store
	cfg     config.Config
	prompts prompt.Library
	viewer  Viewer
	// notesLock is held while this process puts notes in the viewer.
	notesLock *os.File
}

func (a *App) userConfigDir() string {
	if dir := a.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "prguide")
	}
	return filepath.Join(a.Home, ".config", "prguide")
}

func (a *App) settings(ws workspace.Workspace) (config.Config, prompt.Library, error) {
	cfg, err := config.Load(filepath.Join(a.userConfigDir(), "config.toml"), ws.Config())
	library := prompt.Library{Dirs: []string{ws.Prompts(), filepath.Join(a.userConfigDir(), "prompts")}}
	return cfg, library, err
}

func (a *App) reviewFolder(ctx context.Context) (workspace.Review, error) {
	if a.pr != 0 {
		ws, err := workspace.Locate(ctx, a.Run, a.Dir)
		if err != nil {
			return workspace.Review{}, err
		}
		return ws.Review(a.pr), nil
	}
	return workspace.Find(a.Getenv, a.Dir)
}

func (a *App) open(ctx context.Context) (*session, error) {
	folder, err := a.reviewFolder(ctx)
	if err != nil {
		return nil, err
	}
	store := review.Store{Dir: folder.Dir}
	if !store.Exists() {
		return nil, fmt.Errorf("no review in %s: start one with `prguide start <pr>`", folder.Dir)
	}
	cfg, library, err := a.settings(folder.Workspace())
	if err != nil {
		return nil, err
	}
	if loadPanes(folder).Mobile || a.Getenv("PRGUIDE_MOBILE") == "1" {
		cfg.UseMobileLayout()
	}
	return &session{folder: folder, store: store, cfg: cfg, prompts: library, viewer: a.NewViewer(folder.Worktree())}, nil
}

func (s *session) files() ([]diff.File, error) {
	data, err := os.ReadFile(s.folder.Diff())
	if err != nil {
		return nil, fmt.Errorf("reading the saved diff: %w", err)
	}
	return diff.Parse(string(data))
}

// verifyData holds only the anchor, diff hunk and claim for verify.md.
type verifyData struct {
	ID       string
	Path     string
	Line     int
	Side     string
	Kind     string
	Severity string
	Claim    string
	Hunk     string
}

// promptData is what every prompt template can use.
type promptData struct {
	PR         review.PullRequest
	SelfReview bool
	Reviewer   string
	Verifier   string
	Worktree   string
	Diff       string
	Step       int
	// Lenses and Depth are what the person chose to look for and how hard.
	// Looking is the text of each chosen lens.
	Lenses  []string
	Depth   string
	Looking string
	Pending []review.Concern
	Verify  verifyData
}

func (s *session) promptData(r *review.Review) (promptData, error) {
	data := promptData{
		PR: r.PR, SelfReview: r.PR.Own(), Reviewer: r.Reviewer.Harness, Verifier: harnessName(s.cfg.Roles.Verifier),
		Worktree: s.folder.Worktree(), Diff: s.folder.Diff(), Step: r.Current,
		Lenses: r.Lenses, Depth: r.Depth, Pending: r.PendingVerifications(),
	}
	// A review saved before there was a choice looks for everything.
	if len(data.Lenses) == 0 {
		data.Lenses = config.Default().Review.Lenses
	}
	if data.Depth == "" {
		data.Depth = config.Default().Review.Depth
	}
	var looking []string
	for _, lens := range data.Lenses {
		// A lens whose file has since gone is left out; start checked it. One
		// that is there and broken is the person's to fix.
		if _, _, err := s.prompts.Source(prompt.Lens(lens)); err != nil {
			continue
		}
		text, err := s.prompts.Render(prompt.Lens(lens), data)
		if err != nil {
			return data, err
		}
		looking = append(looking, text)
	}
	data.Looking = strings.Join(looking, "\n\n")
	return data, nil
}

// render fills a prompt with what it can say about r.
func (s *session) render(name string, r *review.Review) (string, error) {
	data, err := s.promptData(r)
	if err != nil {
		return "", err
	}
	return s.prompts.Render(name, data)
}

// renderVerify builds the isolated verification prompt for c without the
// reviewer's reasoning chain, overview or other concerns.
func (s *session) renderVerify(r *review.Review, c review.Concern, files []diff.File, worktree string) (string, error) {
	var hunkCtx string
	if file, ok := diff.Find(files, c.Path); ok {
		hunkCtx = file.HunkContext(c.Side, c.Line)
	}
	side := "new"
	if c.Side == diff.Old {
		side = "old"
	}
	data := promptData{
		PR:       r.PR,
		Worktree: worktree,
		Diff:     s.folder.Diff(),
		Verify: verifyData{
			ID:       c.ID,
			Path:     c.Path,
			Line:     c.Line,
			Side:     side,
			Kind:     kindOf(c),
			Severity: c.Severity,
			Claim:    c.Note,
			Hunk:     hunkCtx,
		},
	}
	return s.prompts.Render("verify", data)
}

func (s *session) verifyPolicy(r *review.Review) review.VerifyPolicy {
	depth := r.Depth
	if depth == "" {
		depth = config.Default().Review.Depth
	}
	kinds := s.cfg.Review.VerifyKinds
	if len(kinds) == 0 {
		kinds = config.Default().Review.VerifyKinds
	}
	severities := s.cfg.Review.VerifySeverity
	if len(severities) == 0 {
		severities = config.Default().Review.VerifySeverity
	}
	return review.VerifyPolicy{
		Enabled:    s.cfg.Review.VerifyEnabled(depth),
		Kinds:      kinds,
		Severities: severities,
	}
}

func (a *App) runWithEnv(ctx context.Context, dir string, env map[string]string, argv []string) ([]byte, error) {
	if a.RunWithEnv != nil {
		return a.RunWithEnv(ctx, dir, env, argv)
	}
	if len(argv) == 0 {
		return nil, errors.New("empty command")
	}
	return a.Run.Run(ctx, dir, argv[0], argv[1:]...)
}

func (s *session) say(w io.Writer, r *review.Review, names ...string) error {
	for _, name := range names {
		text, err := s.render(name, r)
		if err != nil {
			return err
		}
		if text != "" {
			write(w, "\n%s\n", text)
		}
	}
	return nil
}

// body returns the text given by flag, or standard input when the flag is
// "-" or was not given. A flag given as "" is empty text, not a request to
// read, and a person who typed nothing at a terminal is told so, not kept
// waiting.
func (a *App) body(flag string, given bool) (string, error) {
	if given && flag != "-" {
		return strings.TrimSpace(flag), nil
	}
	if !given && a.IsTerminal != nil && a.IsTerminal() {
		return "", errors.New("no text given: pass it with the flag or pipe it in")
	}
	data, err := io.ReadAll(a.Stdin)
	if err != nil {
		return "", fmt.Errorf("reading standard input: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

func (a *App) fromViewer() bool { return a.Getenv("PRGUIDE_VIEWER") == "1" && !a.byAgent() }

// byAgent reports whether the command runs in a pane prguide opened for an
// agent. Some harnesses give their commands a terminal, so a terminal alone
// does not mean a person is at it. This catches an agent's mistake; an agent
// set on posting could call gh itself.
func (a *App) byAgent() bool { return a.Getenv("PRGUIDE_AGENT") == "1" }

// write prints to the person or the agent. A write that fails has nowhere
// better to be reported.
func write(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}
