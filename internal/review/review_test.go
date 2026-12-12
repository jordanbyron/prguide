package review_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/diff"
	"github.com/jordanbyron/prguide/internal/review"
)

const patch = `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1,2 +1,3 @@
 one
+two
 three
@@ -10,2 +11,3 @@
 ten
+eleven
 twelve
diff --git a/b.go b/b.go
--- a/b.go
+++ b/b.go
@@ -5,1 +5,2 @@
 five
+six
`

func files(t *testing.T) []diff.File {
	t.Helper()
	parsed, err := diff.Parse(patch)
	require.NoError(t, err)
	return parsed
}

func step(title string, changes ...review.PlanChange) review.PlanStep {
	return review.PlanStep{Title: title, Description: "why", Changes: changes}
}

func TestSetPlan(t *testing.T) {
	whole := func(path string) review.PlanChange { return review.PlanChange{Path: path} }
	part := func(path string, hunks ...int) review.PlanChange { return review.PlanChange{Path: path, Hunks: hunks} }

	cases := []struct {
		name     string
		plan     review.Plan
		wantErr  string
		wantRest []review.Change
	}{
		{
			name: "every hunk in a step",
			plan: review.Plan{Overview: "o", Steps: []review.PlanStep{step("first", part("a.go", 1)), step("rest", part("a.go", 2), whole("b.go"))}},
		},
		{
			name:     "a hunk left out gets a step of its own",
			plan:     review.Plan{Overview: "o", Steps: []review.PlanStep{step("first", part("a.go", 1)), step("second", whole("b.go"))}},
			wantRest: []review.Change{{Path: "a.go", Additions: 1, Hunks: []review.HunkRef{{Number: 2, Old: [2]int{10, 11}, New: [2]int{11, 13}}}}},
		},
		{
			name:     "a file left out gets a step of its own",
			plan:     review.Plan{Overview: "o", Steps: []review.PlanStep{step("first", part("a.go", 1)), step("second", part("a.go", 2))}},
			wantRest: []review.Change{{Path: "b.go", Additions: 1}},
		},
		{
			name:    "a file the diff does not have",
			plan:    review.Plan{Overview: "o", Steps: []review.PlanStep{step("first", whole("a.go"), whole("b.go"), whole("c.go"))}},
			wantErr: "c.go is not in the diff",
		},
		{
			name:    "a hunk the file does not have",
			plan:    review.Plan{Overview: "o", Steps: []review.PlanStep{step("first", part("a.go", 1, 2, 3), whole("b.go"))}},
			wantErr: "a.go has no hunk 3",
		},
		{
			name:    "no overview",
			plan:    review.Plan{Steps: []review.PlanStep{step("first", whole("a.go"), whole("b.go"))}},
			wantErr: "no overview",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &review.Review{Phase: review.Planning}
			err := r.SetPlan(c.plan, files(t))
			if c.wantErr != "" {
				require.ErrorContains(t, err, c.wantErr)
				require.Equal(t, review.Planning, r.Phase)
				return
			}
			require.NoError(t, err)
			require.Equal(t, review.Reviewing, r.Phase)
			require.Len(t, r.Steps, 2+min(len(c.wantRest), 1))
			if c.wantRest == nil {
				require.Equal(t, [2]int{11, 13}, r.Steps[1].Changes[0].Hunks[0].New)
				require.False(t, r.Steps[1].Leftover)
				return
			}
			require.True(t, r.Steps[2].Leftover)
			require.Equal(t, c.wantRest, r.Steps[2].Changes)
		})
	}
}

func planned(t *testing.T) *review.Review {
	t.Helper()
	r := &review.Review{}
	require.NoError(t, r.SetPlan(review.Plan{Overview: "o", Steps: []review.PlanStep{
		step("first", review.PlanChange{Path: "a.go", Hunks: []int{1}}),
		step("rest", review.PlanChange{Path: "a.go", Hunks: []int{2}}, review.PlanChange{Path: "b.go"}),
	}}, files(t)))
	return r
}

