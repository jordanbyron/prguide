package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/config"
)

func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

func TestLoadLaysTheRepositoryOverTheUser(t *testing.T) {
	user := write(t, `
editor = "nvim"
[roles]
reviewer = "codex"
[harnesses.codex]
command = ["codex", "--model", "o", "{prompt}"]
`)
	repo := write(t, `
[roles]
guide = "codex"
[layout]
guide_ratio = 55
`)
	cfg, err := config.Load(user, filepath.Join(t.TempDir(), "missing.toml"), repo)
	require.NoError(t, err)
	require.Equal(t, "codex", cfg.Roles.Guide)
	require.Equal(t, "codex", cfg.Roles.Reviewer)
	require.Equal(t, 55, cfg.Layout.GuideRatio)
	require.Equal(t, "float", cfg.Layout.Guide)
	require.Equal(t, []string{"codex", "--model", "o", "be brief"}, cfg.Command("codex", "be brief"))
	require.NotEmpty(t, cfg.Harnesses["claude"].Command)
	require.Equal(t, "nvim", cfg.EditorCommand(func(string) string { return "emacs" }))
}

func TestLoadRefusesWhatItCannotUse(t *testing.T) {
	cases := []struct {
		name, content, wantErr string
	}{
		{name: "an unknown setting", content: "edtior = \"vi\"\n", wantErr: "unknown setting edtior"},
		{name: "a role with no harness", content: "[roles]\nguide = \"gemini\"\n", wantErr: `harness "gemini"`},
		{name: "malformed TOML", content: "roles = [", wantErr: "reading"},
		{name: "bad verify mode", content: "[review]\nverify = \"sometimes\"\n", wantErr: `review.verify is "sometimes"`},
		{name: "bad verify kind", content: "[review]\nverify_kinds = [\"style\"]\n", wantErr: `review.verify_kinds contains "style"`},
		{name: "bad verify severity", content: "[review]\nverify_severity = [\"critical\"]\n", wantErr: `review.verify_severity contains "critical"`},
		{name: "verifier role with no harness", content: "[roles]\nverifier = \"gemini\"\n", wantErr: `harness "gemini"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := config.Load(write(t, c.content))
			require.ErrorContains(t, err, c.wantErr)
		})
	}
}

func TestEditorCommandFallsBack(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(k string) string { return values[k] }
	}
	cfg := config.Default()
	require.Equal(t, "code -w", cfg.EditorCommand(env(map[string]string{"VISUAL": "code -w", "EDITOR": "vim"})))
	require.Equal(t, "vim", cfg.EditorCommand(env(map[string]string{"EDITOR": "vim"})))
	require.Equal(t, "vi", cfg.EditorCommand(env(nil)))
}

func TestAFloatingPaneKeepsToOneEdge(t *testing.T) {
	layout := config.Default().Layout
	require.Equal(t, [4]float64{0.55, 0, 0.45, 1}, layout.FloatBounds())

	layout.Float, layout.FloatRatio = "bottom", 40
	require.Equal(t, [4]float64{0, 0.6, 1, 0.4}, layout.FloatBounds())
}

func TestVerificationConfigDefaultsAndOverrides(t *testing.T) {
	cfg := config.Default()
	require.Equal(t, "auto", cfg.Review.Verify)
	require.Equal(t, []string{"bug"}, cfg.Review.VerifyKinds)
	require.Equal(t, []string{"high", "medium"}, cfg.Review.VerifySeverity)
	require.False(t, cfg.Review.VerifyEnabled("quick"))
	require.False(t, cfg.Review.VerifyEnabled("standard"))
	require.True(t, cfg.Review.VerifyEnabled("deep"))
	require.Equal(t, []string{"claude", "-p", "--allowedTools", "Bash(prguide:*)", "--", "check k1"}, cfg.VerifyCommand("claude", "check k1"))
	require.Equal(t, []string{"codex", "exec", "check k1"}, cfg.VerifyCommand("codex", "check k1"))

	path := write(t, `
[roles]
verifier = "fast"

[review]
verify = "always"
verify_kinds = ["bug", "design"]
verify_severity = ["high"]

[harnesses.fast]
verify = ["claude", "-p", "--model", "haiku", "{prompt}"]
`)
	loaded, err := config.Load(path)
	require.NoError(t, err)
	require.Equal(t, "fast", loaded.Roles.Verifier)
	require.True(t, loaded.Review.VerifyEnabled("quick"))
	require.Equal(t, []string{"bug", "design"}, loaded.Review.VerifyKinds)
	require.Equal(t, []string{"high"}, loaded.Review.VerifySeverity)
	require.Equal(t, []string{"claude", "-p", "--model", "haiku", "check k1"}, loaded.VerifyCommand("fast", "check k1"))

	neverPath := write(t, "[review]\nverify = \"never\"\n")
	neverCfg, err := config.Load(neverPath)
	require.NoError(t, err)
	require.False(t, neverCfg.Review.VerifyEnabled("deep"))
}

func TestMobileLayout(t *testing.T) {
	cfg := config.Default()
	cfg.Layout.Guide, cfg.Layout.Editor, cfg.Layout.Reviewer = "left", "right", "right"
	cfg.Viewer.Args = []string{"--theme", "dark"}
	cfg.UseMobileLayout()
	require.Equal(t, "float", cfg.Layout.Guide)
	require.Equal(t, "float", cfg.Layout.Editor)
	require.Equal(t, "below", cfg.Layout.Reviewer)
	require.Equal(t, [4]float64{0, 0.25, 1, 0.75}, cfg.Layout.FloatBounds())
	require.Equal(t, []string{"--theme", "dark", "--mode", "unified", "--wrap", "--no-sidebar", "--no-line-numbers", "--no-hunk-headers"}, cfg.Viewer.Args)
}
