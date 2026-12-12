// Package diff reads a unified git diff into files, hunks and numbered lines,
// so a review can say which lines a comment may sit on and which hunks a step
// covers.
package diff

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Side is the side of a diff a line number counts on.
type Side string

// The two sides, named as GitHub's review API names them.
const (
	Old Side = "LEFT"
	New Side = "RIGHT"
)

// ParseSide reads a side as people type it: old/left or new/right.
func ParseSide(s string) (Side, error) {
	switch strings.ToLower(s) {
	case "", "new", "right":
		return New, nil
	case "old", "left":
		return Old, nil
	}
	return "", fmt.Errorf("side %q is not old or new", s)
}

// File is one changed file.
type File struct {
	Path      string
	OldPath   string
	Binary    bool
	Additions int
	Deletions int
	Hunks     []Hunk
}

// Hunk is one @@ block. The ranges are inclusive and include context lines; a
// side with no lines has a zero range.
type Hunk struct {
	Header string
	Old    [2]int
	New    [2]int
	Lines  []Line
}

// Line is one line of a hunk. Kind is ' ', '+' or '-'; Old and New are its
// numbers on each side, zero on the side it is absent from.
type Line struct {
	Kind byte
	Old  int
	New  int
	Text string
}

// Parse reads the output of `git diff`.
func Parse(patch string) ([]File, error) {
	var files []File
	var file *File
	var hunk *Hunk
	oldLine, newLine := 0, 0

	for raw := range strings.SplitSeq(patch, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if rest, ok := strings.CutPrefix(line, "diff --git "); ok {
			files = append(files, File{})
			file = &files[len(files)-1]
			file.OldPath, file.Path = headerPaths(rest)
			hunk = nil
			continue
		}
		if file == nil {
			continue
		}
		if hunk == nil || !inHunk(line) {
			if strings.HasPrefix(line, "@@ ") {
				h, err := parseHunkHeader(line)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", file.Path, err)
				}
				file.Hunks = append(file.Hunks, h)
				hunk = &file.Hunks[len(file.Hunks)-1]
				oldLine, newLine = hunk.Old[0], hunk.New[0]
				continue
			}
			hunk = nil
			readFileHeader(file, line)
			continue
		}
		switch line[0] {
		case '+':
			hunk.Lines = append(hunk.Lines, Line{Kind: '+', New: newLine, Text: line[1:]})
			newLine++
			file.Additions++
		case '-':
			hunk.Lines = append(hunk.Lines, Line{Kind: '-', Old: oldLine, Text: line[1:]})
			oldLine++
			file.Deletions++
		case ' ':
			hunk.Lines = append(hunk.Lines, Line{Kind: ' ', Old: oldLine, New: newLine, Text: line[1:]})
			oldLine++
			newLine++
		}
	}
	return files, nil
}

func inHunk(line string) bool {
	if line == "" {
		return false
	}
	switch line[0] {
	case '+', '-', ' ', '\\':
		return true
	}
	return false
}

func readFileHeader(file *File, line string) {
	switch {
	case strings.HasPrefix(line, "--- a/"):
		file.OldPath = headerPath(line[len("--- a/"):])
	case strings.HasPrefix(line, "+++ b/"):
		file.Path = headerPath(line[len("+++ b/"):])
	case strings.HasPrefix(line, "rename from "):
		file.OldPath = line[len("rename from "):]
	case strings.HasPrefix(line, "rename to "):
		file.Path = line[len("rename to "):]
	case strings.HasPrefix(line, "Binary files "), line == "GIT binary patch":
		file.Binary = true
	}
}

// headerPath drops the tab git puts after a ---/+++ path that holds a space.
func headerPath(rest string) string {
	path, _, _ := strings.Cut(rest, "\t")
	return path
}

// headerPaths reads "a/x b/y". The line is ambiguous when a path contains
// " b/", so the ---/+++ and rename lines that follow overwrite this guess; it
// stands only for files that have neither, such as a mode change.
func headerPaths(rest string) (oldPath, newPath string) {
	if half := len(rest) / 2; len(rest)%2 == 1 && rest[half] == ' ' {
		a, b := rest[:half], rest[half+1:]
		if strings.TrimPrefix(a, "a/") == strings.TrimPrefix(b, "b/") {
			return strings.TrimPrefix(a, "a/"), strings.TrimPrefix(b, "b/")
		}
	}
	a, b, _ := strings.Cut(rest, " b/")
	return strings.TrimPrefix(a, "a/"), b
}