func TestAddComment(t *testing.T) {
	r := planned(t)

	c, err := r.AddComment(review.Comment{Path: "a.go", Line: 12, Body: "why eleven?"}, files(t))
	require.NoError(t, err)
	require.Equal(t, "c1", c.ID)
	require.Equal(t, diff.New, c.Side)
	require.Equal(t, 2, c.Step)
	require.False(t, c.OffDiff)

	off, err := r.AddComment(review.Comment{Path: "a.go", Line: 7, Body: "outside hunks"}, files(t))
	require.NoError(t, err)
	require.True(t, off.OffDiff)
	require.Equal(t, 1, off.Step, "nearest hunk is hunk 1 in step 1")

	span, err := r.AddComment(review.Comment{Path: "a.go", Line: 12, StartLine: 2, Body: "across hunks"}, files(t))
	require.NoError(t, err)
	require.True(t, span.OffDiff)
	require.Equal(t, 2, span.Step)

	inHunk, err := r.AddComment(review.Comment{Path: "a.go", Line: 13, StartLine: 11, Body: "within hunk 2"}, files(t))
	require.NoError(t, err)
	require.False(t, inHunk.OffDiff)

	for _, tc := range []struct {
		name    string
		comment review.Comment
		wantErr string
	}{
		{"empty body", review.Comment{Path: "a.go", Line: 2, Body: "  "}, "no body"},
		{"file not in diff", review.Comment{Path: "missing.go", Line: 2, Body: "x"}, "missing.go is not in the diff"},
		{"non-positive line", review.Comment{Path: "a.go", Line: 0, Body: "x"}, "line 0 must be positive"},
		{"negative start line", review.Comment{Path: "a.go", Line: 2, StartLine: -1, Body: "x"}, "start line -1 must be positive"},
		{"start not before line", review.Comment{Path: "a.go", Line: 2, StartLine: 3, Body: "x"}, "start line 3 is not before line 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := r.AddComment(tc.comment, files(t))
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestOffDiffCommentUsesCurrentStepWhenOnThatFile(t *testing.T) {
	r := planned(t)
	require.NoError(t, r.Go("1"))

	// Line 9 is closer to hunk 2 (lines 11-13) than hunk 1 (lines 1-3),
	// but the person is on step 1 viewing a.go whole.
	c, err := r.AddComment(review.Comment{Path: "a.go", Line: 9, Body: "spotted while expanded", Author: "user"}, files(t))
	require.NoError(t, err)
	require.True(t, c.OffDiff)
	require.True(t, c.Approved)
	require.Equal(t, 1, c.Step)
}

func TestPullRequestCommentOnlyReason(t *testing.T) {
	cases := []struct {
		name       string
		pr         review.PullRequest
		own        bool
		closed     bool
		wantReason string
	}{
		{
			name: "open PR by someone else",
			pr:   review.PullRequest{Author: "sam", Viewer: "jordan", Standing: review.Standing{State: "OPEN"}},
		},
		{
			name: "legacy review without state or viewer",
			pr:   review.PullRequest{Author: "sam"},
		},
		{
			name: "open draft PR by someone else",
			pr:   review.PullRequest{Author: "sam", Viewer: "jordan", Standing: review.Standing{State: "OPEN", IsDraft: true}},
		},
		{
			name:       "own PR matched case-insensitively",
			pr:         review.PullRequest{Author: "Jordan", Viewer: "jordan", Standing: review.Standing{State: "OPEN"}},
			own:        true,
			wantReason: "you opened this pull request",
		},
		{
			name:       "merged PR",
			pr:         review.PullRequest{Author: "sam", Viewer: "jordan", Standing: review.Standing{State: "MERGED"}},
			closed:     true,
			wantReason: "this pull request is already merged",
		},
		{
			name:       "closed PR",
			pr:         review.PullRequest{Author: "sam", Viewer: "jordan", Standing: review.Standing{State: "CLOSED"}},
			closed:     true,
			wantReason: "this pull request is closed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.own, tc.pr.Own())
			require.Equal(t, tc.closed, tc.pr.Closed())
			require.Equal(t, tc.wantReason, tc.pr.CommentOnlyReason())
		})
	}
}

func TestConcernsFiledBeforeThePlanFindTheirStep(t *testing.T) {
	r := &review.Review{}
	k, err := r.AddConcern(review.Concern{Path: "b.go", Line: 6, Note: "unchecked"}, files(t))
	require.NoError(t, err)
	require.Zero(t, k.Step)

	require.NoError(t, r.SetPlan(review.Plan{Overview: "o", Steps: []review.PlanStep{
		step("first", review.PlanChange{Path: "a.go"}),
		step("second", review.PlanChange{Path: "b.go"}),
	}}, files(t)))
	require.Equal(t, 2, r.Concerns[0].Step)
}

func TestGo(t *testing.T) {
	r := planned(t)
	require.NoError(t, r.Go("next"))
	require.NoError(t, r.Go("next"))
	require.Equal(t, 2, r.Current)
	require.ErrorContains(t, r.Go("next"), "last step")
	require.NoError(t, r.Go("1"))
	require.NoError(t, r.Go("prev"))
	require.ErrorContains(t, r.Go("prev"), "already at the overview")
	require.ErrorContains(t, r.Go("sideways"), "not overview, next, prev or a step number")
	require.ErrorContains(t, r.Go("2foo"), "not overview, next, prev or a step number")
	require.ErrorContains(t, r.Go("-1"), "not overview, next, prev or a step number")

	r.Phase = review.WrapUp
	require.NoError(t, r.Go("overview"))
	require.Equal(t, review.Walkthrough, r.Phase)
}

func TestStoreUpdate(t *testing.T) {
	store := review.Store{Dir: t.TempDir()}
	require.False(t, store.Exists())
	require.NoError(t, store.Create(planned(t)))

	_, err := store.Update(func(r *review.Review) error {
		_, err := r.AddComment(review.Comment{Path: "b.go", Line: 6, Body: "hm"}, files(t))
		return err
	})
	require.NoError(t, err)

	_, err = store.Update(func(r *review.Review) error {
		_, err := r.RemoveComment("c9")
		return err
	})
	require.ErrorContains(t, err, "no comment c9")

	saved, err := store.Load()
	require.NoError(t, err)
	require.Len(t, saved.Comments, 1)
}

func TestNitsStayFoldedUntilAskedFor(t *testing.T) {
	r := planned(t)
	nit, err := r.AddConcern(review.Concern{Path: "a.go", Line: 2, Note: "could be shorter", Severity: "low"}, files(t))
	require.NoError(t, err)
	bug, err := r.AddConcern(review.Concern{Path: "a.go", Line: 2, Note: "off by one", Severity: "high"}, files(t))
	require.NoError(t, err)

	require.False(t, r.ShowsConcern(bug), "nothing shows at the overview")
	require.NoError(t, r.Go("1"))
	require.True(t, r.ShowsConcern(bug))
	require.False(t, r.ShowsConcern(nit))

	r.Nits = true
	require.True(t, r.ShowsConcern(nit))
	require.NoError(t, r.Go("2"))
	require.False(t, r.Nits, "each step opens folded")
}

func TestApprovalSaysWhoApprovedAndWhetherItCanMerge(t *testing.T) {
	for name, tc := range map[string]struct {
		standing review.Standing
		approval string
		ready    bool
	}{
		"no one":         {review.Standing{Mergeable: true}, "", false},
		"approved":       {review.Standing{ApprovedBy: []string{"ana", "bo"}}, "Already approved by ana, bo.", false},
		"ready to merge": {review.Standing{ApprovedBy: []string{"ana"}, Mergeable: true}, "Already approved by ana and ready to merge.", true},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.approval, tc.standing.Approval())
			require.Equal(t, tc.ready, tc.standing.ReadyToMerge())
		})
	}
}

