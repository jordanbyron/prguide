// Package hunk shows a review in Hunk, the terminal diff viewer: it starts
// Hunk with prguide's extension and mirrors comments into the live session
// as notes.
package hunk

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jordanbyron/prguide/internal/diff"
)

//go:embed extension
var extension embed.FS

// The extension's folder name is its Hunk id, which prefixes its commands
// (prguide.next) and names its config table.
const extensionID = "prguide"

// Runner runs the hunk command.
type Runner interface {
	Run(ctx context.Context, dir, name string, args ...string) ([]byte, error)
}

// Session is the live Hunk window showing one worktree.
type Session struct {
	Run      Runner
	Worktree string
}

// Note is a comment as Hunk shows it, anchored to one line.
type Note struct {
	ID   string
	Path string
	Side diff.Side
	Line int
	// StartLine is the first line of a note on a range, or 0.
	StartLine int
	Label     string
	Body      string
}

// WriteExtension writes prguide's Hunk extension under dir and returns the
// path to hand to hunk --extension.
func WriteExtension(dir string) (string, error) {
	target := filepath.Join(dir, extensionID)
	err := fs.WalkDir(extension, "extension", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("extension", path)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(target, rel), 0o755)
		}
		data, err := extension.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(target, rel), data, 0o644)
	})
	if err != nil {
		return "", fmt.Errorf("writing the Hunk extension: %w", err)
	}
	return target, nil
}

// Command is the argv that opens Hunk on the diff from base to head.
func Command(base, head, extensionPath string, extra []string) []string {
	argv := []string{"hunk", "diff", base, head, "--extension", extensionPath, "--agent-notes"}
	return append(argv, extra...)
}

func (s Session) session(ctx context.Context, args ...string) ([]byte, error) {
	return s.Run.Run(ctx, s.Worktree, "hunk", append([]string{"session"}, args...)...)
}