func parseHunkHeader(line string) (Hunk, error) {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return Hunk{}, fmt.Errorf("malformed hunk header %q", line)
	}
	oldStart, oldCount, err := parseRange(fields[1], "-")
	if err != nil {
		return Hunk{}, err
	}
	newStart, newCount, err := parseRange(fields[2], "+")
	if err != nil {
		return Hunk{}, err
	}
	return Hunk{Header: line, Old: span(oldStart, oldCount), New: span(newStart, newCount)}, nil
}

func span(start, count int) [2]int {
	if count == 0 {
		return [2]int{}
	}
	return [2]int{start, start + count - 1}
}

func parseRange(field, sign string) (start, count int, err error) {
	body, ok := strings.CutPrefix(field, sign)
	if !ok {
		return 0, 0, fmt.Errorf("malformed hunk range %q", field)
	}
	startText, countText, hasCount := strings.Cut(body, ",")
	if start, err = strconv.Atoi(startText); err != nil {
		return 0, 0, fmt.Errorf("malformed hunk range %q", field)
	}
	count = 1
	if hasCount {
		if count, err = strconv.Atoi(countText); err != nil {
			return 0, 0, fmt.Errorf("malformed hunk range %q", field)
		}
	}
	return start, count, nil
}

// Find returns the file at path, by its new or its old name.
func Find(files []File, path string) (File, bool) {
	for _, f := range files {
		if f.Path == path || (f.OldPath == path && f.Path == "") {
			return f, true
		}
	}
	return File{}, false
}

// HunkAt returns the 1-based number of the hunk that shows line on side, or 0
// when the diff does not show that line.
func (f File) HunkAt(side Side, line int) int {
	for i, h := range f.Hunks {
		for _, l := range h.Lines {
			if (side == New && l.New == line && l.Kind != '-') || (side == Old && l.Old == line && l.Kind != '+') {
				return i + 1
			}
		}
	}
	return 0
}

// Excerpt returns the text of line on side, for showing beside a comment.
func (f File) Excerpt(side Side, line int) string {
	for _, h := range f.Hunks {
		for _, l := range h.Lines {
			if (side == New && l.New == line) || (side == Old && l.Old == line) {
				return l.Text
			}
		}
	}
	return ""
}

// Stats returns the number of added and deleted lines in the hunk.
func (h Hunk) Stats() (additions, deletions int) {
	for _, l := range h.Lines {
		switch l.Kind {
		case '+':
			additions++
		case '-':
			deletions++
		}
	}
	return additions, deletions
}

// testDirs are path segments that identify test directories across common
// project layouts.
var testDirs = []string{"test", "tests", "spec", "specs", "__tests__"}

// camelTestExts are file extensions where a CamelCase *Test, *Tests or *Spec
// stem names a test file rather than a specification document.
var camelTestExts = []string{".cs", ".dart", ".groovy", ".java", ".js", ".jsx", ".kt", ".php", ".rb", ".scala", ".swift", ".ts", ".tsx"}

// IsTestFile reports whether p looks like a test file by its directory or
// filename convention.
func IsTestFile(p string) bool {
	parts := strings.Split(p, "/")
	for _, dir := range parts[:len(parts)-1] {
		if slices.Contains(testDirs, strings.ToLower(dir)) {
			return true
		}
	}
	base := path.Base(p)
	ext := path.Ext(base)
	if ext == "" {
		return false
	}
	stem := strings.TrimSuffix(base, ext)
	lower := strings.ToLower(stem)
	if strings.HasPrefix(lower, "test_") ||
		strings.HasSuffix(lower, "_test") ||
		strings.HasSuffix(lower, "_spec") ||
		strings.HasSuffix(lower, ".test") ||
		strings.HasSuffix(lower, ".spec") {
		return true
	}
	if !slices.Contains(camelTestExts, strings.ToLower(ext)) {
		return false
	}
	for _, suffix := range []string{"Test", "Tests", "Spec"} {
		if len(stem) > len(suffix) && strings.HasSuffix(stem, suffix) {
			return true
		}
	}
	return false
}

// HunkContext returns the formatted diff hunk containing line on side, with
// line numbers for that side, or "" when the diff does not show that line.
func (f File) HunkContext(side Side, line int) string {
	n := f.HunkAt(side, line)
	if n == 0 {
		return ""
	}
	h := f.Hunks[n-1]
	lines := make([]string, 0, len(h.Lines)+1)
	lines = append(lines, h.Header)
	for _, l := range h.Lines {
		num := l.New
		if side == Old {
			num = l.Old
		}
		if num > 0 {
			lines = append(lines, fmt.Sprintf("%4d %c%s", num, l.Kind, l.Text))
		} else {
			lines = append(lines, fmt.Sprintf("     %c%s", l.Kind, l.Text))
		}
	}
	return strings.Join(lines, "\n")
}
