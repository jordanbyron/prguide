package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/jordanbyron/prguide/internal/diff"
	"github.com/jordanbyron/prguide/internal/hunk"
	"github.com/jordanbyron/prguide/internal/review"
	"github.com/jordanbyron/prguide/internal/rex"
)

func where(path string, side diff.Side, line int) string {
	if side == diff.Old {
		return fmt.Sprintf("%s:%d (old)", path, line)
	}
	return fmt.Sprintf("%s:%d", path, line)
}

func concernLine(c review.Concern) string {
	tags := []string{kindOf(c)}
	if c.Severity != "" {
		tags = append(tags, c.Severity)
	}
	if c.Blocking {
		tags = append(tags, "blocking")
	}
	if c.Verification != nil && c.Verification.Status != "" {
		tags = append(tags, string(c.Verification.Status))
	}
	if c.Dismissed != "" {
		if c.Kept {
			tags = append(tags, "kept")
		} else {
			tags = append(tags, "dismissed")
		}
	}
	line := fmt.Sprintf("%s [%s] %s  %s", c.ID, strings.Join(tags, ", "), where(c.Path, c.Side, c.Line), c.Note)
	if c.Dismissed != "" {
		line += fmt.Sprintf(" (reason: %s)", c.Dismissed)
	}
	return line
}

func kindOf(c review.Concern) string {
	if c.Kind == "" {
		return "bug"
	}
	return c.Kind
}

func commentWhere(c review.Comment) string {
	loc := fmt.Sprintf("%s:%d", c.Path, c.Line)
	if c.StartLine != 0 {
		loc = fmt.Sprintf("%s:%d-%d", c.Path, c.StartLine, c.Line)
	}
	if c.Side == diff.Old {
		return loc + " (old)"
	}
	return loc
}

func commentLine(c review.Comment) string {
	tags := []string{c.Author, standing(c)}
	if c.OffDiff {
		tags = append(tags, "off-diff")
	}
	return fmt.Sprintf("%s (%s) %s  %s", c.ID, strings.Join(tags, ", "), commentWhere(c), c.Body)
}

// standing says whether a comment will be posted.
func standing(c review.Comment) string {
	if c.Approved {
		return "approved"
	}
	return "pending"
}

// The marks label prguide's notes in the viewer, which is also how sync tells
// its own stray notes from ones another tool left in the same session.
const (
	concernMark = " · concern"
	commentMark = " · comment"
)

func concernNote(c review.Concern) hunk.Note {
	label := c.ID + concernMark
	if c.Kind != "" {
		label = c.ID + " · " + c.Kind + concernMark
	}
	if c.Severity != "" {
		label += " · " + c.Severity
	}
	if c.Source != "" {
		label += " · " + c.Source
	}
	return hunk.Note{Path: c.Path, Side: c.Side, Line: c.Line, Label: label, Body: c.Note}
}

func commentNote(c review.Comment) hunk.Note {
	label := c.ID + commentMark + " · " + standing(c)
	if c.OffDiff {
		label += " · off-diff"
	}
	return hunk.Note{Path: c.Path, Side: c.Side, Line: c.Line, Label: label, Body: c.Body}
}

// showComment puts the comment's current text in the viewer and takes down
// the note it replaces. The new note goes up first, so the viewer's report
// that the old one was removed finds no comment still pointing at it.
func (s *session) showComment(ctx context.Context, id string) {
	defer s.lockNotes()()
	if !s.viewer.Running(ctx) {
		return
	}
	r, err := s.store.Load()
	if err != nil {
		return
	}
	c, err := r.Comment(id)
	if err != nil || !r.ShowsComment(*c) {
		return
	}
	noteID, err := s.viewer.PutNote(ctx, commentNote(*c))
	if err != nil {
		return
	}
	old := c.NoteID
	_, _ = s.store.Update(func(r *review.Review) error {
		if c, err := r.Comment(id); err == nil {
			c.NoteID = noteID
		}
		return nil
	})
	_ = s.viewer.RemoveNote(ctx, old)
}

// hide takes notes off the screen without dropping what they stand for. The
// review forgets each note before the viewer removes it, so the viewer's
// report of the removal is not taken for the person deleting a comment.
func (s *session) hide(ctx context.Context, noteIDs []string) {
	noteIDs = slices.DeleteFunc(noteIDs, func(id string) bool { return id == "" })
	if len(noteIDs) == 0 {
		return
	}
	_, _ = s.store.Update(func(r *review.Review) error {
		for i := range r.Concerns {
			if slices.Contains(noteIDs, r.Concerns[i].NoteID) {
				r.Concerns[i].NoteID = ""
			}
		}
		for i := range r.Comments {
			if slices.Contains(noteIDs, r.Comments[i].NoteID) {
				r.Comments[i].NoteID = ""
			}
		}
		return nil
	})
	for _, id := range noteIDs {
		_ = s.viewer.RemoveNote(ctx, id)
	}
}

