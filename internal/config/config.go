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
	// Verifier names an optional non-interactive harness that checks
	// candidate concerns in an isolated worktree. Left empty, prguide
	// prints fixed subagent prompts for the guide to run.
	Verifier string `toml:"verifier"`
}

// Review is what a review looks for unless the person says otherwise when
// they start one. Ask has prguide start put the question each time.
type Review struct {
	Lenses []string `toml:"lenses"`
	Depth  string   `toml:"depth"`
	Ask    bool     `toml:"ask"`
	// Verify controls the independent verification phase: "auto" (enabled
	// at deep depth), "always", or "never".
	Verify string `toml:"verify"`
	// VerifyKinds and VerifySeverity select which concerns must be
	// verified before drafting.
	VerifyKinds    []string `toml:"verify_kinds"`
	VerifySeverity []string `toml:"verify_severity"`
}

// VerifyEnabled reports whether independent verification should run for depth.
func (r Review) VerifyEnabled(depth string) bool {
	switch r.Verify {
	case "always":
		return true
	case "never":
		return false
	default:
		return depth == "deep"
	}
}

// Harness is how to start one agent program. The argument "{prompt}" is
// replaced by the role's brief. Verify is the non-interactive command used
// when the harness plays the verifier role.
type Harness struct {
	Command []string `toml:"command"`
	Verify  []string `toml:"verify"`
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
		Review: Review{
			Lenses:         []string{"bugs", "design", "questions"},
			Depth:          "standard",
			Ask:            true,
			Verify:         "auto",
			VerifyKinds:    []string{"bug"},
			VerifySeverity: []string{"high", "medium"},
		},
		Harnesses: map[string]Harness{
			"claude": {
				Command: []string{"claude", "--allowedTools", "Bash(prguide:*)", "--", "{prompt}"},
				Verify:  []string{"claude", "-p", "--allowedTools", "Bash(prguide:*)", "--", "{prompt}"},
			},
			"codex": {
				Command: []string{"codex", "{prompt}"},
				Verify:  []string{"codex", "exec", "{prompt}"},
			},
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
	if !slices.Contains([]string{"auto", "always", "never"}, c.Review.Verify) {
		return fmt.Errorf("review.verify is %q: use auto, always or never", c.Review.Verify)
	}
	for _, kind := range c.Review.VerifyKinds {
		if !slices.Contains([]string{"bug", "design", "question"}, kind) {
			return fmt.Errorf("review.verify_kinds contains %q: use bug, design or question", kind)
		}
	}
	for _, sev := range c.Review.VerifySeverity {
		if !slices.Contains([]string{"high", "medium", "low"}, sev) {
			return fmt.Errorf("review.verify_severity contains %q: use high, medium or low", sev)
		}
	}
	for role, name := range map[string]string{
		"guide":    c.Roles.Guide,
		"reviewer": c.Roles.Reviewer,
		"verifier": c.Roles.Verifier,
	} {
		if name == "" || name == "none" {
			continue
		}
		h := c.Harnesses[name]
		if role == "verifier" && (len(h.Verify) > 0 || len(h.Command) > 0) {
			continue
		}
		if len(h.Command) == 0 {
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

// VerifyCommand returns the argv that runs harness non-interactively to verify
// one concern. It uses the harness's verify command when set, and falls back
// to its main command.
func (c Config) VerifyCommand(harness, prompt string) []string {
	h := c.Harnesses[harness]
	tmpl := h.Verify
	if len(tmpl) == 0 {
		tmpl = h.Command
	}
	argv := make([]string, 0, len(tmpl))
	for _, arg := range tmpl {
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

// UseMobileLayout keeps the width of the tab for each task. Leave part of
// the diff exposed so the person can tap back into it to dismiss the guide.
func (c *Config) UseMobileLayout() {
	c.Layout.Guide, c.Layout.Editor = "float", "float"
	c.Layout.Float, c.Layout.FloatRatio = "bottom", 75
	c.Layout.Reviewer, c.Layout.ReviewerRatio = "below", 25
	c.Viewer.Args = append(c.Viewer.Args, "--mode", "unified", "--wrap", "--no-sidebar", "--no-line-numbers", "--no-hunk-headers")
}
