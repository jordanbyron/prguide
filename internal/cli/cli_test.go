package cli_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/cli"
	"github.com/jordanbyron/prguide/internal/diff"
	"github.com/jordanbyron/prguide/internal/hunk"
	"github.com/jordanbyron/prguide/internal/review"
	"github.com/jordanbyron/prguide/internal/status"
)

const patch = `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1,2 +1,3 @@
 one
+two
 three
diff --git a/b.go b/b.go
--- a/b.go
+++ b/b.go
@@ -5,1 +5,2 @@
 five
+six
`

type navigation struct {
	path string
	side diff.Side
	line int
}

// fakeViewer is a viewer that keeps its notes in memory.
type fakeViewer struct {
	closed     bool
	next       int
	notes      map[string]hunk.Note
	user       []hunk.Note
	navigated  []navigation
	navigateEr error
}

func (v *fakeViewer) Running(context.Context) bool { return !v.closed }

func (v *fakeViewer) Selection(context.Context) (hunk.Selection, bool) {
	return hunk.Selection{}, false
}

func (v *fakeViewer) Navigate(_ context.Context, path string, side diff.Side, line int) error {
	v.navigated = append(v.navigated, navigation{path: path, side: side, line: line})
	return v.navigateEr
}

func (v *fakeViewer) PutNote(_ context.Context, n hunk.Note) (string, error) {
	v.next++
	n.ID = fmt.Sprintf("note-%d", v.next)
	v.notes[n.ID] = n
	return n.ID, nil
}

func (v *fakeViewer) RemoveNote(_ context.Context, id string) error {
	delete(v.notes, id)
	for i, n := range v.user {
		if n.ID == id {
			v.user = append(v.user[:i], v.user[i+1:]...)
			break
		}
	}
	return nil
}

func (v *fakeViewer) Notes(_ context.Context, kind string) ([]hunk.Note, error) {
	if kind == "user" {
		return append([]hunk.Note(nil), v.user...), nil
	}
	notes := make([]hunk.Note, 0, len(v.notes))
	for _, n := range v.notes {
		notes = append(notes, n)
	}
	return notes, nil
}

func (v *fakeViewer) bodies() []string {
	var bodies []string
	for _, n := range v.notes {
		bodies = append(bodies, n.Body)
	}
	return bodies
}

// noPrograms fails the test if a command reaches for git, gh or rex, unless
// offline is set, which makes every program fail as it would with no network,
// or ran is set, which records each call and lets it succeed.
type noPrograms struct {
	t       *testing.T
	offline bool
	ran     *[]string
}

func (p noPrograms) Run(_ context.Context, _, name string, args ...string) ([]byte, error) {
	if p.ran != nil {
		*p.ran = append(*p.ran, strings.Join(append([]string{name}, args...), " "))
		return nil, nil
	}
	if p.offline {
		return nil, fmt.Errorf("%s is unreachable", name)
	}
	p.t.Fatalf("unexpected call to %s %v", name, args)
	return nil, nil
}

func (p noPrograms) RunInput(_ context.Context, _ string, _ []byte, name string, args ...string) ([]byte, error) {
	return p.Run(context.Background(), "", name, args...)
}

type harness struct {
	t      *testing.T
	dir    string
	viewer *fakeViewer
	env    map[string]string
	tty    bool
	// offline makes gh, git and rex fail where a call to them would fail the test.
	offline bool
	// ran, when set, collects the programs commands run instead of failing the test.
	ran *[]string
	// runner, when set, replaces the default noPrograms runner.
	runner cli.Runner
	// runWithEnv, when set, intercepts harness-spawned non-interactive commands.
	runWithEnv func(ctx context.Context, dir string, env map[string]string, argv []string) ([]byte, error)
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	root := filepath.Join(t.TempDir(), ".prguide")
	dir := filepath.Join(root, "reviews", "7")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "voice.md"), []byte("Review comments sam posted on recent pull requests:\n\n---\n\nCould this be simpler?\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pr.diff"), []byte(patch), 0o644))
	require.NoError(t, review.Store{Dir: dir}.Create(&review.Review{
		PR:    review.PullRequest{Repo: "acme/widgets", Number: 7, Title: "Add two", Author: "sam", HeadSHA: "abc"},
		Phase: review.Planning,
	}))
	return &harness{
		t: t, dir: dir, viewer: &fakeViewer{notes: map[string]hunk.Note{}},
		env: map[string]string{"PRGUIDE_REVIEW": dir, "XDG_CONFIG_HOME": t.TempDir()},
	}
}

func (h *harness) run(stdin string, args ...string) (string, error) {
	h.t.Helper()
	var out bytes.Buffer
	runner := h.runner
	if runner == nil {
		runner = noPrograms{h.t, h.offline, h.ran}
	}
	app := &cli.App{
		Run: runner, Getenv: func(k string) string { return h.env[k] }, Dir: h.dir,
		Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &out,
		IsTerminal: func() bool { return h.tty },
		RunWithEnv: h.runWithEnv,
		NewViewer:  func(string) cli.Viewer { return h.viewer },
	}
	err := app.Execute(context.Background(), args)
	return out.String(), err
}

func (h *harness) must(stdin string, args ...string) string {
	h.t.Helper()
	out, err := h.run(stdin, args...)
	require.NoError(h.t, err, out)
	return out
}

func (h *harness) review() *review.Review {
	h.t.Helper()
	r, err := review.Store{Dir: h.dir}.Load()
	require.NoError(h.t, err)
	return r
}

const plan = `{"overview":"Adds two and six.","steps":[
	{"title":"Two","description":"d","changes":[{"path":"a.go"}]},
	{"title":"Six","description":"d","changes":[{"path":"b.go"}]}]}`

const allClean = `{"a.go":"clean","b.go":"clean"}`

func TestTheGuidesPathThroughAReview(t *testing.T) {
	h := newHarness(t)

	ctxOut := h.must("", "context")
	require.Contains(t, ctxOut, "## Plan the walkthrough")
	require.NotContains(t, ctxOut, "## Look for concerns")
	require.NotContains(t, ctxOut, "## Draft the review comments")

	out := h.must(`{"overview":"o","steps":[{"title":"Two","description":"d","changes":[{"path":"a.go"}]}]}`, "plan", "set")
	require.Contains(t, out, "Saved the plan: 2 steps")
	require.Contains(t, out, "\"Everything else\":\n  - b.go\n")
	require.Equal(t, review.Reviewing, h.review().Phase)

	out = h.must(plan, "plan", "set")
	require.NotContains(t, out, "Everything else")
	require.Contains(t, out, "## Look for concerns")
	require.Contains(t, out, "prguide concern done")
	require.NotContains(t, out, "## Draft the review comments")
	require.Equal(t, review.Reviewing, h.review().Phase)

	h.must("", "concern", "add", "--file", "b.go", "--line", "6", "--severity", "high", "--note", "six is unchecked")
	_, err := h.run("", "comment", "done")
	require.ErrorContains(t, err, "finish looking for concerns first")

	out = h.must(`{"a.go":"clean","b.go":["k1"]}`, "concern", "done")
	require.Equal(t, review.Drafting, h.review().Phase)
	require.Contains(t, out, "six is unchecked")
	require.Contains(t, out, "Could this be simpler?")
	require.Contains(t, out, "## Draft the review comments")
	require.Contains(t, out, "prguide comment done")
	require.NotContains(t, out, "## Look for concerns")

	h.must("needs a test", "comment", "add", "--from", "k1")
	require.Empty(t, h.viewer.bodies(), "the overview shows no notes")

	_, err = h.run("x", "comment", "add", "--file", "missing.go", "--line", "40")
	require.ErrorContains(t, err, "missing.go is not in the diff")

	h.must("needs a test, please", "comment", "set", "c2")

	out = h.must("", "comment", "done")
	require.Equal(t, review.Walkthrough, h.review().Phase)
	require.Contains(t, out, "## Walkthrough")

	require.Contains(t, h.must("", "step", "show", "next"), "Step 1 of 2: Two")
	require.Empty(t, h.viewer.bodies(), "step 1 has no notes of its own")
	require.Contains(t, h.must("", "step", "show", "2"), "c2 (agent, pending) b.go:6  needs a test, please")
	require.ElementsMatch(t, []string{"six is unchecked", "needs a test, please"}, h.viewer.bodies())
	h.must("", "step", "show", "1")
	require.Empty(t, h.viewer.bodies())
	require.Len(t, h.review().Comments, 1, "a hidden comment is kept")

	h.must("", "comment", "approve", "c2")
	wrapOut := h.must("", "wrapup")
	require.Contains(t, wrapOut, "## Approved comments")
	require.Contains(t, wrapOut, "c2 (agent, approved) b.go:6  needs a test, please")
	require.Contains(t, wrapOut, "Could this be simpler?")
	require.Contains(t, wrapOut, "## Write the summary")
	require.Equal(t, []string{"needs a test, please"}, h.viewer.bodies(), "the wrap-up shows what will be posted")
	h.must("Mostly good.", "summary", "set")
	r := h.review()
	require.Equal(t, review.WrapUp, r.Phase)
	require.Equal(t, "Mostly good.", r.Summary)
}

func TestTheGuideWaitsForASeparateReviewer(t *testing.T) {
	h := newHarness(t)
	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.Reviewer.Harness = "codex"
		return nil
	})
	require.NoError(t, err)

	out := h.must(plan, "plan", "set")
	require.Equal(t, review.Reviewing, h.review().Phase)
	require.Contains(t, out, "prguide concern list --wait")
	require.NotContains(t, out, "## Look for concerns")
	require.NotContains(t, out, "## Draft the review comments")

	reviewerCtx := h.must("", "context", "--role", "reviewer")
	require.Contains(t, reviewerCtx, "## Look for concerns")
	require.Contains(t, reviewerCtx, "prguide concern done")
	h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--note", "two is wrong")
	require.Equal(t, "codex", h.review().Concerns[0].Source)
	require.Contains(t, h.must("", "concern", "list"), "codex is still reviewing")

	_, err = h.run("", "comment", "done")
	require.ErrorContains(t, err, "codex is still reviewing")

	doneOut := h.must(`{"a.go":["k1"],"b.go":"clean"}`, "concern", "done")
	require.Contains(t, doneOut, "You are finished.")
	require.NotContains(t, doneOut, "## Draft the review comments")
	require.True(t, h.review().Reviewer.Done)
	require.Equal(t, review.Reviewing, h.review().Phase)

	out = h.must("", "concern", "list", "--wait")
	require.Equal(t, review.Drafting, h.review().Phase)
	require.Contains(t, out, "two is wrong")
	require.Contains(t, out, "Could this be simpler?")
	require.Contains(t, out, "## Draft the review comments")

	out = h.must("", "comment", "done")
	require.Equal(t, review.Walkthrough, h.review().Phase)
	require.Contains(t, out, "## Walkthrough")
}