// lockNotes makes this process the only one putting notes in the viewer and
// returns the unlock. A key press in the viewer and an agent's command often
// sync at the same moment, and two of them would each put up the same note.
// The viewer has no lock of its own, hence a file; a holder may lock again.
func (s *session) lockNotes() (unlock func()) {
	if s.notesLock != nil {
		return func() {}
	}
	lock, err := os.OpenFile(filepath.Join(s.folder.Dir, "notes.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return func() {}
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		_ = lock.Close()
		return func() {}
	}
	s.notesLock = lock
	return func() {
		s.notesLock = nil
		_ = lock.Close()
	}
}

func (s *session) showConcern(ctx context.Context, c review.Concern) {
	defer s.lockNotes()()
	if !s.viewer.Running(ctx) {
		return
	}
	// Another command may have shown this concern while this one waited for
	// the lock, so the note to replace is read now.
	r, err := s.store.Load()
	if err != nil {
		return
	}
	at := slices.IndexFunc(r.Concerns, func(saved review.Concern) bool { return saved.ID == c.ID })
	if at < 0 || !r.ShowsConcern(r.Concerns[at]) {
		return
	}
	c = r.Concerns[at]
	noteID, err := s.viewer.PutNote(ctx, concernNote(c))
	if err != nil {
		return
	}
	_, _ = s.store.Update(func(r *review.Review) error {
		for i := range r.Concerns {
			if r.Concerns[i].ID == c.ID {
				r.Concerns[i].NoteID = noteID
			}
		}
		return nil
	})
	_ = s.viewer.RemoveNote(ctx, c.NoteID)
}

func (a *App) concernCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "concern", Short: "File and list what the person should look hard at"}

	var file, side, kind, severity, note, source string
	var line int
	var blocking bool
	add := &cobra.Command{
		Use:   "add",
		Short: "File a concern on a line of the diff",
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
			parsedSide, err := diff.ParseSide(side)
			if err != nil {
				return err
			}
			text, err := a.body(note, cmd.Flags().Changed("note"))
			if err != nil {
				return err
			}
			var added review.Concern
			_, err = s.store.Update(func(r *review.Review) error {
				if source == "" {
					source = r.Reviewer.Harness
				}
				added, err = r.AddConcern(review.Concern{
					Path: file, Line: line, Side: parsedSide, Note: text, Kind: kind, Severity: severity, Blocking: blocking, Source: source,
				}, files)
				return err
			})
			if err != nil {
				return err
			}
			s.showConcern(cmd.Context(), added)
			write(a.Stdout, "Filed %s\n", concernLine(added))
			return nil
		},
	}
	add.Flags().StringVar(&file, "file", "", "path of the changed file")
	add.Flags().IntVar(&line, "line", 0, "line number the concern is about")
	add.Flags().StringVar(&side, "side", "new", "new for the changed file, old for a removed line")
	add.Flags().StringVar(&kind, "kind", "bug", "bug, design or question")
	add.Flags().StringVar(&severity, "severity", "", "high, medium or low; low is a nit, folded until the person asks")
	add.Flags().StringVar(&note, "note", "", "what could go wrong (- or omitted reads standard input)")
	add.Flags().StringVar(&source, "source", "", "who found it (default: the reviewer harness)")
	add.Flags().BoolVar(&blocking, "blocking", false, "file a high-severity merge blocker outside the chosen lenses")
	_ = add.MarkFlagRequired("file")
	_ = add.MarkFlagRequired("line")

	var wait, asJSON, includeAll bool
	list := &cobra.Command{
		Use:   "list",
		Short: "List the concerns",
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
			for wait && r.Reviewer.Harness != "" && !r.Reviewer.Done {
				select {
				case <-cmd.Context().Done():
					return cmd.Context().Err()
				case <-time.After(2 * time.Second):
				}
				if r, err = s.store.Load(); err != nil {
					return err
				}
			}
			if wait && r.Reviewer.Harness != "" && r.Phase == review.Reviewing {
				if r, err = s.store.Update(func(r *review.Review) error {
					return r.AdvanceFromReviewer(s.verifyPolicy(r))
				}); err != nil {
					return err
				}
			}
			listed := r.ActiveConcerns()
			if includeAll {
				listed = r.Concerns
			}
			if asJSON {
				return json.NewEncoder(a.Stdout).Encode(listed)
			}
			if wait && (r.Phase == review.Verifying || r.Phase == review.Drafting) {
				return a.printPhase(cmd.Context(), s, r)
			}
			if len(listed) == 0 {
				write(a.Stdout, "No concerns.\n")
			}
			for _, c := range listed {
				write(a.Stdout, "%s (step %d)\n", concernLine(c), c.Step)
				if c.Verification != nil && c.Verification.Evidence != "" {
					write(a.Stdout, "  evidence: %s\n", c.Verification.Evidence)
				}
			}
			if r.Reviewer.Harness != "" && !r.Reviewer.Done {
				write(a.Stdout, "\n%s is still reviewing; --wait waits for it.\n", r.Reviewer.Harness)
			}
			return nil
		},
	}
	list.Flags().BoolVar(&wait, "wait", false, "wait until the reviewer has finished, then say what to do next")
	list.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	list.Flags().BoolVar(&includeAll, "all", false, "include refuted concerns")

	var dismissReason string
	var keepNote bool
	dismiss := &cobra.Command{
		Use:   "dismiss <id>",
		Short: "Resolve a concern without drafting a review comment",
		Long: `Resolve a concern without drafting a review comment.

Records why the concern does not need a comment to the author. By default the
dismissed concern stays out of the walkthrough; pass --keep to keep it visible
inline as a note for the person reviewing.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			text, err := a.body(dismissReason, cmd.Flags().Changed("reason"))
			if err != nil {
				return err
			}
			var updated review.Concern
			if _, err := s.store.Update(func(r *review.Review) error {
				updated, err = r.DismissConcern(args[0], text, keepNote)
				return err
			}); err != nil {
				return err
			}
			if updated.Hidden() {
				s.hide(ctx, []string{updated.NoteID})
			} else {
				s.showConcern(ctx, updated)
			}
			if updated.Kept {
				write(a.Stdout, "Kept %s as a note (%s)\n", updated.ID, updated.Dismissed)
			} else {
				write(a.Stdout, "Dismissed %s (%s)\n", updated.ID, updated.Dismissed)
			}
			return nil
		},
	}
	dismiss.Flags().StringVar(&dismissReason, "reason", "", "why this concern does not need a comment (- or omitted reads standard input)")
	dismiss.Flags().BoolVar(&keepNote, "keep", false, "keep the concern visible inline as a note for the person")

	var manifestFile string
	done := &cobra.Command{
		Use:   "done [manifest]",
		Short: "Finish looking for concerns with a per-file coverage manifest",
		Long: `Finish looking for concerns with a per-file coverage manifest.

Reads a JSON object from standard input or a file mapping every changed path in
the diff to either the array of concern IDs filed on it or a short clean note.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			files, err := s.files()
			if err != nil {
				return err
			}
			coverage, err := a.readCoverage(manifestFile, args)
			if err != nil {
				return err
			}
			r, err := s.store.Update(func(r *review.Review) error {
				if r.Reviewer.Harness != "" {
					return r.FinishReviewer(coverage, files)
				}
				return r.FinishReviewing(coverage, files, s.verifyPolicy(r))
			})
			if err != nil {
				return err
			}
			if r.Reviewer.Harness != "" {
				write(a.Stdout, "Recorded %d concerns. You are finished.\n", len(r.Concerns))
				// The reviewer's work is done and the guide is the one to talk
				// to, so its pane goes. This comes last: the command may be
				// running in that pane.
				if opened := loadPanes(s.folder); opened.Reviewer != "" && !s.cfg.Layout.KeepReviewer {
					closing := opened.Reviewer
					opened.Reviewer = ""
					if data, err := json.MarshalIndent(opened, "", "  "); err == nil {
						_ = os.WriteFile(panesPath(s.folder), data, 0o644)
					}
					_ = rex.Close(cmd.Context(), a.Run, closing)
				}
				return nil
			}
			switch r.Phase {
			case review.Verifying:
				write(a.Stdout, "Recorded %d concerns (%d to verify).\n", len(r.ActiveConcerns()), len(r.PendingVerifications()))
				return a.printPhase(cmd.Context(), s, r)
			case review.Drafting:
				write(a.Stdout, "Recorded %d concerns.\n", len(r.ActiveConcerns()))
				return a.printPhase(cmd.Context(), s, r)
			default:
				write(a.Stdout, "Recorded %d concerns.\n", len(r.ActiveConcerns()))
				return nil
			}
		},
	}
	done.Flags().StringVar(&manifestFile, "file", "", "path to a JSON coverage manifest (- or omitted reads standard input)")

	cmd.AddCommand(add, list, dismiss, a.concernVerifyCommand(), a.concernVerdictCommand(), &cobra.Command{
		Use:   "rm <id>",
		Short: "Drop a concern",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			var removed review.Concern
			if _, err := s.store.Update(func(r *review.Review) error {
				removed, err = r.RemoveConcern(args[0])
				return err
			}); err != nil {
				return err
			}
			_ = s.viewer.RemoveNote(cmd.Context(), removed.NoteID)
			write(a.Stdout, "Dropped %s\n", removed.ID)
			return nil
		},
	}, done)
	return cmd
}

