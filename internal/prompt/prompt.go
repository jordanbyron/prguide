// Package prompt holds everything prguide says to an agent. Each prompt is a
// Markdown template with a built-in default that a file of the same name in
// the repository's or the user's prompts folder replaces, which is how a
// person changes the way their reviews are run.
package prompt

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"text/template"
)

//go:embed prompts/*.md
var defaults embed.FS

// Library finds prompts, looking in Dirs in order before the defaults.
type Library struct {
	Dirs []string
}

// Names lists the prompts that exist.
func Names() []string {
	entries, _ := fs.ReadDir(defaults, "prompts")
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, strings.TrimSuffix(e.Name(), ".md"))
	}
	sort.Strings(names)
	return names
}

// Default returns the built-in text of a prompt.
func Default(name string) (string, error) {
	data, err := defaults.ReadFile("prompts/" + name + ".md")
	if err != nil {
		return "", fmt.Errorf("no prompt named %q (there are: %s)", name, strings.Join(Names(), ", "))
	}
	return string(data), nil
}

// Source returns the text of a prompt and the file it came from, which is
// empty for a built-in default.
func (l Library) Source(name string) (text, path string, err error) {
	for _, dir := range l.Dirs {
		path := filepath.Join(dir, name+".md")
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", "", fmt.Errorf("reading %s: %w", path, err)
		}
		return string(data), path, nil
	}
	builtin, err := Default(name)
	return builtin, "", err
}

// lensPrefix starts the name of every prompt that is a lens.
const lensPrefix = "lens-"

// Lens returns the name of the prompt that says what a lens looks for.
func Lens(name string) string { return lensPrefix + name }

// Lenses lists what a review can be asked to look for: the built-in lenses
// and any lens-NAME.md a person has put in Dirs.
func (l Library) Lenses() []string {
	var lenses []string
	add := func(file string) {
		name, isLens := strings.CutPrefix(strings.TrimSuffix(file, ".md"), lensPrefix)
		if isLens && strings.HasSuffix(file, ".md") && !slices.Contains(lenses, name) {
			lenses = append(lenses, name)
		}
	}
	for _, name := range Names() {
		add(name + ".md")
	}
	for _, dir := range l.Dirs {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			add(e.Name())
		}
	}
	sort.Strings(lenses)
	return lenses
}

// Render fills a prompt's template with data.
func (l Library) Render(name string, data any) (string, error) {
	text, path, err := l.Source(name)
	if err != nil {
		return "", err
	}
	if path == "" {
		path = name + ".md"
	}
	tmpl, err := template.New(name).Option("missingkey=error").Parse(text)
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	var out strings.Builder
	if err := tmpl.Execute(&out, data); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	return strings.TrimSpace(out.String()), nil
}