func TestSyncAdoptsNotesWrittenInTheViewer(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	h.viewer.user = []hunk.Note{{ID: "user:1", Path: "a.go", Side: diff.New, Line: 2, Body: "why two?"}}

	require.Contains(t, h.must("", "sync"), "Adopted 1 of your notes")
	h.must("", "sync")

	r := h.review()
	require.Len(t, r.Comments, 1)
	require.Equal(t, "user", r.Comments[0].Author)
	require.Equal(t, 1, r.Comments[0].Step)
	require.Empty(t, h.viewer.user)
	require.Equal(t, []string{"why two?"}, h.viewer.bodies())
}

func TestSyncShowsAgainWhatAReopenedViewerLost(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	h.must("needs a test", "comment", "add", "--file", "b.go", "--line", "6")
	h.must("", "step", "show", "2")
	h.viewer.notes = map[string]hunk.Note{"stray": {ID: "stray", Label: "c9 · comment to post", Body: "left behind"}}

	h.must("", "sync")
	require.Equal(t, []string{"needs a test"}, h.viewer.bodies())
}

func TestANoteDeletedInTheViewerDropsItsComment(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	h.must("needs a test", "comment", "add", "--file", "b.go", "--line", "6")
	h.must("", "step", "show", "2")
	noteID := h.review().Comments[0].NoteID

	h.must("", "note", "forget", noteID)
	require.Len(t, h.review().Comments, 1, "the note is still in the viewer")

	h.viewer.closed = true
	h.viewer.notes = map[string]hunk.Note{}
	h.must("", "note", "forget", noteID)
	require.Len(t, h.review().Comments, 1, "a closing viewer deleted nothing")

	h.viewer.closed = false
	h.must("", "note", "forget", noteID)
	require.Empty(t, h.review().Comments)
}

func TestOnlyThePersonSubmits(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	h.must("Mostly good.", "summary", "set")

	_, err := h.run("", "submit", "--event", "approve", "--yes")
	require.ErrorContains(t, err, "submitting needs the person")

	// A harness that hands its commands a terminal is still not a person,
	// whatever else it sets.
	h.tty, h.env["PRGUIDE_AGENT"], h.env["PRGUIDE_VIEWER"] = true, "1", "1"
	_, err = h.run("y\n", "submit", "--event", "approve", "--yes")
	require.ErrorContains(t, err, "submitting needs the person")
	delete(h.env, "PRGUIDE_AGENT")

	// The viewer says which comments its dialog showed.
	_, err = h.run("", "submit", "--event", "approve", "--yes", "--only", "c9")
	require.ErrorContains(t, err, "the approved comments changed")
	delete(h.env, "PRGUIDE_VIEWER")

	h.offline = true
	_, err = h.run("n\n", "submit", "--event", "approve")
	require.ErrorContains(t, err, "not submitted")
	require.Equal(t, review.Reviewing, h.review().Phase)

	out := h.must("", "submit", "--event", "comment", "--dry-run")
	require.Contains(t, out, `"event": "COMMENT"`)
	require.Contains(t, out, `"commit_id": "abc"`)
}

func TestASubmittedReviewStaysSubmitted(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.Phase, r.ReviewURL = review.Submitted, "https://example.test/review/1"
		return nil
	})
	require.NoError(t, err)

	_, err = h.run("", "wrapup")
	require.ErrorContains(t, err, "already submitted")
	require.Equal(t, review.Submitted, h.review().Phase)
}

func TestWebOpensThePostedReviewOnceThereIsOne(t *testing.T) {
	for _, tc := range []struct {
		name      string
		submitted bool
		want      string
	}{
		{"before posting", false, "gh pr view https://github.com/acme/widgets/pull/7 --web"},
		{"after posting", true, "rex open https://github.com/acme/widgets/pull/7#pullrequestreview-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.must(plan, "plan", "set")
			_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
				r.PR.URL = "https://github.com/acme/widgets/pull/7"
				if tc.submitted {
					r.Phase, r.ReviewURL = review.Submitted, r.PR.URL+"#pullrequestreview-1"
				}
				return nil
			})
			require.NoError(t, err)

			h.ran = &[]string{}
			h.must("", "web")
			require.Equal(t, []string{tc.want}, *h.ran)
		})
	}
}

func TestACommentIsCheckedBeforeTheEditorOpens(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")

	_, err := h.run("", "comment", "add", "--edit", "--file", "missing.go", "--line", "1")
	require.ErrorContains(t, err, "missing.go is not in the diff")

	_, err = h.run("", "comment", "add", "--edit", "--file", "a.go", "--line", "2", "--start-line", "5")
	require.ErrorContains(t, err, "start line 5 is not before line 2")
}

func TestOffDiffCommentsAreKeptApprovedAndFoldedIntoSummary(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	h.must("Mostly good.", "summary", "set")

	// Agent-drafted off-diff comment starts pending and can be approved.
	out := h.must("check this unchanged line", "comment", "add", "--file", "b.go", "--line", "40")
	require.Contains(t, out, "c1 (agent, pending, off-diff) b.go:40")

	// A user note written in Hunk on an expanded unchanged line is adopted as approved off-diff.
	h.viewer.user = []hunk.Note{{ID: "user:off", Path: "a.go", Side: diff.New, Line: 20, Body: "spotted after expanding"}}
	require.Contains(t, h.must("", "sync"), "Adopted 1 of your notes")

	r := h.review()
	require.Len(t, r.Comments, 2)
	require.True(t, r.Comments[0].OffDiff)
	require.False(t, r.Comments[0].Approved)
	require.True(t, r.Comments[1].OffDiff)
	require.True(t, r.Comments[1].Approved)
	require.Equal(t, 1, r.Comments[1].Step)

	// Only approved off-diff comment goes into the submitted review body.
	dry := h.must("", "submit", "--event", "comment", "--dry-run")
	require.Contains(t, dry, "spotted after expanding")
	require.NotContains(t, dry, "check this unchanged line")
	require.Contains(t, dry, `"comments": []`)

	// Approving the agent's off-diff comment includes both in the summary body.
	h.must("", "comment", "approve", "c1")
	dry = h.must("", "submit", "--event", "comment", "--dry-run")
	require.Contains(t, dry, "check this unchanged line")
	require.Contains(t, dry, "spotted after expanding")
	require.Contains(t, dry, `"comments": []`)
}

func TestOwnAndClosedPRsAllowOnlyCommentReviews(t *testing.T) {
	cases := []struct {
		name    string
		viewer  string
		state   string
		wantErr string
	}{
		{"own PR", "sam", "OPEN", "you opened this pull request"},
		{"merged PR", "ana", "MERGED", "already merged"},
		{"closed PR", "ana", "CLOSED", "closed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.must(plan, "plan", "set")
			h.must("Notes on this change.", "summary", "set")
			_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
				r.PR.Viewer = tc.viewer
				r.PR.State = tc.state
				return nil
			})
			require.NoError(t, err)

			_, err = h.run("", "decide", "approve")
			require.ErrorContains(t, err, tc.wantErr)
			_, err = h.run("", "decide", "request-changes")
			require.ErrorContains(t, err, tc.wantErr)
			_, err = h.run("", "submit", "--event", "approve", "--dry-run")
			require.ErrorContains(t, err, tc.wantErr)

			h.must("", "decide", "comment")
			require.Contains(t, h.must("", "submit", "--dry-run"), `"event": "COMMENT"`)
		})
	}
}

func TestWrapupGetsSelfReviewContext(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.PR.Viewer = "sam"
		r.PR.State = "OPEN"
		return nil
	})
	require.NoError(t, err)

	require.Contains(t, h.must("", "context"), "Self-review: sam opened this pull request.")
	require.Contains(t, h.must("", "status"), "self-review: you opened this pull request")
	out := h.must("", "wrapup")
	require.Contains(t, out, "This is a self-review: sam opened this pull request.")
	require.Contains(t, out, "Do not thank the author")
}

func TestThePersonDecidesBeforeTheyPost(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	h.must("Mostly good.", "summary", "set")

	_, err := h.run("", "submit", "--dry-run")
	require.ErrorContains(t, err, "no decision yet")

	_, err = h.run("", "decide", "maybe")
	require.ErrorContains(t, err, "not approve, comment or request-changes")
	h.must("", "decide", "request-changes")
	require.Equal(t, "request-changes", h.review().Event)
	require.Contains(t, h.must("", "submit", "--dry-run"), `"event": "REQUEST_CHANGES"`)
}

func TestAConcernSaysWhatKindItIs(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")

	out := h.must("", "concern", "add", "--file", "b.go", "--line", "6", "--kind", "design", "--severity", "low", "--note", "six belongs on the counter")
	require.Contains(t, out, "[design, low] b.go:6")
	require.Contains(t, h.must("", "concern", "add", "--file", "b.go", "--line", "6", "--note", "six is unchecked"), "[bug] b.go:6")

	_, err := h.run("", "concern", "add", "--file", "b.go", "--line", "6", "--kind", "style", "--note", "x")
	require.ErrorContains(t, err, `"style" is not a kind of concern: use bug, design, question`)

	h.must("", "step", "show", "2")
	h.must("", "nits", "show")
	var labels []string
	for _, n := range h.viewer.notes {
		labels = append(labels, n.Label)
	}
	require.ElementsMatch(t, []string{"k1 · design · concern · low", "k2 · concern"}, labels)
}

func TestTheChecksReachTheAgentAndThePerson(t *testing.T) {
	h := newHarness(t)
	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.PR.Checks = []review.Check{{Name: "test", State: "pass"}, {Name: "lint", State: "fail"}, {Name: "build", State: "pending"}}
		return nil
	})
	require.NoError(t, err)

	want := "1 failing (lint), 1 running (build), 1 passed"
	require.Contains(t, h.must("", "context"), "Checks: "+want)
	require.Contains(t, h.must("", "status"), "checks: "+want)
}

