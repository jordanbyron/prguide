// Package config reads how a person wants their reviews run: which agent
// plays each role, how the panes are laid out and which editor opens.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Config is the user's config with the repository's laid over it.
type Config struct {
	Remote    string             `toml:"remote"`
	Editor    string             `toml:"editor"`
	Roles     Roles              `toml:"roles"`
	Harnesses map[string]Harness `toml:"harnesses"`
	Review    Review             `toml:"review"`
	Layout    Layout             `toml:"layout"`
	Viewer    Viewer             `toml:"viewer"`
	Submit    Submit             `toml:"submit"`
}

// Roles names the harness that plays each part. The guide plans the steps,
// narrates them, drafts comments and writes the summary. The reviewer reads
// the code for concerns; left empty, the guide does that too.
type Roles struct {
	Guide    string `toml:"guide"`
	Reviewer string `toml:"reviewer"`
}

// Review is what a review looks for unless the person says otherwise when
// they start one. Ask has prguide start put the question each time.
type Review struct {
	Lenses []string `toml:"lenses"`
	Depth  string   `toml:"depth"`
	Ask    bool     `toml:"ask"`
}

// Harness is how to start one agent program. The argument "{prompt}" is
// replaced by the role's brief.
type Harness struct {
	Command []string `toml:"command"`
}

// Layout places the panes beside the viewer; ratios are percentages. A guide
// set to "float" sits in a layer over the viewer that the person summons and
// dismisses, so the viewer keeps the whole tab. An editor set to "float"
// opens over the viewer too and goes away when it closes.
type Layout struct {
	Guide      string `toml:"guide"`
	GuideRatio int    `toml:"guide_ratio"`
	// Float is the edge of the tab a floating pane sits against: right,
	// left, bottom or top, or center for the middle. FloatRatio is the
	// percentage of the tab it covers from that edge.
	Float         string `toml:"float"`
	FloatRatio    int    `toml:"float_ratio"`
	Reviewer      string `toml:"reviewer"`
	ReviewerRatio int    `toml:"reviewer_ratio"`
	// EditorBeside is the pane the editor splits: "guide" or "viewer".
	EditorBeside string `toml:"editor_beside"`
	// KeepReviewer leaves the reviewer's pane open once it has finished.
	KeepReviewer bool   `toml:"keep_reviewer"`
	Editor       string `toml:"editor"`
	EditorRatio  int    `toml:"editor_ratio"`
}

// FloatBounds is where a floating pane goes, as x, y, width and height in
// fractions of the tab. Against an edge it runs that edge's whole length, so
// the diff stays readable beside it.
func (l Layout) FloatBounds() [4]float64 {
	size := float64(min(max(l.FloatRatio, 10), 100)) / 100
	switch l.Float {
	case "left":
		return [4]float64{0, 0, size, 1}
	case "bottom":
		return [4]float64{0, 1 - size, 1, size}
	case "top":
		return [4]float64{0, 0, 1, size}
	case "center":
		return [4]float64{(1 - size) / 2, 0.1, size, 0.8}
	default:
		return [4]float64{1 - size, 0, size, 1}
	}
}

// Viewer holds extra arguments for the diff viewer.
type Viewer struct {
	Args []string `toml:"args"`
}

// Submit shapes the posted review.
type Submit struct {
	Footer string `toml:"footer"`
}

// Default is the config a person gets before writing any.
func Default() Config {
	return Config{
		Remote: "origin",
		Roles:  Roles{Guide: "claude"},
		Review: Review{Lenses: []string{"bugs", "design", "questions"}, Depth: "standard", Ask: true},
		Harnesses: map[string]Harness{
			"claude": {Command: []string{"claude", "--allowedTools", "Bash(prguide:*)", "--", "{prompt}"}},
			"codex":  {Command: []string{"codex", "{prompt}"}},
		},
		Layout: Layout{
			Guide: "float", GuideRatio: 30, Float: "right", FloatRatio: 45,
			Reviewer: "below", ReviewerRatio: 25,
			Editor: "float", EditorRatio: 45, EditorBeside: "viewer",
		},
	}
}

// Load reads each path that exists, in order, over the defaults. A harness
// defined in a later file replaces the earlier one of that name and leaves
// the others in place.
func Load(paths ...string) (Config, error) {
	cfg := Default()
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return Config{}, fmt.Errorf("reading %s: %w", path, err)
		}
		meta, err := toml.Decode(string(data), &cfg)
		if err != nil {
			return Config{}, fmt.Errorf("reading %s: %w", path, err)
		}
		if unknown := meta.Undecoded(); len(unknown) > 0 {
			return Config{}, fmt.Errorf("%s: unknown setting %s", path, unknown[0])
		}
	}
	return cfg, cfg.check()
}

func (c Config) check() error {
	if !slices.Contains([]string{"right", "left", "bottom", "top", "center"}, c.Layout.Float) {
		return fmt.Errorf("layout.float is %q: use right, left, bottom, top or center", c.Layout.Float)
	}
	for role, name := range map[string]string{"guide": c.Roles.Guide, "reviewer": c.Roles.Reviewer} {
		if name == "" || name == "none" {
			continue
		}
		if len(c.Harnesses[name].Command) == 0 {
			return fmt.Errorf("the %s role names harness %q, which has no [harnesses.%s] command", role, name, name)
		}
	}
	return nil
}

// Command returns the argv that starts the harness with prompt as its brief.
func (c Config) Command(harness, prompt string) []string {
	argv := make([]string, 0, len(c.Harnesses[harness].Command))
	for _, arg := range c.Harnesses[harness].Command {
		argv = append(argv, strings.ReplaceAll(arg, "{prompt}", prompt))
	}
	return argv
}

// EditorCommand is the editor to open a draft in: the configured one, then
// $VISUAL, then $EDITOR, then vi.
func (c Config) EditorCommand(getenv func(string) string) string {
	for _, candidate := range []string{c.Editor, getenv("VISUAL"), getenv("EDITOR")} {
		if candidate != "" {
			return candidate
		}
	}
	return "vi"
}