func (a *App) concernVerifyCommand() *cobra.Command {
	var runHarness, runAll bool
	var verifier string
	cmd := &cobra.Command{
		Use:   "verify [id]",
		Short: "Print or run an independent verification prompt for a concern",
		Long: `Print or run an independent verification prompt for a concern.

With a concern id alone, this prints the isolated verify prompt containing
only the anchor, diff hunk and claim. With --run or --all, this runs the
configured verifier harness in a temporary detached git worktree so the
viewer's worktree stays clean.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			if runAll && len(args) > 0 {
				return errors.New("--all verifies every pending concern: leave the id out")
			}
			if !runAll && len(args) == 0 {
				return errors.New("name a concern id, or pass --all")
			}
			r, err := s.store.Load()
			if err != nil {
				return err
			}
			files, err := s.files()
			if err != nil {
				return err
			}
			if !runHarness && !runAll {
				c, err := r.Concern(args[0])
				if err != nil {
					return err
				}
				text, err := s.renderVerify(r, c, files, s.folder.Worktree())
				if err != nil {
					return err
				}
				write(a.Stdout, "%s\n", text)
				return nil
			}
			if verifier == "" {
				verifier = harnessName(s.cfg.Roles.Verifier)
			}
			if verifier == "" {
				return errors.New("no verifier configured: set verifier under [roles] in config.toml or pass --verifier")
			}
			if len(s.cfg.VerifyCommand(verifier, "")) == 0 {
				return fmt.Errorf("no harness named %q in the config", verifier)
			}
			wasVerifying := r.Phase == review.Verifying
			var targets []review.Concern
			if runAll {
				targets = r.PendingVerifications()
				if len(targets) == 0 {
					write(a.Stdout, "No concerns waiting for verification.\n")
					return nil
				}
			} else {
				c, err := r.Concern(args[0])
				if err != nil {
					return err
				}
				targets = []review.Concern{c}
			}
			for _, target := range targets {
				if err := a.runVerifier(ctx, s, r, files, target, verifier); err != nil {
					return err
				}
			}
			a.sync(ctx, s)
			r, err = s.store.Load()
			if err != nil {
				return err
			}
			if wasVerifying && r.Phase == review.Drafting {
				return a.printPhase(ctx, s, r)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&runHarness, "run", false, "run the configured verifier harness in a temporary detached worktree")
	cmd.Flags().BoolVar(&runAll, "all", false, "run the configured verifier harness for every pending candidate concern")
	cmd.Flags().StringVar(&verifier, "verifier", "", "harness to run (default: roles.verifier from config)")
	return cmd
}

func (a *App) runVerifier(ctx context.Context, s *session, r *review.Review, files []diff.File, target review.Concern, verifier string) error {
	scratch, err := s.folder.CreateScratchWorktree(ctx, a.Run, target.ID, r.PR.HeadSHA)
	if err != nil {
		return err
	}
	defer func() {
		_ = s.folder.RemoveScratchWorktree(context.WithoutCancel(ctx), a.Run, scratch)
	}()
	promptText, err := s.renderVerify(r, target, files, scratch)
	if err != nil {
		return err
	}
	env := map[string]string{
		"PRGUIDE_REVIEW":   s.folder.Dir,
		"PRGUIDE_AGENT":    "1",
		"PRGUIDE_VERIFIER": verifier,
	}
	if a.Self != "" {
		env["PRGUIDE_BIN"] = a.Self
		env["PATH"] = filepath.Dir(a.Self) + string(os.PathListSeparator) + a.Getenv("PATH")
	}
	argv := s.cfg.VerifyCommand(verifier, promptText)
	if _, err := a.runWithEnv(ctx, scratch, env, argv); err != nil {
		return fmt.Errorf("verifying %s with %s: %w", target.ID, verifier, err)
	}
	updatedReview, err := s.store.Load()
	if err != nil {
		return err
	}
	updated, err := updatedReview.Concern(target.ID)
	if err != nil {
		return err
	}
	if !updated.Confirmed() && !updated.Refuted() {
		return fmt.Errorf("verifier %s finished without recording a verdict for %s", verifier, target.ID)
	}
	write(a.Stdout, "Verified %s (%s)\n", updated.ID, updated.Verification.Status)
	return nil
}

func (a *App) concernVerdictCommand() *cobra.Command {
	var confirmed, refuted bool
	var evidence, verifier string
	cmd := &cobra.Command{
		Use:   "verdict <id>",
		Short: "Record whether a candidate concern held up under verification",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			if confirmed == refuted {
				return errors.New("pass either --confirmed or --refuted")
			}
			verdict := review.VerdictConfirmed
			if refuted {
				verdict = review.VerdictRefuted
			}
			text, err := a.body(evidence, cmd.Flags().Changed("evidence"))
			if err != nil {
				return err
			}
			if verifier == "" {
				verifier = a.Getenv("PRGUIDE_VERIFIER")
			}
			var updated review.Concern
			var wasVerifying bool
			r, err := s.store.Update(func(r *review.Review) error {
				wasVerifying = r.Phase == review.Verifying
				updated, err = r.RecordVerdict(args[0], verdict, text, verifier)
				return err
			})
			if err != nil {
				return err
			}
			a.sync(ctx, s)
			settled, total := r.VerificationProgress()
			switch {
			case wasVerifying && r.Phase == review.Drafting:
				write(a.Stdout, "Recorded verdict for %s (%s). All %d candidate concerns verified; the review is now in drafting.\n",
					updated.ID, verdict, total)
			case r.Phase == review.Verifying:
				write(a.Stdout, "Recorded verdict for %s (%s). %d of %d verified.\n",
					updated.ID, verdict, settled, total)
			default:
				write(a.Stdout, "Recorded verdict for %s (%s).\n", updated.ID, verdict)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&confirmed, "confirmed", false, "the concern held up")
	cmd.Flags().BoolVar(&refuted, "refuted", false, "the concern did not hold up")
	cmd.Flags().StringVar(&evidence, "evidence", "", "what you checked and found (- or omitted reads standard input)")
	cmd.Flags().StringVar(&verifier, "verifier", "", "who verified the concern (default: PRGUIDE_VERIFIER)")
	return cmd
}

func (a *App) readCoverage(fileFlag string, args []string) (review.Coverage, error) {
	if fileFlag != "" && len(args) > 0 {
		return nil, errors.New("give the coverage manifest once: either --file or a file argument, not both")
	}
	path := fileFlag
	if path == "" && len(args) == 1 {
		path = args[0]
	}
	var raw []byte
	var err error
	if path == "" || path == "-" {
		if path == "" && a.IsTerminal != nil && a.IsTerminal() {
			return nil, errors.New("no coverage manifest given: pipe JSON on standard input or pass a file path")
		}
		if raw, err = io.ReadAll(a.Stdin); err != nil {
			return nil, fmt.Errorf("reading the coverage manifest: %w", err)
		}
	} else {
		if raw, err = os.ReadFile(path); err != nil {
			return nil, fmt.Errorf("reading %s: %w", path, err)
		}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, errors.New("no coverage manifest given: pipe JSON on standard input or pass a file path")
	}
	var coverage review.Coverage
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&coverage); err != nil {
		return nil, fmt.Errorf("the coverage manifest is not the JSON prguide expects: %w", err)
	}
	if coverage == nil {
		return nil, errors.New("the coverage manifest must be a JSON object mapping each changed file to concerns or a clean note")
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("the coverage manifest has trailing data after the JSON object")
	}
	return coverage, nil
}

func (a *App) commentCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "comment", Short: "Draft, edit and list the comments to post"}

	var file, side, body, author, from string
	var line, startLine int
	var edit bool
	add := &cobra.Command{
		Use:   "add",
		Short: "Draft a review comment on a line of the diff",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			files, err := s.files()
			if err != nil {
				return err
			}
			parsedSide, err := diff.ParseSide(side)
			if err != nil {
				return err
			}
			// What a person writes in their editor is theirs.
			if edit && !cmd.Flags().Changed("author") {
				author = "user"
			}
			draft := review.Comment{Path: file, Line: line, StartLine: startLine, Side: parsedSide, Author: author}
			switch {
			case from != "" && (file != "" || line != 0 || cmd.Flags().Changed("side")):
				return errors.New("--from takes the concern's file, line and side: leave --file, --line and --side out")
			case from != "":
				r, err := s.store.Load()
				if err != nil {
					return err
				}
				concern, err := r.Concern(from)
				if err != nil {
					return err
				}
				if concern.Refuted() {
					return fmt.Errorf("concern %s was refuted and cannot be drafted from", concern.ID)
				}
				draft.Path, draft.Line, draft.Side, draft.ConcernID = concern.Path, concern.Line, concern.Side, concern.ID
			case file == "" || line == 0:
				return errors.New("say where the comment goes: --file and --line, or --from with a concern's id")
			}
			offDiff, err := review.CheckRange(files, draft.Path, draft.Side, draft.StartLine, draft.Line)
			if err != nil {
				return err
			}
			draft.OffDiff = offDiff
			if edit {
				var saved bool
				if draft.Body, saved, err = a.editText(ctx, s, "new-comment", body, anchorHelp(files, draft)); err != nil {
					return err
				}
				if !saved {
					return nil
				}
				if draft.Body == "" {
					write(a.Stdout, "Nothing written, so no comment was added.\n")
					return nil
				}
			} else if draft.Body, err = a.body(body, cmd.Flags().Changed("body")); err != nil {
				return err
			}
			var added review.Comment
			if _, err := s.store.Update(func(r *review.Review) error {
				added, err = r.AddComment(draft, files)
				return err
			}); err != nil {
				return err
			}
			s.showComment(ctx, added.ID)
			write(a.Stdout, "Drafted %s\n", commentLine(added))
			return nil
		},
	}
	add.Flags().StringVar(&file, "file", "", "path of the changed file")
	add.Flags().IntVar(&line, "line", 0, "line the comment sits on")
	add.Flags().IntVar(&startLine, "start-line", 0, "first line, for a comment that spans several")
	add.Flags().StringVar(&side, "side", "new", "new for the changed file, old for a removed line")
	add.Flags().StringVar(&body, "body", "", "the comment (- or omitted reads standard input)")
	add.Flags().StringVar(&author, "author", "agent", "who wrote it: agent or user")
	add.Flags().BoolVar(&edit, "edit", false, "write the comment in your editor")
	add.Flags().StringVar(&from, "from", "", "put the comment on the line of this concern")

	var asJSON bool
	list := &cobra.Command{
		Use:   "list",
		Short: "List the comments, approved and pending",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			a.sync(cmd.Context(), s)
			r, err := s.store.Load()
			if err != nil {
				return err
			}
			if asJSON {
				return json.NewEncoder(a.Stdout).Encode(r.Comments)
			}
			if len(r.Comments) == 0 {
				write(a.Stdout, "No comments drafted.\n")
			}
			for _, c := range r.Comments {
				write(a.Stdout, "%s\n\n", commentLine(c))
			}
			return nil
		},
	}
	list.Flags().BoolVar(&asJSON, "json", false, "print JSON")

	var setBody string
	set := &cobra.Command{
		Use:   "set <id>",
		Short: "Replace a comment's text",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			text, err := a.body(setBody, cmd.Flags().Changed("body"))
			if err != nil {
				return err
			}
			return a.rewrite(cmd.Context(), s, args[0], text, false)
		},
	}
	set.Flags().StringVar(&setBody, "body", "", "the new text (- or omitted reads standard input)")

	var note string
	editCmd := &cobra.Command{
		Use:   "edit [id]",
		Short: "Open a comment in your editor, in a Rex pane beside the viewer",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			id := note
			if len(args) == 1 {
				id = args[0]
			}
			if id == "" {
				return fmt.Errorf("say which comment: an id, or --note with a viewer note id")
			}
			c, created, err := a.commentFor(ctx, s, id)
			if err != nil {
				return err
			}
			files, err := s.files()
			if err != nil {
				return err
			}
			text, saved, err := a.editText(ctx, s, c.ID, c.Body, anchorHelp(files, c))
			if err != nil || !saved {
				if created {
					_, _ = s.store.Update(func(r *review.Review) error {
						_, err := r.RemoveComment(c.ID)
						return err
					})
				}
				return err
			}
			return a.rewrite(ctx, s, c.ID, text, true)
		},
	}
	editCmd.Flags().StringVar(&note, "note", "", "the viewer's id for the note to edit")

	cmd.AddCommand(add, list, set, editCmd, a.approveCommand(), &cobra.Command{
		Use:   "rm <id>",
		Short: "Drop a comment",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			return a.rewrite(cmd.Context(), s, args[0], "", false)
		},
	}, &cobra.Command{
		Use:   "done",
		Short: "Finish drafting comments and start the walkthrough",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			r, err := s.store.Update(func(r *review.Review) error {
				return r.FinishDrafting()
			})
			if err != nil {
				return err
			}
			a.sync(ctx, s)
			write(a.Stdout, "Drafted %d comments across %d steps. The walkthrough is ready.\n", len(r.Comments), len(r.Steps))
			return a.printPhase(ctx, s, r)
		},
	})
	return cmd
}

func (a *App) approveCommand() *cobra.Command {
	var all, undo, toggle bool
	var step int
	cmd := &cobra.Command{
		Use:   "approve [id...]",
		Short: "Mark comments as ones to post, or with --undo as drafts to hold back",
		Long: `Mark comments as ones to post, or with --undo as drafts to hold back.

Only approved comments are posted when the review is submitted. Name the
comments, or take every one with --all or every one in a step with --step.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			if len(args) == 0 && !all && !cmd.Flags().Changed("step") {
				return errors.New("say which comments: their ids, --step N or --all")
			}
			// A note the person just wrote in the viewer counts too.
			a.sync(ctx, s)
			var changed []string
			r, err := s.store.Update(func(r *review.Review) error {
				if r.Phase == review.Submitted {
					return fmt.Errorf("this review was already submitted: %s", r.ReviewURL)
				}
				if cmd.Flags().Changed("step") && (step < 1 || step > len(r.Steps)) {
					return fmt.Errorf("there is no step %d: the review has %d", step, len(r.Steps))
				}
				changed = nil
				seen := map[string]bool{}
				mark := func(c *review.Comment) {
					if seen[c.ID] {
						return
					}
					seen[c.ID] = true
					want := !undo
					if toggle {
						want = !c.Approved
					}
					if c.Approved != want {
						c.Approved = want
						changed = append(changed, c.ID)
					}
				}
				for _, id := range args {
					c, err := r.Comment(id)
					if err != nil {
						return err
					}
					mark(c)
				}
				for i := range r.Comments {
					if all || r.Comments[i].Step == step && step != 0 {
						mark(&r.Comments[i])
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
			// The note's label says where the comment stands.
			for _, id := range changed {
				s.showComment(ctx, id)
			}
			approved := len(r.Approved())
			write(a.Stdout, "%d changed. %d approved to post, %d pending.\n", len(changed), approved, len(r.Comments)-approved)
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "every comment")
	cmd.Flags().IntVar(&step, "step", 0, "every comment in this step")
	cmd.Flags().BoolVar(&undo, "undo", false, "make them pending again")
	cmd.Flags().BoolVar(&toggle, "toggle", false, "flip each one")
	_ = cmd.Flags().MarkHidden("toggle")
	return cmd
}

// rewrite gives a comment new text; empty text drops the comment. Text the
// person wrote in their editor is approved; text an agent wrote is pending
// until they approve it, even when the comment was approved before.
func (a *App) rewrite(ctx context.Context, s *session, id, text string, byPerson bool) error {
	text = strings.TrimSpace(text)
	if text == "" {
		var removed review.Comment
		if _, err := s.store.Update(func(r *review.Review) (err error) {
			removed, err = r.RemoveComment(id)
			return err
		}); err != nil {
			return err
		}
		_ = s.viewer.RemoveNote(ctx, removed.NoteID)
		write(a.Stdout, "Dropped %s\n", removed.ID)
		return nil
	}
	changed, pending := false, false
	if _, err := s.store.Update(func(r *review.Review) error {
		c, err := r.Comment(id)
		if err != nil {
			return err
		}
		rewritten := c.Body != text
		was := c.Approved
		// Text the person kept in their editor is text they have read.
		if rewritten || byPerson {
			c.Approved = byPerson
		}
		pending = !c.Approved
		changed = rewritten || was != c.Approved || c.NoteID == ""
		c.Body = text
		return nil
	}); err != nil {
		return err
	}
	if changed {
		s.showComment(ctx, id)
	}
	write(a.Stdout, "Saved %s\n", id)
	if pending {
		write(a.Stdout, "It is pending until the person approves it.\n")
	}
	return nil
}

// commentFor finds the comment a person pointed at in the viewer. A note
// they wrote there is adopted first; a concern becomes a draft that starts
// from the concern's text, for them to put in their own words; created says
// the comment is that new draft.
func (a *App) commentFor(ctx context.Context, s *session, id string) (c review.Comment, created bool, err error) {
	adopted := a.sync(ctx, s)
	if commentID, ok := adopted[id]; ok {
		id = commentID
	}
	r, err := s.store.Load()
	if err != nil {
		return review.Comment{}, false, err
	}
	if c, err := r.Comment(id); err == nil {
		return *c, false, nil
	}
	for _, concern := range r.Concerns {
		if concern.Refuted() || (concern.NoteID != id && concern.ID != id) {
			continue
		}
		files, err := s.files()
		if err != nil {
			return review.Comment{}, false, err
		}
		var added review.Comment
		_, err = s.store.Update(func(r *review.Review) (err error) {
			added, err = r.AddComment(review.Comment{
				Path: concern.Path, Line: concern.Line, Side: concern.Side, Body: concern.Note, Author: "user", ConcernID: concern.ID,
			}, files)
			return err
		})
		return added, err == nil, err
	}
	return review.Comment{}, false, fmt.Errorf("no comment or concern matches %s", id)
}

func anchorHelp(files []diff.File, c review.Comment) string {
	file, _ := diff.Find(files, c.Path)
	head := commentWhere(c)
	if c.OffDiff {
		head += " (off-diff: will be included in the review summary)"
	}
	if excerpt := strings.TrimSpace(file.Excerpt(c.Side, c.Line)); excerpt != "" {
		return fmt.Sprintf("%s\n> %s", head, excerpt)
	}
	return head
}

const draftMarker = "<!-- prguide: everything from this line down is ignored."

// editText opens text in the person's editor in a Rex pane beside the viewer
// and returns what they saved, once they close it. A non-zero exit from the
// editor abandons the edit: saved is false and err is nil.
func (a *App) editText(ctx context.Context, s *session, name, text, help string) (string, bool, error) {
	if err := os.MkdirAll(s.folder.Drafts(), 0o755); err != nil {
		return "", false, fmt.Errorf("creating %s: %w", s.folder.Drafts(), err)
	}
	path := filepath.Join(s.folder.Drafts(), name+".md")
	content := fmt.Sprintf("%s\n\n%s\n%s\nSave and close to update the review. Leave the text empty to drop it.\n-->\n",
		text, draftMarker, help)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", false, fmt.Errorf("writing the draft: %w", err)
	}
	// A floating guide may be out of sight, so the editor never splits it.
	anchor := a.Getenv("REX_BLOCK")
	if opened := loadPanes(s.folder); opened.Viewer != "" && s.viewer.Running(ctx) {
		anchor = opened.Viewer
		if opened.Guide != "" && opened.GuideLayer == "" && s.cfg.Layout.EditorBeside == "guide" {
			anchor = opened.Guide
		}
	}
	editor := s.cfg.EditorCommand(a.Getenv)
	// The editor leaves a file behind when it exits cleanly. Rex's own report
	// of the exit cannot be told from a pane that closed before the wait began.
	done := path + ".done"
	_ = os.Remove(done)
	pane := rex.Pane{
		Label: "Edit " + name, Dir: s.folder.Worktree(),
		Command: []string{"sh", "-c", editor + ` "$1" && : > "$2"`, "sh", path, done},
	}
	split := rex.Split{Anchor: anchor, Direction: s.cfg.Layout.Editor, Ratio: s.cfg.Layout.EditorRatio, Focus: true}
	var block string
	var err error
	if split.Direction == "float" {
		block, err = a.runFloating(ctx, pane, split, s.cfg.Layout.FloatBounds())
	} else {
		block, err = rex.OpenSplit(ctx, a.Run, pane, split)
		if err == nil {
			rex.Wait(ctx, a.Run, block)
		}
	}
	if err != nil {
		return "", false, err
	}
	if _, err := os.Stat(done); err != nil {
		// Rex keeps a pane whose program failed, and nobody wants it.
		_ = rex.Close(ctx, a.Run, block)
		return "", false, nil
	}
	_ = os.Remove(done)
	saved, err := os.ReadFile(path)
	if err != nil {
		return "", false, fmt.Errorf("reading the draft: %w", err)
	}
	edited, _, _ := strings.Cut(string(saved), draftMarker)
	return strings.TrimSpace(edited), true, nil
}

// runFloating runs a pane in a layer over the viewer and returns once its
// program has exited, with the pane it ran in. Rex can only float a pane that
// exists, so it opens as a split first.
func (a *App) runFloating(ctx context.Context, pane rex.Pane, split rex.Split, bounds [4]float64) (block string, err error) {
	split.Direction = "below"
	if block, err = rex.OpenSplit(ctx, a.Run, pane, split); err != nil {
		return "", err
	}
	// A pane that could not float still works as the split it opened in.
	if layer, err := rex.Float(ctx, a.Run, block, bounds); err == nil {
		_ = rex.ShowLayer(ctx, a.Run, block, layer, true)
	}
	rex.Wait(ctx, a.Run, block)
	return block, nil
}

func (a *App) noteCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "note", Short: "Calls the viewer makes", Hidden: true}
	cmd.AddCommand(&cobra.Command{
		Use:   "forget <viewer-note-id>",
		Short: "Drop the comment or concern whose note the person deleted in the viewer",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			// A viewer that is closing reports every note as removed. Only a
			// note missing from a viewer that is still up was deleted.
			if !s.viewer.Running(ctx) {
				return nil
			}
			live, err := s.viewer.Notes(ctx, "agent")
			if err != nil {
				return nil
			}
			for _, n := range live {
				if n.ID == args[0] {
					return nil
				}
			}
			_, err = s.store.Update(func(r *review.Review) error {
				if c, err := r.Comment(args[0]); err == nil && c.NoteID == args[0] {
					_, _ = r.RemoveComment(c.ID)
				}
				for _, c := range r.Concerns {
					if c.NoteID == args[0] {
						_, _ = r.RemoveConcern(c.ID)
					}
				}
				return nil
			})
			return err
		},
	})
	return cmd
}