func TestTheReviewerLooksOnlyForWhatThePersonChose(t *testing.T) {
	h := newHarness(t)
	everything := h.must("", "context", "--role", "reviewer")
	require.Contains(t, everything, "chose what it looks for: bugs, design, questions.")
	require.Contains(t, everything, "### Design")

	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.Lenses, r.Depth = []string{"bugs"}, "quick"
		return nil
	})
	require.NoError(t, err)

	out := h.must("", "context", "--role", "reviewer")
	require.Contains(t, out, "chose what it looks for: bugs.")
	require.Contains(t, out, "### Bugs")
	require.NotContains(t, out, "### Design")
	require.Contains(t, out, "asked for a quick review")
	require.Contains(t, h.must("", "status"), "looking for: bugs, quick depth")
}

func TestASubmittedReviewCannotBePlannedAgain(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.Phase, r.ReviewURL = review.Submitted, "https://example.test/review/1"
		return nil
	})
	require.NoError(t, err)

	_, err = h.run(plan, "plan", "set")
	require.ErrorContains(t, err, "already submitted")
	require.Equal(t, review.Submitted, h.review().Phase)
}

func TestANewPlanTakesTheOldStepsNotesDown(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	h.must("", "concern", "add", "--file", "b.go", "--line", "6", "--severity", "low", "--note", "six could be a constant")
	h.must("", "step", "show", "2")
	h.must("", "nits", "show")
	require.Len(t, h.viewer.bodies(), 1)

	h.must(plan, "plan", "set")
	require.Empty(t, h.viewer.bodies(), "the overview shows no notes")
	require.False(t, h.review().Nits)
}

func TestABrokenLensIsReportedNotDropped(t *testing.T) {
	h := newHarness(t)
	prompts := filepath.Join(filepath.Dir(filepath.Dir(h.dir)), "prompts")
	require.NoError(t, os.MkdirAll(prompts, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(prompts, "lens-rails.md"), []byte("Check {{.Nope}}."), 0o644))
	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.Lenses = []string{"bugs", "rails", "gone"}
		return nil
	})
	require.NoError(t, err)

	_, err = h.run("", "context", "--role", "reviewer")
	require.ErrorContains(t, err, "lens-rails.md")

	require.NoError(t, os.WriteFile(filepath.Join(prompts, "lens-rails.md"), []byte("### Rails\n\nLook for N+1 queries."), 0o644))
	out := h.must("", "context", "--role", "reviewer")
	require.Contains(t, out, "N+1 queries")
}

func TestAnEmptyBodyIsNotARequestToRead(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	_, err := h.run("stale text on standard input", "comment", "add", "--file", "b.go", "--line", "6", "--body", "")
	require.Error(t, err)
	require.Empty(t, h.review().Comments)

	h.tty = true
	h.must("typed at the terminal", "comment", "add", "--file", "b.go", "--line", "6", "--body", "-")
	require.Equal(t, "typed at the terminal", h.review().Comments[0].Body)
}

func TestOnlyApprovedCommentsArePosted(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	h.must("Mostly good.", "summary", "set")
	h.must("", "concern", "add", "--file", "b.go", "--line", "6", "--note", "six is unchecked")

	require.Contains(t, h.must("drafted by the guide", "comment", "add", "--file", "a.go", "--line", "2"), "c2 (agent, pending)")
	require.Contains(t, h.must("on the concern's line", "comment", "add", "--from", "k1"), "c3 (agent, pending) b.go:6")
	require.Contains(t, h.must("mine", "comment", "add", "--file", "a.go", "--line", "2", "--author", "user"), "c4 (user, approved)")
	_, err := h.run("x", "comment", "add")
	require.ErrorContains(t, err, "say where the comment goes")

	posted := func() string { return h.must("", "submit", "--event", "comment", "--dry-run") }
	require.NotContains(t, posted(), "drafted by the guide")
	require.Contains(t, posted(), "mine")

	require.Contains(t, h.must("", "comment", "approve", "c2"), "1 changed. 2 approved to post, 1 pending.")
	require.Contains(t, posted(), "drafted by the guide")
	require.NotContains(t, posted(), "on the concern's line")

	// New text from an agent is not what the person approved.
	require.Contains(t, h.must("rewritten by the guide", "comment", "set", "c2"), "pending until the person approves")
	require.False(t, h.review().Comments[0].Approved)
	require.NotContains(t, posted(), "rewritten by the guide")

	require.Contains(t, h.must("", "comment", "approve", "--all"), "2 changed. 3 approved to post, 0 pending.")
	require.Contains(t, h.must("", "comment", "approve", "--undo", "--step", "2"), "1 changed. 2 approved to post, 1 pending.")
	_, err = h.run("", "comment", "approve")
	require.ErrorContains(t, err, "say which comments")
	_, err = h.run("", "comment", "approve", "--step", "9")
	require.ErrorContains(t, err, "there is no step 9")
	require.Contains(t, h.must("", "comment", "approve", "--toggle", "c2", "c2"), "1 changed.")
	_, err = h.run("x", "comment", "add", "--from", "k1", "--line", "2")
	require.ErrorContains(t, err, "--from takes the concern's file")

	// Saving the same text again changes nothing, and says nothing untrue.
	require.NotContains(t, h.must("mine", "comment", "set", "c4"), "pending")
	require.True(t, h.review().Comments[2].Approved)
}

// scripted answers git and gh the way start needs them to reach its first
// question: a repository at root and pull request 9, approved and mergeable.
type scripted struct {
	root   string
	remote string
}

func (s scripted) Run(_ context.Context, _, name string, args ...string) ([]byte, error) {
	switch {
	case name == "git" && args[0] == "rev-parse":
		return []byte(filepath.Join(s.root, ".git")), nil
	case name == "git" && args[0] == "remote" && s.remote != "":
		return []byte(s.remote + "\n"), nil
	case name == "gh" && args[0] == "pr":
		return []byte(`{"number":9,"title":"Fix it","url":"https://github.com/acme/widgets/pull/9","headRefOid":"abc",
			"author":{"login":"sam"},"state":"OPEN","latestReviews":[{"author":{"login":"ana"},"state":"APPROVED"}],
			"mergeStateStatus":"CLEAN"}`), nil
	case name == "gh" && args[0] == "api" && len(args) > 1 && args[1] == "user":
		return []byte("jordan\n"), nil
	}
	return nil, fmt.Errorf("%s %v is not scripted", name, args)
}

func (s scripted) RunInput(ctx context.Context, dir string, _ []byte, name string, args ...string) ([]byte, error) {
	return s.Run(ctx, dir, name, args...)
}

func TestAReviewerHearsAPullRequestIsAlreadyApprovedBeforeStarting(t *testing.T) {
	root := t.TempDir()
	var out bytes.Buffer
	app := &cli.App{
		Run: scripted{root: root}, Getenv: func(k string) string { return map[string]string{"XDG_CONFIG_HOME": t.TempDir()}[k] },
		Dir: root, Stdin: strings.NewReader("n\n"), Stdout: &out, Stderr: &out,
		IsTerminal: func() bool { return true },
	}
	cmd := app.Command()
	cmd.SetArgs([]string{"start", "9"})
	require.NoError(t, cmd.ExecuteContext(context.Background()), out.String())

	require.Contains(t, out.String(), "#9 Already approved by ana and ready to merge.")
	require.Contains(t, out.String(), "Review it anyway? [yes]: No review started.")
	require.NoDirExists(t, filepath.Join(root, ".prguide"))
}

// lockedBuffer lets a test read command output while the command waits on input.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestStartHereKeepsAnErrorOnScreenUntilAcknowledged(t *testing.T) {
	root := t.TempDir()
	inR, inW := io.Pipe()
	defer func() { _ = inR.Close() }()
	var stdout, stderr lockedBuffer
	env := map[string]string{"XDG_CONFIG_HOME": t.TempDir(), "REX_BLOCK": "block-1"}
	app := &cli.App{
		Run:    scripted{root: root, remote: "git@github.com:acme/other.git"},
		Getenv: func(k string) string { return env[k] },
		Dir:    root, Stdin: inR, Stdout: &stdout, Stderr: &stderr,
		IsTerminal: func() bool { return true },
	}
	cmd := app.Command()
	cmd.SetArgs([]string{"start", "--here", "https://github.com/acme/widgets/pull/9"})

	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(context.Background()) }()

	require.Eventually(t, func() bool {
		return strings.Contains(stderr.String(), "Press Return to close.")
	}, time.Second, 5*time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("command exited before Return was pressed: %v", err)
	default:
	}

	_, err := inW.Write([]byte("\n"))
	require.NoError(t, err)
	require.NoError(t, inW.Close())

	err = <-done
	require.ErrorContains(t, err, "#9 belongs to acme/widgets, and this checkout's origin remote is acme/other")
	require.Contains(t, stderr.String(), "prguide: "+err.Error())
	wantStatus := status.Record{
		State: status.Failed,
		Title: "Review acme/widgets#9 - Fix it",
		Msg:   err.Error(),
	}.Sequence()
	require.Contains(t, stdout.String(), wantStatus)
	require.NoDirExists(t, filepath.Join(root, ".prguide"))
}

func TestStartHereDoesNotPauseWhenNotWaitingForAPerson(t *testing.T) {
	cases := []struct {
		name   string
		remote string
		tty    bool
		args   []string
	}{
		{"without a terminal", "git@github.com:acme/other.git", false, []string{"start", "--here", "https://github.com/acme/widgets/pull/9"}},
		{"without --here", "git@github.com:acme/other.git", true, []string{"start", "https://github.com/acme/widgets/pull/9"}},
		{"when the person closes input", "", true, []string{"start", "--here", "9"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			var stdout, stderr bytes.Buffer
			env := map[string]string{"XDG_CONFIG_HOME": t.TempDir(), "REX_BLOCK": "block-1"}
			app := &cli.App{
				Run:    scripted{root: root, remote: tc.remote},
				Getenv: func(k string) string { return env[k] },
				Dir:    root, Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
				IsTerminal: func() bool { return tc.tty },
			}
			cmd := app.Command()
			cmd.SetArgs(tc.args)
			require.Error(t, cmd.ExecuteContext(context.Background()))
			require.NotContains(t, stderr.String(), "Press Return to close.")
		})
	}
}

func TestTheApprovalReachesTheAgentAndThePerson(t *testing.T) {
	h := newHarness(t)
	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.PR.ApprovedBy = []string{"ana"}
		return nil
	})
	require.NoError(t, err)

	require.Contains(t, h.must("", "context"), "Already approved by ana.\n")
	require.Contains(t, h.must("", "status"), "Already approved by ana.\n")
}

