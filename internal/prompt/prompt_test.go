package prompt_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/prompt"
)

type verifyTarget struct {
	ID, Path string
	Line     int
}

type verifyData struct {
	ID, Path, Side, Kind, Severity, Claim, Hunk string
	Line                                        int
}

type data struct {
	PR struct {
		Number                       int
		Title, Author, Viewer, State string
		IsDraft                      bool
	}
	SelfReview bool
	Reviewer   string
	Verifier   string
	Worktree   string
	Diff       string
	Lenses     []string
	Depth      string
	Looking    string
	Pending    []verifyTarget
	Verify     verifyData
}

func TestAPersonCanAddALens(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lens-rails.md"), []byte("### Rails\n\nLook for N+1 queries."), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "plan.md"), []byte("not a lens"), 0o644))
	lib := prompt.Library{Dirs: []string{dir}}

	require.Equal(t, []string{"bugs", "design", "questions", "rails"}, lib.Lenses())
	text, err := lib.Render(prompt.Lens("rails"), data{})
	require.NoError(t, err)
	require.Contains(t, text, "N+1")
}

func TestEveryDefaultRenders(t *testing.T) {
	for _, name := range prompt.Names() {
		t.Run(name, func(t *testing.T) {
			_, err := prompt.Library{}.Render(name, data{})
			require.NoError(t, err)
		})
	}
}

func TestTheGuideIsToldAboutASeparateReviewer(t *testing.T) {
	alone, err := prompt.Library{}.Render("guide", data{})
	require.NoError(t, err)
	require.NotContains(t, alone, "reviewing the code in another pane")
	require.NotContains(t, alone, "1. Plan the walkthrough")
	require.Contains(t, alone, "prguide show PATH:LINE")

	paired, err := prompt.Library{}.Render("guide", data{Reviewer: "codex"})
	require.NoError(t, err)
	require.Contains(t, paired, "codex is reviewing the code in another pane")
	require.NotContains(t, paired, "1. Plan the walkthrough")
}

func TestWrapupAdaptsToSelfReviewAndClosedPRs(t *testing.T) {
	var self data
	self.PR.Author, self.PR.Viewer, self.PR.State = "jordan", "jordan", "OPEN"
	self.SelfReview = true
	got, err := prompt.Library{}.Render("wrapup", self)
	require.NoError(t, err)
	require.Contains(t, got, "This is a self-review: jordan opened this pull request.")
	require.Contains(t, got, "Do not thank the author")
	require.Contains(t, got, "only allows a comment review")

	var merged data
	merged.PR.Author, merged.PR.Viewer, merged.PR.State = "sam", "jordan", "MERGED"
	got, err = prompt.Library{}.Render("wrapup", merged)
	require.NoError(t, err)
	require.Contains(t, got, "This pull request is MERGED, so GitHub only allows a comment review.")
	require.NotContains(t, got, "self-review")

	var open data
	open.PR.Author, open.PR.Viewer, open.PR.State = "sam", "jordan", "OPEN"
	got, err = prompt.Library{}.Render("wrapup", open)
	require.NoError(t, err)
	require.Contains(t, got, "Do not say whether the pull request is approved.")
}

func TestTheFirstFolderWithAPromptWins(t *testing.T) {
	repo, user := t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(user, "wrapup.md"), []byte("user says #{{.PR.Number}}"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(user, "plan.md"), []byte("user plan"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "plan.md"), []byte("repo plan"), 0o644))
	lib := prompt.Library{Dirs: []string{repo, user}}

	d := data{}
	d.PR.Number = 12
	text, err := lib.Render("wrapup", d)
	require.NoError(t, err)
	require.Equal(t, "user says #12", text)

	text, err = lib.Render("plan", d)
	require.NoError(t, err)
	require.Equal(t, "repo plan", text)

	_, path, err := lib.Source("comments")
	require.NoError(t, err)
	require.Empty(t, path)
}

func TestABrokenOverrideNamesItsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plan.md")
	require.NoError(t, os.WriteFile(path, []byte("{{.Nope}}"), 0o644))
	_, err := prompt.Library{Dirs: []string{dir}}.Render("plan", data{})
	require.ErrorContains(t, err, path)

	_, err = prompt.Library{}.Render("missing", data{})
	require.ErrorContains(t, err, `no prompt named "missing"`)
}

func TestVerifyAndVerifyingPrompts(t *testing.T) {
	verifyingSubagent, err := prompt.Library{}.Render("verifying", data{
		Worktree: "/tmp/wt",
		Pending:  []verifyTarget{{ID: "k1", Path: "a.go", Line: 2}},
	})
	require.NoError(t, err)
	require.Contains(t, verifyingSubagent, "Run prguide concern verify k1 and do what it says.")
	require.NotContains(t, verifyingSubagent, "prguide concern verify --all")

	verifyingHarness, err := prompt.Library{}.Render("verifying", data{
		Verifier: "claude",
		Worktree: "/tmp/wt",
		Pending:  []verifyTarget{{ID: "k1", Path: "a.go", Line: 2}},
	})
	require.NoError(t, err)
	require.Contains(t, verifyingHarness, "prguide concern verify --all")
	require.Contains(t, verifyingHarness, "claude")

	verifyText, err := prompt.Library{}.Render("verify", data{
		Worktree: "/tmp/wt",
		Verify: verifyData{
			ID:       "k1",
			Path:     "a.go",
			Line:     2,
			Side:     "new",
			Kind:     "bug",
			Severity: "high",
			Claim:    "nil deref",
			Hunk:     "@@ -1,2 +1,3 @@\n   2 +two",
		},
	})
	require.NoError(t, err)
	require.Contains(t, verifyText, "Verify concern k1")
	require.Contains(t, verifyText, "nil deref")
	require.Contains(t, verifyText, "prguide concern verdict k1 --confirmed")
	require.Contains(t, verifyText, "Keep `/tmp/wt` clean.")
}