func (a *App) syncCommand() *cobra.Command {
	var quiet bool
	var wait time.Duration
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Bring the review and the viewer back in step",
		Long: `Bring the review and the viewer back in step.

Notes you wrote in the viewer become comments to post, and comments and
concerns the viewer has lost, as after reopening it, are shown again.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			for deadline := time.Now().Add(wait); !s.viewer.Running(cmd.Context()) && time.Now().Before(deadline); {
				time.Sleep(500 * time.Millisecond)
			}
			if !s.viewer.Running(cmd.Context()) {
				if !quiet {
					write(a.Stdout, "The viewer is not open.\n")
				}
				return nil
			}
			adopted := a.sync(cmd.Context(), s)
			if !quiet {
				write(a.Stdout, "In step. Adopted %d of your notes.\n", len(adopted))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&quiet, "quiet", false, "print nothing")
	cmd.Flags().DurationVar(&wait, "wait", 0, "how long to wait for a viewer that is still starting")
	return cmd
}

// sync adopts the notes the person wrote in the viewer as comments, shows
// again whatever the viewer no longer has, and returns the comment each
// adopted note became.
func (a *App) sync(ctx context.Context, s *session) map[string]string {
	adopted := map[string]string{}
	defer s.lockNotes()()
	if !s.viewer.Running(ctx) {
		return adopted
	}
	files, err := s.files()
	if err != nil {
		return adopted
	}
	written, _ := s.viewer.Notes(ctx, "user")
	for _, n := range written {
		var added review.Comment
		_, err := s.store.Update(func(r *review.Review) (err error) {
			for _, c := range r.Comments {
				if c.Origin == n.ID {
					added = c
					return nil
				}
			}
			added, err = r.AddComment(review.Comment{
				Path: n.Path, Line: n.Line, StartLine: n.StartLine, Side: n.Side, Body: n.Body, Author: "user", Origin: n.ID,
			}, files)
			return err
		})
		if err != nil {
			write(a.Stderr, "could not adopt your note on %s: %v\n", where(n.Path, n.Side, n.Line), err)
			continue
		}
		adopted[n.ID] = added.ID
		if added.NoteID == "" {
			s.showComment(ctx, added.ID)
		}
		_ = s.viewer.RemoveNote(ctx, n.ID)
	}

	live, err := s.viewer.Notes(ctx, "agent")
	if err != nil {
		return adopted
	}
	shown := map[string]bool{}
	for _, n := range live {
		shown[n.ID] = true
	}
	r, err := s.store.Load()
	if err != nil {
		return adopted
	}
	saved := map[string]bool{}
	var hidden []string
	for _, c := range r.Concerns {
		switch {
		case !r.ShowsConcern(c):
			hidden = append(hidden, c.NoteID)
		case shown[c.NoteID]:
			saved[c.NoteID] = true
		default:
			s.showConcern(ctx, c)
		}
	}
	for _, c := range r.Comments {
		switch {
		case !r.ShowsComment(c):
			hidden = append(hidden, c.NoteID)
		case shown[c.NoteID]:
			saved[c.NoteID] = true
		default:
			s.showComment(ctx, c.ID)
		}
	}
	s.hide(ctx, hidden)
	for _, n := range live {
		if !saved[n.ID] && (strings.Contains(n.Label, concernMark) || strings.Contains(n.Label, commentMark)) {
			_ = s.viewer.RemoveNote(ctx, n.ID)
		}
	}
	return adopted
}