func TestVersion(t *testing.T) {
	h := newHarness(t)
	require.NotEmpty(t, strings.TrimSpace(h.must("", "version")))
	require.Contains(t, h.must("", "--version"), "prguide version")
}

// fakeEditor stands in for rex opening an editor pane: split records the draft
// and marker paths, and wait simulates the editor writing to the draft and
// creating the marker only on a clean exit.
type fakeEditor struct {
	write   *string
	save    bool
	openErr error
	draft   string
	done    string
	closed  []string
	floated bool
}

func (e *fakeEditor) Run(_ context.Context, _, name string, args ...string) ([]byte, error) {
	if name != "rex" || len(args) == 0 {
		return nil, fmt.Errorf("unexpected call to %s %v", name, args)
	}
	switch args[0] {
	case "split":
		if e.openErr != nil {
			return nil, e.openErr
		}
		e.draft, e.done = args[len(args)-2], args[len(args)-1]
		return []byte(`{"block_ids":["block-1"]}`), nil
	case "api":
		e.floated = true
		return []byte(`{"layer_id":"layer-1"}`), nil
	case "wait":
		if e.write != nil {
			if err := os.WriteFile(e.draft, []byte(*e.write), 0o644); err != nil {
				return nil, err
			}
		}
		if e.save {
			if err := os.WriteFile(e.done, nil, 0o644); err != nil {
				return nil, err
			}
		}
		return nil, nil
	case "block":
		if len(args) >= 3 && args[1] == "close" {
			e.closed = append(e.closed, args[2])
			return nil, nil
		}
	}
	return nil, fmt.Errorf("unexpected rex %v", args)
}

func (e *fakeEditor) RunInput(ctx context.Context, dir string, _ []byte, name string, args ...string) ([]byte, error) {
	return e.Run(ctx, dir, name, args...)
}

func TestEditorCancelLeavesReviewUntouched(t *testing.T) {
	for _, layout := range []string{"float", "right"} {
		t.Run(layout, func(t *testing.T) {
			setup := func(t *testing.T) *harness {
				t.Helper()
				h := newHarness(t)
				if layout != "float" {
					cfgPath := filepath.Join(filepath.Dir(filepath.Dir(h.dir)), "config.toml")
					require.NoError(t, os.WriteFile(cfgPath, []byte("[layout]\neditor = \""+layout+"\"\n"), 0o644))
				}
				h.must(plan, "plan", "set")
				return h
			}

			t.Run("editing an existing comment", func(t *testing.T) {
				h := setup(t)
				h.must("needs a test", "comment", "add", "--file", "b.go", "--line", "6")
				h.must("", "step", "show", "2")
				noteID := h.review().Comments[0].NoteID

				empty := ""
				ed := &fakeEditor{write: &empty, save: false}
				h.runner = ed

				h.must("", "comment", "edit", "--note", noteID)
				require.Equal(t, []string{"block-1"}, ed.closed)
				require.Equal(t, layout == "float", ed.floated)
				r := h.review()
				require.Len(t, r.Comments, 1)
				require.Equal(t, "needs a test", r.Comments[0].Body)
				require.False(t, r.Comments[0].Approved)
				require.Equal(t, []string{"needs a test"}, h.viewer.bodies())
			})

			t.Run("promoting a concern", func(t *testing.T) {
				h := setup(t)
				h.must("", "concern", "add", "--file", "b.go", "--line", "6", "--note", "six is unchecked")
				h.must("", "step", "show", "2")
				noteID := h.review().Concerns[0].NoteID

				ed := &fakeEditor{save: false}
				h.runner = ed

				h.must("", "comment", "edit", "--note", noteID)
				require.Equal(t, []string{"block-1"}, ed.closed)
				require.Empty(t, h.review().Comments)
				require.Len(t, h.review().Concerns, 1)
			})

			t.Run("adding a new comment", func(t *testing.T) {
				h := setup(t)
				text := "half written"
				ed := &fakeEditor{write: &text, save: false}
				h.runner = ed

				h.must("", "comment", "add", "--edit", "--file", "a.go", "--line", "2")
				require.Equal(t, []string{"block-1"}, ed.closed)
				require.Empty(t, h.review().Comments)
			})

			t.Run("editing the summary", func(t *testing.T) {
				h := setup(t)
				h.must("Mostly good.", "summary", "set")
				empty := ""
				ed := &fakeEditor{write: &empty, save: false}
				h.runner = ed

				h.must("", "summary", "edit")
				require.Equal(t, []string{"block-1"}, ed.closed)
				require.Equal(t, "Mostly good.", h.review().Summary)
			})
		})
	}
}

func TestEditorSaveUpdatesCommentAndOpenErrorCleansUpDraft(t *testing.T) {
	t.Run("clean exit saves and approves", func(t *testing.T) {
		h := newHarness(t)
		h.must(plan, "plan", "set")
		h.must("needs a test", "comment", "add", "--file", "b.go", "--line", "6")
		h.must("", "step", "show", "2")

		updated := "updated text\n\n<!-- prguide: everything from this line down is ignored.\nhelp\n-->\n"
		ed := &fakeEditor{write: &updated, save: true}
		h.runner = ed

		out := h.must("", "comment", "edit", "c1")
		require.Contains(t, out, "Saved c1")
		require.Empty(t, ed.closed)
		r := h.review()
		require.Equal(t, "updated text", r.Comments[0].Body)
		require.True(t, r.Comments[0].Approved)
		require.Equal(t, []string{"updated text"}, h.viewer.bodies())
	})

	t.Run("rex open error returns error and removes promoted draft", func(t *testing.T) {
		h := newHarness(t)
		h.must(plan, "plan", "set")
		h.must("", "concern", "add", "--file", "b.go", "--line", "6", "--note", "six is unchecked")
		h.must("", "step", "show", "2")
		noteID := h.review().Concerns[0].NoteID

		h.runner = &fakeEditor{openErr: fmt.Errorf("rex is not running")}
		_, err := h.run("", "comment", "edit", "--note", noteID)
		require.ErrorContains(t, err, "rex is not running")
		require.Empty(t, h.review().Comments)
	})
}

func TestCommentRmDropsByViewerNoteID(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	h.must("", "concern", "add", "--file", "b.go", "--line", "6", "--note", "six is unchecked")
	h.must("needs a test", "comment", "add", "--file", "b.go", "--line", "6")
	h.must("", "step", "show", "2")
	noteID := h.review().Comments[0].NoteID

	out := h.must("", "comment", "rm", noteID)
	require.Contains(t, out, "Dropped c2")
	require.Empty(t, h.review().Comments)
	require.Len(t, h.review().Concerns, 1)
	require.Equal(t, []string{"six is unchecked"}, h.viewer.bodies())
}

func TestExistingThreadsReachBothRolesAndNeverGetPosted(t *testing.T) {
	h := newHarness(t)
	require.NotContains(t, h.must("", "context"), "## Existing review threads")

	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.PR.Threads = []review.Thread{
			{
				ID: "t1", Path: "a.go", Line: 2, Side: diff.New,
				Comments: []review.ThreadComment{
					{Author: "ana", Body: "Should two be a constant?\nFirst line\nSecond line"},
					{Author: "sam", Body: "Kept inline for now."},
				},
			},
			{
				ID: "t2", Path: "b.go", StartLine: 5, Line: 6, Side: diff.Old, Resolved: true,
				Comments: []review.ThreadComment{
					{Author: "bo", Body: "Why remove five?"},
					{Author: "sam", Body: "Replaced by six."},
				},
			},
			{
				ID: "t3", Path: "old.go", Line: 19, Side: diff.New, Outdated: true,
				Comments: []review.ThreadComment{
					{Author: "ana", Body: "Typo in comment."},
				},
			},
		}
		return nil
	})
	require.NoError(t, err)

	for _, args := range [][]string{{"context"}, {"context", "--role", "reviewer"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			out := h.must("", args...)
			require.Contains(t, out, "## Existing review threads")
			require.Contains(t, out, "- `a.go:2`")
			require.Contains(t, out, "  - @ana: Should two be a constant?\n    First line\n    Second line")
			require.Contains(t, out, "  - @sam: Kept inline for now.")
			require.Contains(t, out, "- `b.go:5-6 (old)` [resolved]")
			require.Contains(t, out, "  - @bo: Why remove five?")
			require.Contains(t, out, "- `old.go:19` [outdated]")
			require.Contains(t, out, "  - @ana: Typo in comment.")
		})
	}

	require.Contains(t, h.must("", "context", "--role", "reviewer"), "existing review threads")
	planOut := h.must(plan, "plan", "set")
	require.Contains(t, planOut, "existing review threads")
	draftOut := h.must(allClean, "concern", "done")
	require.Contains(t, draftOut, "existing review thread already settled")

	// Existing threads are never adopted by sync or submitted with the review.
	h.must("", "sync")
	require.Empty(t, h.review().Comments)
	h.must("Looks good.", "summary", "set")
	sub := h.must("", "submit", "--event", "comment", "--dry-run")
	require.NotContains(t, sub, "Should two be a constant?")
	require.NotContains(t, sub, "Why remove five?")
	require.NotContains(t, sub, "Typo in comment.")
}

type startRunner struct {
	root        string
	threadsJSON string
}

func (s *startRunner) Run(_ context.Context, _, name string, args ...string) ([]byte, error) {
	switch {
	case name == "git" && args[0] == "rev-parse":
		return []byte(filepath.Join(s.root, ".git")), nil
	case name == "git" && args[0] == "remote":
		return []byte("git@github.com:acme/widgets.git\n"), nil
	case name == "git" && (args[0] == "fetch" || args[0] == "worktree" || args[0] == "checkout"):
		return nil, nil
	case name == "git" && args[0] == "merge-base":
		return []byte("base123\n"), nil
	case name == "git" && args[0] == "-c":
		return []byte(patch), nil
	case name == "gh" && args[0] == "pr":
		return []byte(`{"number":9,"title":"Fix it","url":"https://github.com/acme/widgets/pull/9",
			"baseRefName":"main","headRefName":"fix","headRefOid":"abc123","author":{"login":"sam"}}`), nil
	case name == "gh" && args[0] == "api" && args[1] == "graphql":
		return []byte(s.threadsJSON), nil
	}
	return nil, fmt.Errorf("%s %v is not scripted", name, args)
}