func TestThreadInline(t *testing.T) {
	comment := []review.ThreadComment{{Author: "ana", Body: "why?"}}
	cases := []struct {
		name   string
		thread review.Thread
		want   bool
	}{
		{"active", review.Thread{Path: "a.go", Line: 2, Side: diff.New, Comments: comment}, true},
		{"outdated", review.Thread{Path: "a.go", Line: 2, Side: diff.New, Outdated: true, Comments: comment}, false},
		{"resolved", review.Thread{Path: "a.go", Line: 2, Side: diff.New, Resolved: true, Comments: comment}, false},
		{"unanchored", review.Thread{Path: "a.go", Side: diff.New, Comments: comment}, false},
		{"empty", review.Thread{Path: "a.go", Line: 2, Side: diff.New}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, tc.thread.Inline())
		})
	}
}

func TestStepContextAndChangeMetadata(t *testing.T) {
	const testPatch = `diff --git a/a.go b/a.go
--- a/a.go
+++ b/a.go
@@ -1,2 +1,3 @@
 one
+two
 three
@@ -10,2 +11,2 @@
-ten
+TEN
 twelve
diff --git a/a_test.go b/a_test.go
--- a/a_test.go
+++ b/a_test.go
@@ -1,1 +1,3 @@
 package a
+func TestA() {}
+func TestB() {}
`
	parsed, err := diff.Parse(testPatch)
	require.NoError(t, err)

	r := &review.Review{Phase: review.Planning}
	err = r.SetPlan(review.Plan{
		Overview: "o",
		Steps: []review.PlanStep{
			{
				Title:       "First",
				Description: "d",
				Context: []review.StepContext{
					{Label: " Called from ", Text: " cmd/main.go "},
					{Label: "Tested by", Text: "a_test.go"},
				},
				Changes: []review.PlanChange{
					{Path: "a.go", Hunks: []int{2}},
					{Path: "a_test.go"},
				},
			},
		},
	}, parsed)
	require.NoError(t, err)
	require.Equal(t, []review.StepContext{
		{Label: "Called from", Text: "cmd/main.go"},
		{Label: "Tested by", Text: "a_test.go"},
	}, r.Steps[0].Context)
	require.Equal(t, 1, r.Steps[0].Changes[0].Additions)
	require.Equal(t, 1, r.Steps[0].Changes[0].Deletions)
	require.False(t, r.Steps[0].Changes[0].Test)
	require.Equal(t, 2, r.Steps[0].Changes[1].Additions)
	require.Equal(t, 0, r.Steps[0].Changes[1].Deletions)
	require.True(t, r.Steps[0].Changes[1].Test)

	for name, bad := range map[string]review.StepContext{
		"missing label": {Label: "  ", Text: "something"},
		"missing text":  {Label: "Called from", Text: "   "},
	} {
		t.Run(name, func(t *testing.T) {
			badReview := &review.Review{Phase: review.Planning}
			err := badReview.SetPlan(review.Plan{
				Overview: "o",
				Steps: []review.PlanStep{{
					Title:       "Bad",
					Description: "d",
					Context:     []review.StepContext{bad},
					Changes:     []review.PlanChange{{Path: "a.go"}},
				}},
			}, parsed)
			require.ErrorContains(t, err, "context entry needs both label and text")
		})
	}
}