// current returns the ID of the Hunk session showing the worktree, or "" when
// none is. A closed Rex tab can leave its Hunk running, and Hunk refuses
// --repo when two sessions match, so the newest one is named outright.
func (s Session) current(ctx context.Context) string {
	out, err := s.session(ctx, "list", "--json")
	if err != nil {
		return ""
	}
	var listed struct {
		Sessions []struct {
			SessionID  string `json:"sessionId"`
			RepoRoot   string `json:"repoRoot"`
			LaunchedAt string `json:"launchedAt"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(out, &listed); err != nil {
		return ""
	}
	// Hunk reports its root with symlinks resolved, and /tmp is one on macOS.
	id, launched, worktree := "", "", resolved(s.Worktree)
	for _, session := range listed.Sessions {
		if resolved(session.RepoRoot) == worktree && session.LaunchedAt >= launched {
			id, launched = session.SessionID, session.LaunchedAt
		}
	}
	return id
}

func resolved(path string) string {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		return target
	}
	return filepath.Clean(path)
}

var errNoSession = errors.New("no Hunk window is showing this review")

// Running reports whether a Hunk window is showing the worktree.
func (s Session) Running(ctx context.Context) bool {
	return s.current(ctx) != ""
}

// Selection is the hunk the person's cursor is in.
type Selection struct {
	Path string
	// Old and New are the hunk's line ranges; a side with no lines is 0, 0.
	Old [2]int
	New [2]int
}

// String names the file and the lines, for a file that has any.
func (s Selection) String() string {
	switch {
	case s.New[1] != 0:
		return fmt.Sprintf("%s, new lines %d-%d", s.Path, s.New[0], s.New[1])
	case s.Old[1] != 0:
		return fmt.Sprintf("%s, old lines %d-%d", s.Path, s.Old[0], s.Old[1])
	}
	return s.Path
}

// Selection reports where the person's cursor is, when Hunk can say.
func (s Session) Selection(ctx context.Context) (Selection, bool) {
	id := s.current(ctx)
	if id == "" {
		return Selection{}, false
	}
	out, err := s.session(ctx, "context", id, "--json")
	if err != nil {
		return Selection{}, false
	}
	var got struct {
		Context struct {
			SelectedFile struct {
				Path string `json:"path"`
			} `json:"selectedFile"`
			SelectedHunk struct {
				OldRange [2]int `json:"oldRange"`
				NewRange [2]int `json:"newRange"`
			} `json:"selectedHunk"`
		} `json:"context"`
	}
	if err := json.Unmarshal(out, &got); err != nil || got.Context.SelectedFile.Path == "" {
		return Selection{}, false
	}
	at := got.Context
	return Selection{Path: at.SelectedFile.Path, Old: at.SelectedHunk.OldRange, New: at.SelectedHunk.NewRange}, true
}

// Navigate moves the Hunk window to line on side of path.
func (s Session) Navigate(ctx context.Context, path string, side diff.Side, line int) error {
	lineFlag := "--new-line"
	if side == diff.Old {
		lineFlag = "--old-line"
	}
	id := s.current(ctx)
	if id == "" {
		return errNoSession
	}
	if _, err := s.session(ctx, "navigate", id, "--file", path, lineFlag, strconv.Itoa(line), "--json"); err != nil {
		return fmt.Errorf("moving Hunk to %s:%d: %w", path, line, err)
	}
	return nil
}

// PutNote adds a note and returns the ID Hunk gave it.
func (s Session) PutNote(ctx context.Context, n Note) (string, error) {
	lineFlag := "--new-line"
	if n.Side == diff.Old {
		lineFlag = "--old-line"
	}
	id := s.current(ctx)
	if id == "" {
		return "", errNoSession
	}
	out, err := s.session(ctx, "comment", "add", id, "--file", n.Path,
		lineFlag, strconv.Itoa(n.Line), "--summary", n.Body, "--author", n.Label, "--json")
	if err != nil {
		return "", fmt.Errorf("adding a note in Hunk: %w", err)
	}
	var added struct {
		Result struct {
			CommentID string `json:"commentId"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &added); err != nil || added.Result.CommentID == "" {
		return "", fmt.Errorf("hunk did not say which note it added: %s", out)
	}
	return added.Result.CommentID, nil
}

// RemoveNote removes a note; one already gone is not an error.
func (s Session) RemoveNote(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	session := s.current(ctx)
	if session == "" {
		return nil
	}
	if _, err := s.session(ctx, "comment", "rm", session, id, "--json"); err != nil {
		if strings.Contains(err.Error(), "No live comment") {
			return nil
		}
		return fmt.Errorf("removing a note in Hunk: %w", err)
	}
	return nil
}

// Notes lists the notes in the session whose source is kind: "user" for the
// ones the person wrote in Hunk, "agent" for the ones prguide put there.
func (s Session) Notes(ctx context.Context, kind string) ([]Note, error) {
	id := s.current(ctx)
	if id == "" {
		return nil, errNoSession
	}
	out, err := s.session(ctx, "comment", "list", id, "--type", kind, "--json")
	if err != nil {
		return nil, fmt.Errorf("listing notes in Hunk: %w", err)
	}
	var listed struct {
		Comments []struct {
			NoteID   string `json:"noteId"`
			FilePath string `json:"filePath"`
			OldRange []int  `json:"oldRange"`
			NewRange []int  `json:"newRange"`
			Body     string `json:"body"`
			Author   string `json:"author"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(out, &listed); err != nil {
		return nil, fmt.Errorf("reading Hunk's notes: %w", err)
	}
	notes := make([]Note, 0, len(listed.Comments))
	for _, c := range listed.Comments {
		n := Note{ID: c.NoteID, Path: c.FilePath, Body: c.Body, Label: c.Author, Side: diff.New}
		lines := c.NewRange
		if len(lines) != 2 {
			lines, n.Side = c.OldRange, diff.Old
		}
		if len(lines) != 2 {
			continue
		}
		n.Line = lines[1]
		if lines[0] < lines[1] {
			n.StartLine = lines[0]
		}
		notes = append(notes, n)
	}
	return notes, nil
}