func (s *startRunner) RunInput(ctx context.Context, dir string, _ []byte, name string, args ...string) ([]byte, error) {
	return s.Run(ctx, dir, name, args...)
}

func TestStartFetchesAndPersistsExistingThreads(t *testing.T) {
	root := t.TempDir()
	runner := &startRunner{
		root: root,
		threadsJSON: `{"data":{"repository":{"pullRequest":{"reviewThreads":{
			"pageInfo":{"hasNextPage":false,"endCursor":""},
			"nodes":[{"id":"t1","path":"a.go","line":2,"diffSide":"RIGHT","isResolved":false,"isOutdated":false,
				"comments":{"nodes":[{"author":{"login":"ana"},"body":"Initial note","createdAt":"2026-04-01T10:00:00Z"}]}}]
		}}}}}`,
	}
	runStart := func() {
		var out bytes.Buffer
		app := &cli.App{
			Run:    runner,
			Getenv: func(k string) string { return map[string]string{"XDG_CONFIG_HOME": t.TempDir()}[k] },
			Dir:    root, Self: "/usr/local/bin/prguide",
			Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			IsTerminal: func() bool { return false },
		}
		cmd := app.Command()
		cmd.SetArgs([]string{"start", "9", "--no-launch"})
		require.NoError(t, cmd.ExecuteContext(context.Background()), out.String())
	}

	runStart()
	store := review.Store{Dir: filepath.Join(root, ".prguide", "reviews", "9")}
	saved, err := store.Load()
	require.NoError(t, err)
	require.Equal(t, []review.Thread{{
		ID: "t1", Path: "a.go", Line: 2, Side: diff.New,
		Comments: []review.ThreadComment{{Author: "ana", Body: "Initial note", CreatedAt: "2026-04-01T10:00:00Z"}},
	}}, saved.PR.Threads)

	// Resuming refreshes existing threads on the saved review.
	runner.threadsJSON = `{"data":{"repository":{"pullRequest":{"reviewThreads":{
		"pageInfo":{"hasNextPage":false,"endCursor":""},
		"nodes":[{"id":"t1","path":"a.go","line":2,"diffSide":"RIGHT","isResolved":true,"isOutdated":false,
			"comments":{"nodes":[
				{"author":{"login":"ana"},"body":"Initial note","createdAt":"2026-04-01T10:00:00Z"},
				{"author":{"login":"sam"},"body":"Answered.","createdAt":"2026-04-01T10:10:00Z"}
			]}}]
	}}}}}`
	runStart()
	saved, err = store.Load()
	require.NoError(t, err)
	require.Len(t, saved.PR.Threads, 1)
	require.True(t, saved.PR.Threads[0].Resolved)
	require.Len(t, saved.PR.Threads[0].Comments, 2)
}

func TestShowNavigatesTheViewerToALine(t *testing.T) {
	t.Run("new and old sides", func(t *testing.T) {
		h := newHarness(t)
		h.must(plan, "plan", "set")

		require.Equal(t, "Showing a.go:2.\n", h.must("", "show", "a.go:2"))
		require.Equal(t, "Showing a.go:1 (old).\n", h.must("", "show", "a.go:1", "--side", "old"))
		require.Equal(t, "Showing a.go:99.\n", h.must("", "show", "a.go:99"))
		require.Equal(t, []navigation{
			{path: "a.go", side: diff.New, line: 2},
			{path: "a.go", side: diff.Old, line: 1},
			{path: "a.go", side: diff.New, line: 99},
		}, h.viewer.navigated)
	})

	t.Run("invalid arguments", func(t *testing.T) {
		cases := []struct {
			name string
			args []string
			want string
		}{
			{"missing line", []string{"show", "a.go"}, "is not path:line"},
			{"empty path", []string{"show", ":2"}, "is not path:line"},
			{"empty line", []string{"show", "a.go:"}, "is not path:line"},
			{"zero line", []string{"show", "a.go:0"}, "is not path:line"},
			{"negative line", []string{"show", "a.go:-1"}, "is not path:line"},
			{"non-numeric line", []string{"show", "a.go:two"}, "is not path:line"},
			{"bad side", []string{"show", "a.go:2", "--side", "middle"}, "is not old or new"},
			{"file not in diff", []string{"show", "missing.go:2"}, "missing.go is not in the diff"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				h := newHarness(t)
				_, err := h.run("", tc.args...)
				require.ErrorContains(t, err, tc.want)
				require.Empty(t, h.viewer.navigated)
			})
		}
	})

	t.Run("names the other step when navigation fails across steps", func(t *testing.T) {
		h := newHarness(t)
		h.must(plan, "plan", "set")
		h.must("", "step", "show", "1")
		h.viewer.navigateEr = fmt.Errorf("outside scope")

		_, err := h.run("", "show", "b.go:6")
		require.ErrorContains(t, err, "outside scope")
		require.ErrorContains(t, err, "that line is in step 2; move there with `prguide step show 2`")
	})
}

type rexRunner struct {
	layerState string
	calls      [][]string
}

func (r *rexRunner) Run(_ context.Context, _, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	if name == "rex" && len(args) >= 5 && args[0] == "api" && args[4] == "session.view" {
		return fmt.Appendf(nil, `{"windows":[{"layers":[{"layer_id":"layer-1","state":%q}]}]}`, r.layerState), nil
	}
	return nil, nil
}

func (r *rexRunner) RunInput(ctx context.Context, dir string, _ []byte, name string, args ...string) ([]byte, error) {
	return r.Run(ctx, dir, name, args...)
}

func TestChatFocusesAndPrefillsTheGuide(t *testing.T) {
	runChat := func(t *testing.T, panesJSON, layerState string, args ...string) ([][]string, error) {
		t.Helper()
		h := newHarness(t)
		if panesJSON != "" {
			require.NoError(t, os.WriteFile(filepath.Join(h.dir, "panes.json"), []byte(panesJSON), 0o644))
		}
		rr := &rexRunner{layerState: layerState}
		var out bytes.Buffer
		app := &cli.App{
			Run:       rr,
			Getenv:    func(k string) string { return h.env[k] },
			Dir:       h.dir,
			Stdin:     strings.NewReader(""),
			Stdout:    &out,
			Stderr:    &out,
			NewViewer: func(string) cli.Viewer { return h.viewer },
		}
		cmd := app.Command()
		cmd.SetArgs(append([]string{"chat"}, args...))
		err := cmd.ExecuteContext(context.Background())
		return rr.calls, err
	}

	const floatingPanes = `{"viewer":"v-1","guide":"g-1","guideLayer":"layer-1"}`
	t.Run("mobile guide keeps its width when reopened", func(t *testing.T) {
		calls, err := runChat(t, `{"viewer":"v-1","guide":"g-1","guideLayer":"layer-1","mobile":true}`, "minimized", "show")
		require.NoError(t, err)
		require.JSONEq(t, `{"layer_id":"layer-1","bounds":[0,0.25,1,0.75]}`, calls[0][6])
	})
	const splitPanes = `{"viewer":"v-1","guide":"g-1"}`

	t.Run("floating draft handoff shows layer and types without Return", func(t *testing.T) {
		calls, err := runChat(t, floatingPanes, "minimized", "show", "--draft", "--file", "a.go", "--line", "2")
		require.NoError(t, err)
		require.Len(t, calls, 3)
		require.Equal(t, []string{"rex", "api", "call", "-s", "v-1", "session.resize_layer"}, calls[0][:6])
		require.Equal(t, []string{"rex", "api", "call", "-s", "v-1", "session.set_layer_state", `{"focus":true,"layer_id":"layer-1","state":"normal"}`}, calls[1])
		require.Equal(t, []string{"rex", "send", "-b", "g-1", "--", "Draft a comment on a.go:2: "}, calls[2])
	})

	t.Run("floating draft handoff on old side", func(t *testing.T) {
		calls, err := runChat(t, floatingPanes, "normal", "show", "--draft", "--file", "a.go", "--line", "1", "--side", "old")
		require.NoError(t, err)
		require.Equal(t, []string{"rex", "send", "-b", "g-1", "--", "Draft a comment on a.go:1 (old): "}, calls[len(calls)-1])
	})

	t.Run("floating ask handoff with file and line or file only", func(t *testing.T) {
		calls, err := runChat(t, floatingPanes, "minimized", "show", "--file", "a.go", "--line", "2")
		require.NoError(t, err)
		require.Equal(t, []string{"rex", "send", "-b", "g-1", "--", "a.go:2: "}, calls[len(calls)-1])

		calls, err = runChat(t, floatingPanes, "minimized", "show", "--file", "a.go")
		require.NoError(t, err)
		require.Equal(t, []string{"rex", "send", "-b", "g-1", "--", "a.go: "}, calls[len(calls)-1])
	})

	t.Run("floating toggle dismisses cleanly without typing", func(t *testing.T) {
		calls, err := runChat(t, floatingPanes, "normal")
		require.NoError(t, err)
		require.Equal(t, [][]string{
			{"rex", "api", "call", "-s", "v-1", "session.view", "{}"},
			{"rex", "api", "call", "-s", "v-1", "session.set_layer_state", `{"layer_id":"layer-1","state":"minimized"}`},
		}, calls)
	})

	t.Run("split layout focuses guide and types without Return", func(t *testing.T) {
		calls, err := runChat(t, splitPanes, "", "show", "--draft", "--file", "b.go", "--line", "6")
		require.NoError(t, err)
		require.Equal(t, [][]string{
			{"rex", "focus", "-s", "g-1", "g-1"},
			{"rex", "send", "-b", "g-1", "--", "Draft a comment on b.go:6: "},
		}, calls)

		calls, err = runChat(t, splitPanes, "")
		require.NoError(t, err)
		require.Equal(t, [][]string{{"rex", "focus", "-s", "g-1", "g-1"}}, calls)
	})

	t.Run("errors", func(t *testing.T) {
		cases := []struct {
			name  string
			panes string
			args  []string
			want  string
		}{
			{"no guide pane", `{"viewer":"v-1"}`, nil, "this review has no guide pane"},
			{"hide split guide", splitPanes, []string{"hide"}, "not in a floating pane"},
			{"hide with prefill", floatingPanes, []string{"hide", "--file", "a.go"}, "cannot pre-fill a prompt while hiding"},
			{"draft without line", floatingPanes, []string{"--draft", "--file", "a.go"}, "--draft needs --file and --line"},
			{"line without file", floatingPanes, []string{"--line", "2"}, "--line needs --file"},
			{"non-positive line", floatingPanes, []string{"--file", "a.go", "--line", "0"}, "--line must be positive"},
			{"side without line", floatingPanes, []string{"--file", "a.go", "--side", "old"}, "--side needs --line"},
			{"bad action", floatingPanes, []string{"toggle"}, `"toggle" is not show or hide`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := runChat(t, tc.panes, "minimized", tc.args...)
				require.ErrorContains(t, err, tc.want)
			})
		}
	})
}