func TestStoreLoadsLegacyReviewWithoutContextOrCommits(t *testing.T) {
	dir := t.TempDir()
	legacy := `{
  "pr": {"repo": "acme/widgets", "number": 7, "title": "Old", "author": "sam", "headSha": "abc"},
  "phase": "walkthrough",
  "overview": "Legacy overview",
  "steps": [{"title": "One", "description": "Desc", "changes": [{"path": "a.go"}]}],
  "current": 1,
  "concerns": [],
  "comments": [],
  "reviewer": {"done": false},
  "summary": "",
  "lastId": 0
}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "review.json"), []byte(legacy), 0o644))

	r, err := review.Store{Dir: dir}.Load()
	require.NoError(t, err)
	require.Empty(t, r.PR.Commits)
	require.Len(t, r.Steps, 1)
	require.Empty(t, r.Steps[0].Context)
	require.Equal(t, "a.go", r.Steps[0].Changes[0].Path)
	require.False(t, r.Steps[0].Changes[0].Test)
}

func TestPhaseTransitions(t *testing.T) {
	t.Run("prep phases advance in order", func(t *testing.T) {
		r := &review.Review{Phase: review.Planning}
		require.True(t, r.Phase.InPrep())
		require.ErrorContains(t, r.FinishReviewing(), "no plan yet")
		require.ErrorContains(t, r.FinishDrafting(), "no plan yet")
		require.ErrorContains(t, r.StartWrapUp(), "no plan yet")

		require.NoError(t, r.SetPlan(review.Plan{Overview: "o", Steps: []review.PlanStep{
			step("all", review.PlanChange{Path: "a.go"}, review.PlanChange{Path: "b.go"}),
		}}, files(t)))
		require.Equal(t, review.Reviewing, r.Phase)
		require.True(t, r.Phase.InPrep())
		require.ErrorContains(t, r.FinishDrafting(), "finish looking for concerns first")

		require.NoError(t, r.FinishReviewing())
		require.Equal(t, review.Drafting, r.Phase)
		require.True(t, r.Phase.InPrep())
		// Idempotent once already drafting.
		require.NoError(t, r.FinishReviewing())
		require.Equal(t, review.Drafting, r.Phase)

		require.NoError(t, r.FinishDrafting())
		require.Equal(t, review.Walkthrough, r.Phase)
		require.False(t, r.Phase.InPrep())
		// Idempotent once already in walkthrough, and FinishReviewing does not regress it.
		require.NoError(t, r.FinishDrafting())
		require.NoError(t, r.FinishReviewing())
		require.Equal(t, review.Walkthrough, r.Phase)

		require.NoError(t, r.StartWrapUp())
		require.Equal(t, review.WrapUp, r.Phase)
		require.ErrorContains(t, r.FinishDrafting(), "already wrapping up")
	})

	t.Run("replanning preserves walkthrough and does not touch submitted", func(t *testing.T) {
		p := review.Plan{Overview: "o", Steps: []review.PlanStep{
			step("all", review.PlanChange{Path: "a.go"}, review.PlanChange{Path: "b.go"}),
		}}
		r := planned(t)
		require.NoError(t, r.FinishReviewing())
		require.NoError(t, r.FinishDrafting())
		require.Equal(t, review.Walkthrough, r.Phase)

		require.NoError(t, r.SetPlan(p, files(t)))
		require.Equal(t, review.Walkthrough, r.Phase)

		r.Phase = review.WrapUp
		require.NoError(t, r.SetPlan(p, files(t)))
		require.Equal(t, review.Walkthrough, r.Phase)

		r.Phase, r.ReviewURL = review.Submitted, "https://example.test/review/1"
		require.ErrorContains(t, r.SetPlan(p, files(t)), "already submitted")
		require.ErrorContains(t, r.FinishReviewing(), "already submitted")
		require.ErrorContains(t, r.FinishDrafting(), "already submitted")
		require.ErrorContains(t, r.StartWrapUp(), "already submitted")
	})

	t.Run("finish drafting names an active reviewer", func(t *testing.T) {
		r := planned(t)
		r.Reviewer.Harness = "codex"
		require.ErrorContains(t, r.FinishDrafting(), "codex is still reviewing")
	})

	t.Run("stepping during prep keeps prep phase", func(t *testing.T) {
		r := planned(t)
		require.Equal(t, review.Reviewing, r.Phase)
		require.NoError(t, r.Go("1"))
		require.Equal(t, 1, r.Current)
		require.Equal(t, review.Reviewing, r.Phase)
	})
}