func TestContextPrintsCommitHeadlinesOldestFirst(t *testing.T) {
	h := newHarness(t)
	require.NotContains(t, h.must("", "context"), "## Commits")

	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.PR.Commits = []string{"refactor: prepare a", "feat: add two"}
		return nil
	})
	require.NoError(t, err)

	out := h.must("", "context")
	require.Contains(t, out, "## Commits\n\n1. refactor: prepare a\n2. feat: add two\n")
}

func TestPlanSupportsStructuredStepContext(t *testing.T) {
	h := newHarness(t)
	enriched := `{"overview":"Adds two and six.","steps":[
		{"title":"Two","description":"d","context":[{"label":"Called from","text":"cmd/main.go"}],"changes":[{"path":"a.go"}]},
		{"title":"Six","description":"d","changes":[{"path":"b.go"}]}]}`
	h.must(enriched, "plan", "set")

	require.Contains(t, h.must("", "step", "show", "1"), "Called from: cmd/main.go\n")
	require.Contains(t, h.must("", "plan", "show"), "Called from: cmd/main.go\n")
	require.Empty(t, h.review().Steps[1].Context)
}

func TestContextPrintsOnlyTheCurrentPhaseIdempotently(t *testing.T) {
	h := newHarness(t)

	// Planning
	first := h.must("", "context")
	require.Equal(t, first, h.must("", "context"))
	require.Contains(t, first, "## Plan the walkthrough")
	require.NotContains(t, first, "## Look for concerns")
	require.NotContains(t, first, "## Draft the review comments")
	require.Equal(t, review.Planning, h.review().Phase)

	// Reviewing (single-agent)
	h.must(plan, "plan", "set")
	first = h.must("", "context")
	require.Equal(t, first, h.must("", "context"))
	require.Contains(t, first, "Phase: reviewing")
	require.Contains(t, first, "## Look for concerns")
	require.NotContains(t, first, "## Plan the walkthrough")
	require.NotContains(t, first, "## Draft the review comments")
	require.Equal(t, review.Reviewing, h.review().Phase)

	// Drafting
	h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--note", "check two")
	h.must(`{"a.go":["k1"],"b.go":"clean"}`, "concern", "done")
	first = h.must("", "context")
	require.Equal(t, first, h.must("", "context"))
	require.Contains(t, first, "Phase: drafting")
	require.Contains(t, first, "check two")
	require.Contains(t, first, "Could this be simpler?")
	require.Contains(t, first, "## Draft the review comments")
	require.NotContains(t, first, "## Look for concerns")
	require.NotContains(t, first, "## Walkthrough")
	require.Equal(t, review.Drafting, h.review().Phase)

	// Walkthrough
	h.must("keep this short", "comment", "add", "--file", "a.go", "--line", "2")
	h.must("hold back", "comment", "add", "--file", "b.go", "--line", "6")
	h.must("", "comment", "done")
	first = h.must("", "context")
	require.Equal(t, first, h.must("", "context"))
	require.Contains(t, first, "Phase: walkthrough")
	require.Contains(t, first, "## Walkthrough")
	require.NotContains(t, first, "## Draft the review comments")
	require.Equal(t, review.Walkthrough, h.review().Phase)

	// WrapUp
	h.must("", "comment", "approve", "c2")
	h.must("", "wrapup", "--quiet")
	first = h.must("", "context")
	require.Equal(t, first, h.must("", "context"))
	require.Contains(t, first, "Phase: wrapup")
	require.Contains(t, first, "keep this short")
	require.NotContains(t, first, "hold back")
	require.Contains(t, first, "Could this be simpler?")
	require.Contains(t, first, "## Write the summary")
	require.NotContains(t, first, "## Walkthrough")
	require.Equal(t, review.WrapUp, h.review().Phase)

	// Submitted
	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.Phase, r.Event, r.ReviewURL = review.Submitted, "approve", "https://example.test/review/1"
		return nil
	})
	require.NoError(t, err)
	first = h.must("", "context")
	require.Equal(t, first, h.must("", "context"))
	require.Contains(t, first, "already submitted (approve): https://example.test/review/1")
	require.NotContains(t, first, "## Write the summary")
}

func TestReviewerCanFinishBeforeThePlanIsSaved(t *testing.T) {
	h := newHarness(t)
	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.Reviewer.Harness = "codex"
		return nil
	})
	require.NoError(t, err)

	h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--note", "early finding")
	h.must(`{"a.go":["k1"],"b.go":"clean"}`, "concern", "done")
	require.Equal(t, review.Planning, h.review().Phase)
	require.True(t, h.review().Reviewer.Done)
	require.Contains(t, h.must("", "context", "--role", "reviewer"), "already finished filing concerns")

	out := h.must(plan, "plan", "set")
	require.Equal(t, review.Reviewing, h.review().Phase)
	require.Contains(t, out, "codex has finished reviewing the code")
	require.Contains(t, out, "prguide concern list --wait")
	require.NotContains(t, out, "## Draft the review comments")

	out = h.must("", "concern", "list", "--wait")
	require.Equal(t, review.Drafting, h.review().Phase)
	require.Contains(t, out, "early finding")
	require.Contains(t, out, "## Draft the review comments")
}

func TestDraftingVoiceInlineAndFallback(t *testing.T) {
	t.Run("prints user voice description and cached sample", func(t *testing.T) {
		h := newHarness(t)
		userVoice := filepath.Join(h.env["XDG_CONFIG_HOME"], "prguide", "voice.md")
		require.NoError(t, os.MkdirAll(filepath.Dir(userVoice), 0o755))
		require.NoError(t, os.WriteFile(userVoice, []byte("Short and direct."), 0o644))

		h.must(plan, "plan", "set")
		out := h.must(allClean, "concern", "done")
		require.Contains(t, out, "How they describe their own review style:\n\nShort and direct.")
		require.Contains(t, out, "Could this be simpler?")
	})

	t.Run("collects and caches voice when missing", func(t *testing.T) {
		h := newHarness(t)
		voicePath := filepath.Join(filepath.Dir(filepath.Dir(h.dir)), "voice.md")
		require.NoError(t, os.Remove(voicePath))
		h.must(plan, "plan", "set")

		var out bytes.Buffer
		app := &cli.App{
			Run:    voiceScripted{},
			Getenv: func(k string) string { return h.env[k] },
			Dir:    h.dir,
			Stdin:  strings.NewReader(allClean),
			Stdout: &out,
			Stderr: &out,
			NewViewer: func(string) cli.Viewer {
				return h.viewer
			},
		}
		cmd := app.Command()
		cmd.SetArgs([]string{"concern", "done"})
		require.NoError(t, cmd.ExecuteContext(context.Background()), out.String())
		require.Contains(t, out.String(), "Nice catch, let's simplify.")
		require.Contains(t, out.String(), "## Draft the review comments")

		cached, err := os.ReadFile(voicePath)
		require.NoError(t, err)
		require.Contains(t, string(cached), "Nice catch, let's simplify.")
	})

	t.Run("offline voice failure does not block entering drafting", func(t *testing.T) {
		h := newHarness(t)
		require.NoError(t, os.Remove(filepath.Join(filepath.Dir(filepath.Dir(h.dir)), "voice.md")))
		userVoice := filepath.Join(h.env["XDG_CONFIG_HOME"], "prguide", "voice.md")
		require.NoError(t, os.MkdirAll(filepath.Dir(userVoice), 0o755))
		require.NoError(t, os.WriteFile(userVoice, []byte("Short and direct."), 0o644))
		h.offline = true

		h.must(plan, "plan", "set")
		out := h.must(allClean, "concern", "done")
		require.Equal(t, review.Drafting, h.review().Phase)
		require.Contains(t, out, "Short and direct.")
		require.NotContains(t, out, "No posted review comments were found")
		require.Contains(t, out, "## Draft the review comments")
	})
}

type voiceScripted struct{}

func (voiceScripted) Run(_ context.Context, _, name string, args ...string) ([]byte, error) {
	if name == "gh" && len(args) >= 2 && args[0] == "api" {
		switch {
		case args[1] == "user":
			return []byte("sam\n"), nil
		case strings.HasPrefix(args[1], "search/issues?"):
			return []byte(`{"items":[{"pull_request":{"url":"https://api.github.com/repos/acme/widgets/pulls/1"}}]}`), nil
		case strings.Contains(args[1], "/comments"):
			return []byte(`[{"body":"Nice catch, let's simplify.","user":{"login":"sam"}}]`), nil
		}
	}
	return nil, fmt.Errorf("%s %v is not scripted", name, args)
}

func (s voiceScripted) RunInput(ctx context.Context, dir string, _ []byte, name string, args ...string) ([]byte, error) {
	return s.Run(ctx, dir, name, args...)
}

func TestWrapUpPrintsOnlyApprovedCommentsInline(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	h.must(allClean, "concern", "done")
	h.must("approved text", "comment", "add", "--file", "a.go", "--line", "2")
	h.must("pending text", "comment", "add", "--file", "b.go", "--line", "6")
	h.must("", "comment", "done")
	h.must("", "comment", "approve", "c1")

	out := h.must("", "wrapup")
	require.Contains(t, out, "1 comments approved to post, 1 pending.")
	require.Contains(t, out, "approved text")
	require.NotContains(t, out, "pending text")
}

func TestConcernDoneRequiresCoverageManifest(t *testing.T) {
	t.Run("refuses missing, malformed, and incomplete manifests", func(t *testing.T) {
		h := newHarness(t)
		h.must(plan, "plan", "set")
		h.must("", "concern", "add", "--file", "b.go", "--line", "6", "--severity", "medium", "--note", "six is unchecked")

		cases := []struct {
			name    string
			stdin   string
			args    []string
			tty     bool
			wantErr string
		}{
			{"empty stdin", "", []string{"concern", "done"}, false, "no coverage manifest given"},
			{"tty without file", "", []string{"concern", "done"}, true, "no coverage manifest given"},
			{"invalid json", "{nope", []string{"concern", "done"}, false, "not the JSON prguide expects"},
			{"null json", "null", []string{"concern", "done"}, false, "must be a JSON object"},
			{"missing changed file", `{"b.go":["k1"]}`, []string{"concern", "done"}, false, "missing changed file: a.go"},
			{"filed concern omitted", `{"a.go":"clean","b.go":"clean"}`, []string{"concern", "done"}, false, "b.go has filed concerns not listed in coverage: k1"},
			{"unknown file", `{"a.go":"clean","b.go":["k1"],"c.go":"clean"}`, []string{"concern", "done"}, false, "c.go is not in the diff"},
			{"both flag and arg", "", []string{"concern", "done", "--file", "a.json", "b.json"}, false, "either --file or a file argument, not both"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				h.tty = tc.tty
				_, err := h.run(tc.stdin, tc.args...)
				require.ErrorContains(t, err, tc.wantErr)
				require.Equal(t, review.Reviewing, h.review().Phase)
			})
		}
	})

	t.Run("accepts manifest via --file and positional arg", func(t *testing.T) {
		for _, mode := range []string{"flag", "arg"} {
			t.Run(mode, func(t *testing.T) {
				h := newHarness(t)
				h.must(plan, "plan", "set")
				manifestPath := filepath.Join(t.TempDir(), "coverage.json")
				require.NoError(t, os.WriteFile(manifestPath, []byte(allClean), 0o644))

				var args []string
				if mode == "flag" {
					args = []string{"concern", "done", "--file", manifestPath}
				} else {
					args = []string{"concern", "done", manifestPath}
				}
				out := h.must("", args...)
				require.Equal(t, review.Drafting, h.review().Phase)
				require.Contains(t, out, "## Draft the review comments")
			})
		}
	})

	t.Run("single-agent concern list --wait does not bypass concern done", func(t *testing.T) {
		h := newHarness(t)
		h.must(plan, "plan", "set")
		h.must("", "concern", "list", "--wait")
		require.Equal(t, review.Reviewing, h.review().Phase)
	})

	t.Run("separate reviewer must cover every changed file before done", func(t *testing.T) {
		h := newHarness(t)
		_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
			r.Reviewer.Harness = "codex"
			return nil
		})
		require.NoError(t, err)

		_, err = h.run(`{"a.go":"clean"}`, "concern", "done")
		require.ErrorContains(t, err, "missing changed file: b.go")
		require.False(t, h.review().Reviewer.Done)

		h.must(allClean, "concern", "done")
		require.True(t, h.review().Reviewer.Done)
	})
}

func TestConcernAddEnforcesLensesAndDepth(t *testing.T) {
	h := newHarness(t)
	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.Lenses = []string{"bugs"}
		r.Depth = "quick"
		return nil
	})
	require.NoError(t, err)
	h.must(plan, "plan", "set")

	_, err = h.run("", "concern", "add", "--file", "a.go", "--line", "2", "--severity", "low", "--note", "nit")
	require.ErrorContains(t, err, "quick depth does not accept low-severity concerns")

	_, err = h.run("", "concern", "add", "--file", "a.go", "--line", "2", "--kind", "design", "--severity", "medium", "--note", "rename")
	require.ErrorContains(t, err, "design concerns are outside this review's lenses (bugs)")

	_, err = h.run("", "concern", "add", "--file", "a.go", "--line", "2", "--kind", "design", "--severity", "medium", "--blocking", "--note", "rename")
	require.ErrorContains(t, err, "--blocking is only for high-severity merge blockers")

	out := h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--kind", "design", "--severity", "high", "--blocking", "--note", "breaks public contract")
	require.Contains(t, out, "[design, high, blocking]")
	require.Len(t, h.review().Concerns, 1)
	require.True(t, h.review().Concerns[0].Blocking)
}

func TestDraftingAccountingAndConcernDismiss(t *testing.T) {
	h := newHarness(t)
	h.must(plan, "plan", "set")
	h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--severity", "high", "--note", "two can panic")
	h.must("", "concern", "add", "--file", "b.go", "--line", "6", "--severity", "medium", "--note", "six may wrap")
	h.must("", "concern", "add", "--file", "b.go", "--line", "6", "--severity", "medium", "--note", "check rollout config")
	h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--severity", "low", "--note", "minor naming")
	h.must(`{"a.go":["k1","k4"],"b.go":["k2","k3"]}`, "concern", "done")

	// All three high/medium concerns block comment done; low concern k4 does not.
	_, err := h.run("", "comment", "done")
	require.ErrorContains(t, err, "k1")
	require.ErrorContains(t, err, "k2")
	require.ErrorContains(t, err, "k3")
	require.NotContains(t, err.Error(), "k4")
	require.Equal(t, review.Drafting, h.review().Phase)

	// Link k1 with --from; verify ConcernID is saved.
	h.must("guard against nil here", "comment", "add", "--from", "k1")
	require.Equal(t, "k1", h.review().Comments[0].ConcernID)

	// Dismiss k2 without keeping it: hidden from viewer and step output, visible in concern list.
	h.must("", "step", "show", "2")
	require.ElementsMatch(t, []string{"six may wrap", "check rollout config"}, h.viewer.bodies())

	_, err = h.run("", "concern", "dismiss", "k2", "--reason", "")
	require.ErrorContains(t, err, "give a reason")

	out := h.must("", "concern", "dismiss", "k2", "--reason", "guarded by caller")
	require.Contains(t, out, "Dismissed k2 (guarded by caller)")
	require.Equal(t, []string{"check rollout config"}, h.viewer.bodies(), "dismissed concern leaves the viewer")
	stepOut := h.must("", "step", "show", "2")
	require.NotContains(t, stepOut, "six may wrap")
	require.Contains(t, stepOut, "check rollout config")
	listOut := h.must("", "concern", "list")
	require.Contains(t, listOut, "k2 [bug, medium, dismissed]")
	require.Contains(t, listOut, "(reason: guarded by caller)")

	// k3 is still unaddressed.
	_, err = h.run("", "comment", "done")
	require.ErrorContains(t, err, "k3")
	require.NotContains(t, err.Error(), "k1")
	require.NotContains(t, err.Error(), "k2")

	// Keep k3 as an inline note without drafting a comment.
	out = h.must("", "concern", "dismiss", "k3", "--keep", "--reason", "heads-up for reviewer only")
	require.Contains(t, out, "Kept k3 as a note (heads-up for reviewer only)")
	require.Equal(t, []string{"check rollout config"}, h.viewer.bodies(), "kept concern stays visible in the viewer")

	// Every high and medium concern is now accounted for; k4 (low) does not block.
	out = h.must("", "comment", "done")
	require.Equal(t, review.Walkthrough, h.review().Phase)
	require.Contains(t, out, "## Walkthrough")
}

func TestVerificationPhaseSubagentFlow(t *testing.T) {
	h := newHarness(t)
	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.Depth = "deep"
		return nil
	})
	require.NoError(t, err)

	h.must(plan, "plan", "set")
	h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--severity", "high", "--note", "two overflows counter")
	h.must("", "concern", "add", "--file", "b.go", "--line", "6", "--severity", "medium", "--note", "six is unchecked")
	h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--kind", "design", "--severity", "high", "--note", "consider renaming two")

	out := h.must(`{"a.go":["k1","k3"],"b.go":["k2"]}`, "concern", "done")
	require.Equal(t, review.Verifying, h.review().Phase)
	require.Contains(t, out, "Recorded 3 concerns (2 to verify).")
	require.Contains(t, out, "Run prguide concern verify k1 and do what it says.")
	require.Contains(t, out, "Run prguide concern verify k2 and do what it says.")
	require.NotContains(t, out, "verify k3")
	require.NotContains(t, out, "## Draft the review comments")

	// context is idempotent in verifying.
	firstCtx := h.must("", "context")
	require.Equal(t, firstCtx, h.must("", "context"))
	require.Contains(t, firstCtx, "Phase: verifying")
	require.Contains(t, firstCtx, "Run prguide concern verify k1 and do what it says.")
	require.NotContains(t, firstCtx, "## Draft the review comments")

	// status reports verification progress.
	statusOut := h.must("", "status")
	require.Contains(t, statusOut, "phase: verifying")
	require.Contains(t, statusOut, "verification: 0/2 settled (0 confirmed, 0 refuted)")

	// comment done is blocked until all candidates are settled.
	_, err = h.run("", "comment", "done")
	require.ErrorContains(t, err, "verify candidate concerns first (0 of 2 settled)")

	// concern verify prints only the anchor, diff hunk and claim, without overview or other concerns.
	verifyOut := h.must("", "concern", "verify", "k1")
	require.Contains(t, verifyOut, "Verify concern k1")
	require.Contains(t, verifyOut, "File: `a.go`")
	require.Contains(t, verifyOut, "Line: 2 (new side)")
	require.Contains(t, verifyOut, "two overflows counter")
	require.Contains(t, verifyOut, "@@ -1,2 +1,3 @@")
	require.Contains(t, verifyOut, "+two")
	require.NotContains(t, verifyOut, "Adds two and six.")
	require.NotContains(t, verifyOut, "six is unchecked")
	require.NotContains(t, verifyOut, "consider renaming two")

	// Confirm k1: still verifying with 1 of 2 settled.
	v1 := h.must("", "concern", "verdict", "k1", "--confirmed", "--evidence", "Checked caller at a.go:1; no bounds check.")
	require.Contains(t, v1, "1 of 2 verified")
	require.Equal(t, review.Verifying, h.review().Phase)
	ctxAfterOne := h.must("", "context")
	require.NotContains(t, ctxAfterOne, "verify k1")
	require.Contains(t, ctxAfterOne, "verify k2")

	// Open step 2 so k2 is shown in the viewer, then refute k2 and confirm its note disappears.
	h.must("", "step", "show", "2")
	require.Equal(t, []string{"six is unchecked"}, h.viewer.bodies())

	v2 := h.must("", "concern", "verdict", "k2", "--refuted", "--evidence", "Caller validates six before b.go:6.")
	require.Contains(t, v2, "All 2 candidate concerns verified; the review is now in drafting.")
	require.Equal(t, review.Drafting, h.review().Phase)
	require.Empty(t, h.viewer.bodies(), "refuted concern note must be removed from the viewer")

	// Refuted concern is preserved in review.json with evidence.
	saved := h.review()
	k2, err := saved.Concern("k2")
	require.NoError(t, err)
	require.True(t, k2.Refuted())
	require.Equal(t, "Caller validates six before b.go:6.", k2.Verification.Evidence)

	// Drafting context shows confirmed k1 (with evidence) and design k3, but hides refuted k2.
	draftCtx := h.must("", "context")
	require.Contains(t, draftCtx, "Phase: drafting")
	require.Contains(t, draftCtx, "two overflows counter")
	require.Contains(t, draftCtx, "Checked caller at a.go:1; no bounds check.")
	require.Contains(t, draftCtx, "consider renaming two")
	require.NotContains(t, draftCtx, "six is unchecked")
	require.Contains(t, draftCtx, "## Draft the review comments")

	// concern list hides refuted by default; --all includes it.
	listOut := h.must("", "concern", "list")
	require.Contains(t, listOut, "k1")
	require.NotContains(t, listOut, "k2")
	listAllOut := h.must("", "concern", "list", "--all")
	require.Contains(t, listAllOut, "k2 [bug, medium, refuted]")
	require.Contains(t, listAllOut, "Caller validates six before b.go:6.")

	// Drafting a comment from a refuted concern is refused.
	_, err = h.run("body", "comment", "add", "--from", "k2")
	require.ErrorContains(t, err, "was refuted")

	// Account for active high concerns k1 and k3; refuted k2 does not block drafting.
	h.must("guard the counter overflow here", "comment", "add", "--from", "k1")
	h.must("", "concern", "dismiss", "k3", "--reason", "name matches surrounding package")

	// Drafting can now complete into walkthrough.
	h.must("", "comment", "done")
	require.Equal(t, review.Walkthrough, h.review().Phase)
}

func TestVerificationPhaseTwoAgentMode(t *testing.T) {
	h := newHarness(t)
	_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
		r.Reviewer.Harness = "codex"
		r.Depth = "deep"
		return nil
	})
	require.NoError(t, err)

	h.must(plan, "plan", "set")
	h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--severity", "high", "--note", "two is wrong")
	h.must(`{"a.go":["k1"],"b.go":"clean"}`, "concern", "done")
	require.True(t, h.review().Reviewer.Done)
	require.Equal(t, review.Reviewing, h.review().Phase)

	waitOut := h.must("", "concern", "list", "--wait")
	require.Equal(t, review.Verifying, h.review().Phase)
	require.Contains(t, waitOut, "Run prguide concern verify k1 and do what it says.")

	h.must("", "concern", "verdict", "k1", "--confirmed", "--evidence", "Verified in a.go.")
	require.Equal(t, review.Drafting, h.review().Phase)
	require.Contains(t, h.must("", "context"), "## Draft the review comments")
}

func TestVerificationPhasePolicy(t *testing.T) {
	cases := []struct {
		name      string
		depth     string
		cfg       string
		kind      string
		severity  string
		wantPhase review.Phase
	}{
		{name: "standard depth skips auto verification", depth: "standard", kind: "bug", severity: "high", wantPhase: review.Drafting},
		{name: "deep depth with verify never skips verification", depth: "deep", cfg: "[review]\nverify = \"never\"\n", kind: "bug", severity: "high", wantPhase: review.Drafting},
		{name: "deep depth with non-matching kind skips verification", depth: "deep", kind: "design", severity: "high", wantPhase: review.Drafting},
		{name: "deep depth with low severity skips verification", depth: "deep", kind: "bug", severity: "low", wantPhase: review.Drafting},
		{name: "quick depth with verify always enters verifying", depth: "quick", cfg: "[review]\nverify = \"always\"\n", kind: "bug", severity: "high", wantPhase: review.Verifying},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			if tc.cfg != "" {
				cfgPath := filepath.Join(filepath.Dir(filepath.Dir(h.dir)), "config.toml")
				require.NoError(t, os.WriteFile(cfgPath, []byte(tc.cfg), 0o644))
			}
			_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
				r.Depth = tc.depth
				return nil
			})
			require.NoError(t, err)

			h.must(plan, "plan", "set")
			h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--kind", tc.kind, "--severity", tc.severity, "--note", "check me")
			h.must(`{"a.go":["k1"],"b.go":"clean"}`, "concern", "done")
			require.Equal(t, tc.wantPhase, h.review().Phase)
		})
	}
}

func TestVerificationHarnessSpawnInScratchWorktree(t *testing.T) {
	h := newHarness(t)
	cfgPath := filepath.Join(filepath.Dir(filepath.Dir(h.dir)), "config.toml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("[roles]\nverifier = \"claude\"\n[review]\nverify = \"always\"\n"), 0o644))

	h.must(plan, "plan", "set")
	h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--severity", "high", "--note", "first bug")
	h.must("", "concern", "add", "--file", "b.go", "--line", "6", "--severity", "medium", "--note", "second bug")

	doneOut := h.must(`{"a.go":["k1"],"b.go":["k2"]}`, "concern", "done")
	require.Equal(t, review.Verifying, h.review().Phase)
	require.Contains(t, doneOut, "prguide concern verify --all")

	var ran []string
	h.ran = &ran
	var spawnedDirs []string
	h.runWithEnv = func(_ context.Context, dir string, env map[string]string, argv []string) ([]byte, error) {
		spawnedDirs = append(spawnedDirs, dir)
		require.Contains(t, dir, filepath.Join(h.dir, "verify"))
		require.NotEqual(t, filepath.Join(h.dir, "worktree"), dir)
		require.Equal(t, h.dir, env["PRGUIDE_REVIEW"])
		require.Equal(t, "1", env["PRGUIDE_AGENT"])
		require.Equal(t, "claude", env["PRGUIDE_VERIFIER"])
		require.Equal(t, []string{"claude", "-p", "--allowedTools", "Bash(prguide:*)", "--"}, argv[:5])
		promptText := argv[5]
		require.Contains(t, promptText, dir)
		require.NotContains(t, promptText, filepath.Join(h.dir, "worktree"))

		if strings.Contains(promptText, "Verify concern k1") {
			_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
				_, err := r.RecordVerdict("k1", review.VerdictConfirmed, "Confirmed in scratch.", env["PRGUIDE_VERIFIER"])
				return err
			})
			return nil, err
		}
		_, err := review.Store{Dir: h.dir}.Update(func(r *review.Review) error {
			_, err := r.RecordVerdict("k2", review.VerdictRefuted, "Refuted in scratch.", env["PRGUIDE_VERIFIER"])
			return err
		})
		return nil, err
	}

	out := h.must("", "concern", "verify", "--all")
	require.Equal(t, review.Drafting, h.review().Phase)
	require.Len(t, spawnedDirs, 2)
	require.Contains(t, out, "Verified k1 (confirmed)")
	require.Contains(t, out, "Verified k2 (refuted)")
	require.Contains(t, out, "## Draft the review comments")
	require.Contains(t, out, "first bug")
	require.NotContains(t, out, "second bug")

	// Verify scratch worktrees were both added and removed cleanly.
	adds, removes := 0, 0
	for _, cmd := range ran {
		if strings.HasPrefix(cmd, "git worktree add --quiet --detach ") {
			adds++
		}
		if strings.HasPrefix(cmd, "git worktree remove --force ") {
			removes++
		}
	}
	require.Equal(t, 2, adds)
	require.Equal(t, 2, removes)
}

func TestVerificationErrors(t *testing.T) {
	t.Run("verdict flag validation", func(t *testing.T) {
		h := newHarness(t)
		h.must(plan, "plan", "set")
		h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--note", "bug")

		_, err := h.run("", "concern", "verdict", "k1", "--evidence", "e")
		require.ErrorContains(t, err, "pass either --confirmed or --refuted")

		_, err = h.run("", "concern", "verdict", "k1", "--confirmed", "--refuted", "--evidence", "e")
		require.ErrorContains(t, err, "pass either --confirmed or --refuted")

		_, err = h.run("", "concern", "verdict", "k1", "--confirmed", "--evidence", "")
		require.ErrorContains(t, err, "needs evidence")
	})

	t.Run("verify --run requires configured verifier or flag", func(t *testing.T) {
		h := newHarness(t)
		h.must(plan, "plan", "set")
		h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--note", "bug")

		_, err := h.run("", "concern", "verify", "k1", "--run")
		require.ErrorContains(t, err, "no verifier configured")
	})

	t.Run("verifier that records no verdict returns an error", func(t *testing.T) {
		h := newHarness(t)
		h.must(plan, "plan", "set")
		h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--note", "bug")
		var ran []string
		h.ran = &ran
		h.runWithEnv = func(context.Context, string, map[string]string, []string) ([]byte, error) {
			return nil, nil
		}

		_, err := h.run("", "concern", "verify", "k1", "--run", "--verifier", "claude")
		require.ErrorContains(t, err, "without recording a verdict for k1")
	})
}

func TestCurrentGuidePage(t *testing.T) {
	h := newHarness(t)
	page := func() string { return h.must("", "plan", "current") }
	require.Contains(t, page(), "Waiting for the plan")
	h.must(plan, "plan", "set")
	overview := page()
	require.Contains(t, overview, "Adds two and six.")
	require.Contains(t, overview, "2. Six")
	h.must("", "step", "show", "next")
	step := page()
	require.Contains(t, step, "Step 1 of 2: Two")
	require.Contains(t, step, "a.go")
	require.NotContains(t, step, "b.go")
	require.Equal(t, 1, h.review().Current)
	h.must("", "concern", "add", "--file", "a.go", "--line", "2", "--severity", "low", "--note", "small issue")
	require.NotContains(t, page(), "small issue")
	require.Contains(t, h.must("", "plan", "show"), "small issue")
	h.must("", "nits", "show")
	require.Contains(t, page(), "small issue")
	h.must("", "nits", "hide")
	require.NotContains(t, page(), "small issue")
	h.env["PRGUIDE_AGENT"] = "1"
	h.must("Consider another test", "comment", "add", "--file", "a.go", "--line", "2")
	delete(h.env, "PRGUIDE_AGENT")
	h.must("", "wrapup", "--quiet")
	h.must("Looks good.", "summary", "set")
	final := page()
	require.Contains(t, final, "Looks good.")
	require.Contains(t, final, "Checks:")
	require.Contains(t, final, "Pending comments (excluded)")
	require.Contains(t, final, "Consider another test")
}
