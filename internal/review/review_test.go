package review_test

import (
	"encoding/json"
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

func cleanCoverage() review.Coverage {
	return review.Coverage{
		"a.go": {Note: "clean"},
		"b.go": {Note: "clean"},
	}
}

func TestPhaseTransitions(t *testing.T) {
	t.Run("prep phases advance in order", func(t *testing.T) {
		r := &review.Review{Phase: review.Planning}
		require.True(t, r.Phase.InPrep())
		require.ErrorContains(t, r.FinishReviewing(cleanCoverage(), files(t), review.VerifyPolicy{}), "no plan yet")
		require.ErrorContains(t, r.FinishDrafting(), "no plan yet")
		require.ErrorContains(t, r.StartWrapUp(), "no plan yet")

		require.NoError(t, r.SetPlan(review.Plan{Overview: "o", Steps: []review.PlanStep{
			step("all", review.PlanChange{Path: "a.go"}, review.PlanChange{Path: "b.go"}),
		}}, files(t)))
		require.Equal(t, review.Reviewing, r.Phase)
		require.True(t, r.Phase.InPrep())
		require.ErrorContains(t, r.FinishDrafting(), "finish looking for concerns first")

		require.NoError(t, r.FinishReviewing(cleanCoverage(), files(t), review.VerifyPolicy{}))
		require.Equal(t, review.Drafting, r.Phase)
		require.True(t, r.Phase.InPrep())
		// Idempotent once already drafting.
		require.NoError(t, r.FinishReviewing(cleanCoverage(), files(t), review.VerifyPolicy{}))
		require.Equal(t, review.Drafting, r.Phase)

		require.NoError(t, r.FinishDrafting())
		require.Equal(t, review.Walkthrough, r.Phase)
		require.False(t, r.Phase.InPrep())
		// Idempotent once already in walkthrough, and FinishReviewing does not regress it.
		require.NoError(t, r.FinishDrafting())
		require.NoError(t, r.FinishReviewing(cleanCoverage(), files(t), review.VerifyPolicy{}))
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
		require.NoError(t, r.FinishReviewing(cleanCoverage(), files(t), review.VerifyPolicy{}))
		require.NoError(t, r.FinishDrafting())
		require.Equal(t, review.Walkthrough, r.Phase)

		require.NoError(t, r.SetPlan(p, files(t)))
		require.Equal(t, review.Walkthrough, r.Phase)

		r.Phase = review.WrapUp
		require.NoError(t, r.SetPlan(p, files(t)))
		require.Equal(t, review.Walkthrough, r.Phase)

		r.Phase, r.ReviewURL = review.Submitted, "https://example.test/review/1"
		require.ErrorContains(t, r.SetPlan(p, files(t)), "already submitted")
		require.ErrorContains(t, r.FinishReviewing(cleanCoverage(), files(t), review.VerifyPolicy{}), "already submitted")
		require.ErrorContains(t, r.FinishReviewer(cleanCoverage(), files(t)), "already submitted")
		require.ErrorContains(t, r.AdvanceFromReviewer(review.VerifyPolicy{}), "already submitted")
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

func TestCoverageValidation(t *testing.T) {
	cases := []struct {
		name     string
		concerns []review.Concern
		raw      string
		wantErr  []string
	}{
		{
			name: "all files clean",
			raw:  `{"a.go": "clean", "b.go": "clean: test fixture"}`,
		},
		{
			name:     "concerns listed as array and clean note",
			concerns: []review.Concern{{Path: "b.go", Line: 6, Note: "six is unchecked"}},
			raw:      `{"a.go": "clean", "b.go": ["k1"]}`,
		},
		{
			name:     "object form accepted",
			concerns: []review.Concern{{Path: "b.go", Line: 6, Note: "six is unchecked"}},
			raw:      `{"a.go": {"note": "clean"}, "b.go": {"concerns": ["k1"], "note": "checked rest"}}`,
		},
		{
			name:    "missing one changed file",
			raw:     `{"a.go": "clean"}`,
			wantErr: []string{"missing changed file: b.go"},
		},
		{
			name:    "missing all changed files",
			raw:     `{}`,
			wantErr: []string{"missing changed file: a.go", "missing changed file: b.go"},
		},
		{
			name:    "unknown file not in diff",
			raw:     `{"a.go": "clean", "b.go": "clean", "c.go": "clean"}`,
			wantErr: []string{"c.go is not in the diff"},
		},
		{
			name:    "empty note or empty array",
			raw:     `{"a.go": "  ", "b.go": []}`,
			wantErr: []string{"a.go has no concerns or clean note", "b.go has no concerns or clean note"},
		},
		{
			name:    "unknown concern id",
			raw:     `{"a.go": ["k9"], "b.go": "clean"}`,
			wantErr: []string{"a.go: no concern k9"},
		},
		{
			name:     "concern on wrong file",
			concerns: []review.Concern{{Path: "b.go", Line: 6, Note: "six is unchecked"}},
			raw:      `{"a.go": ["k1"], "b.go": "clean"}`,
			wantErr:  []string{"a.go: concern k1 is on b.go, not a.go", "b.go has filed concerns not listed in coverage: k1"},
		},
		{
			name:     "filed concern omitted when file marked clean",
			concerns: []review.Concern{{Path: "b.go", Line: 6, Note: "six is unchecked"}},
			raw:      `{"a.go": "clean", "b.go": "clean"}`,
			wantErr:  []string{"b.go has filed concerns not listed in coverage: k1"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := planned(t)
			for _, c := range tc.concerns {
				_, err := r.AddConcern(c, files(t))
				require.NoError(t, err)
			}
			var cov review.Coverage
			require.NoError(t, json.Unmarshal([]byte(tc.raw), &cov))
			err := r.FinishReviewing(cov, files(t), review.VerifyPolicy{})
			if len(tc.wantErr) > 0 {
				for _, want := range tc.wantErr {
					require.ErrorContains(t, err, want)
				}
				require.Equal(t, review.Reviewing, r.Phase)
				return
			}
			require.NoError(t, err)
			require.Equal(t, review.Drafting, r.Phase)
			require.Len(t, r.Coverage, 2)
		})
	}

	t.Run("invalid entry json types fail decode", func(t *testing.T) {
		for _, raw := range []string{`{"a.go": 123}`, `{"a.go": null}`, `{"a.go": {"status": "clean"}}`} {
			var cov review.Coverage
			require.Error(t, json.Unmarshal([]byte(raw), &cov))
		}
	})

	t.Run("coverage round-trips through store", func(t *testing.T) {
		store := review.Store{Dir: t.TempDir()}
		r := planned(t)
		_, err := r.AddConcern(review.Concern{Path: "b.go", Line: 6, Note: "six"}, files(t))
		require.NoError(t, err)
		cov := review.Coverage{"a.go": {Note: "clean"}, "b.go": {Concerns: []string{"k1"}}}
		require.NoError(t, r.FinishReviewing(cov, files(t), review.VerifyPolicy{}))
		require.NoError(t, store.Create(r))

		loaded, err := store.Load()
		require.NoError(t, err)
		require.Equal(t, cov, loaded.Coverage)
	})

	t.Run("separate reviewer validates coverage before plan exists", func(t *testing.T) {
		r := &review.Review{Phase: review.Planning, Reviewer: review.Reviewer{Harness: "codex"}}
		require.ErrorContains(t, r.FinishReviewer(review.Coverage{"a.go": {Note: "clean"}}, files(t)), "missing changed file: b.go")
		require.False(t, r.Reviewer.Done)

		require.NoError(t, r.FinishReviewer(cleanCoverage(), files(t)))
		require.True(t, r.Reviewer.Done)
		require.Equal(t, review.Planning, r.Phase)
	})
}

func TestAddConcernEnforcesLensesAndDepth(t *testing.T) {
	cases := []struct {
		name    string
		lenses  []string
		depth   string
		concern review.Concern
		wantErr string
	}{
		{
			name:    "quick depth refuses low severity",
			lenses:  []string{"bugs", "design", "questions"},
			depth:   "quick",
			concern: review.Concern{Path: "a.go", Line: 2, Note: "minor", Severity: "low"},
			wantErr: "quick depth does not accept low-severity concerns",
		},
		{
			name:    "quick depth refuses nit severity",
			lenses:  []string{"bugs"},
			depth:   "quick",
			concern: review.Concern{Path: "a.go", Line: 2, Note: "minor", Severity: "nit"},
			wantErr: "quick depth does not accept nit-severity concerns",
		},
		{
			name:    "quick depth accepts medium severity",
			lenses:  []string{"bugs"},
			depth:   "quick",
			concern: review.Concern{Path: "a.go", Line: 2, Note: "risky", Severity: "medium"},
		},
		{
			name:    "standard depth accepts low severity",
			lenses:  []string{"bugs"},
			depth:   "standard",
			concern: review.Concern{Path: "a.go", Line: 2, Note: "nit", Severity: "low"},
		},
		{
			name:    "empty depth defaults gracefully and accepts low severity",
			concern: review.Concern{Path: "a.go", Line: 2, Note: "nit", Severity: "low"},
		},
		{
			name:    "invalid severity refused",
			concern: review.Concern{Path: "a.go", Line: 2, Note: "x", Severity: "critical"},
			wantErr: `"critical" is not a severity`,
		},
		{
			name:    "out of lens design refused",
			lenses:  []string{"bugs"},
			depth:   "standard",
			concern: review.Concern{Path: "a.go", Line: 2, Kind: "design", Severity: "medium", Note: "rename"},
			wantErr: "design concerns are outside this review's lenses (bugs)",
		},
		{
			name:    "out of lens bug refused",
			lenses:  []string{"design", "questions"},
			depth:   "standard",
			concern: review.Concern{Path: "a.go", Line: 2, Kind: "bug", Severity: "high", Note: "nil deref"},
			wantErr: "bug concerns are outside this review's lenses (design, questions)",
		},
		{
			name:    "out of lens empty kind treated as bug and refused",
			lenses:  []string{"questions"},
			depth:   "standard",
			concern: review.Concern{Path: "a.go", Line: 2, Severity: "high", Note: "nil deref"},
			wantErr: "bug concerns are outside this review's lenses (questions)",
		},
		{
			name:    "blocking requires high severity",
			lenses:  []string{"design"},
			depth:   "standard",
			concern: review.Concern{Path: "a.go", Line: 2, Kind: "bug", Severity: "medium", Blocking: true, Note: "risk"},
			wantErr: "--blocking is only for high-severity merge blockers",
		},
		{
			name:    "blocking with high severity escapes lens check",
			lenses:  []string{"design"},
			depth:   "quick",
			concern: review.Concern{Path: "a.go", Line: 2, Kind: "bug", Severity: "high", Blocking: true, Note: "data loss"},
		},
		{
			name:    "empty lenses defaults gracefully and accepts any kind",
			concern: review.Concern{Path: "a.go", Line: 2, Kind: "question", Severity: "medium", Note: "why?"},
		},
		{
			name:    "custom lens allows built-in kinds",
			lenses:  []string{"rails"},
			depth:   "standard",
			concern: review.Concern{Path: "a.go", Line: 2, Kind: "bug", Severity: "medium", Note: "N+1 query"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := planned(t)
			r.Lenses, r.Depth = tc.lenses, tc.depth
			added, err := r.AddConcern(tc.concern, files(t))
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				require.Empty(t, r.Concerns)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.concern.Blocking, added.Blocking)
		})
	}
}

func TestDraftingAccountingAndDismissConcern(t *testing.T) {
	t.Run("unaddressed high and medium concerns block FinishDrafting", func(t *testing.T) {
		r := planned(t)
		kHigh, err := r.AddConcern(review.Concern{Path: "a.go", Line: 2, Severity: "high", Note: "crash"}, files(t))
		require.NoError(t, err)
		kMed, err := r.AddConcern(review.Concern{Path: "b.go", Line: 6, Severity: "medium", Note: "edge case"}, files(t))
		require.NoError(t, err)
		_, err = r.AddConcern(review.Concern{Path: "a.go", Line: 2, Severity: "low", Note: "nit"}, files(t))
		require.NoError(t, err)
		require.NoError(t, r.FinishReviewing(review.Coverage{
			"a.go": {Concerns: []string{"k1", "k3"}},
			"b.go": {Concerns: []string{"k2"}},
		}, files(t), review.VerifyPolicy{}))

		err = r.FinishDrafting()
		require.ErrorContains(t, err, kHigh.ID)
		require.ErrorContains(t, err, kMed.ID)
		require.NotContains(t, err.Error(), "k3")
		require.Equal(t, review.Drafting, r.Phase)

		// Link kHigh via a drafted comment.
		c, err := r.AddComment(review.Comment{Path: "a.go", Line: 2, Body: "fix crash", ConcernID: kHigh.ID}, files(t))
		require.NoError(t, err)
		require.Equal(t, kHigh.ID, c.ConcernID)

		// kMed is still unaddressed.
		err = r.FinishDrafting()
		require.ErrorContains(t, err, kMed.ID)
		require.NotContains(t, err.Error(), kHigh.ID)

		// Dismiss kMed without a comment.
		dismissed, err := r.DismissConcern(kMed.ID, "handled by caller", false)
		require.NoError(t, err)
		require.True(t, dismissed.Hidden())

		// Low concern k3 does not block FinishDrafting.
		require.NoError(t, r.FinishDrafting())
		require.Equal(t, review.Walkthrough, r.Phase)

		// Dismissed concern stays hidden in step 2; kept concern stays visible.
		require.NoError(t, r.Go("2"))
		require.False(t, r.ShowsConcern(r.Concerns[1]))
		_, err = r.DismissConcern(kMed.ID, "worth checking", true)
		require.NoError(t, err)
		require.False(t, r.Concerns[1].Hidden())
		require.True(t, r.ShowsConcern(r.Concerns[1]))
	})

	t.Run("removing a linked comment re-opens the concern", func(t *testing.T) {
		r := planned(t)
		k, err := r.AddConcern(review.Concern{Path: "a.go", Line: 2, Severity: "high", Note: "crash"}, files(t))
		require.NoError(t, err)
		require.NoError(t, r.FinishReviewing(review.Coverage{"a.go": {Concerns: []string{k.ID}}, "b.go": {Note: "clean"}}, files(t), review.VerifyPolicy{}))
		c, err := r.AddComment(review.Comment{Path: "a.go", Line: 2, Body: "fix", ConcernID: k.ID}, files(t))
		require.NoError(t, err)
		_, err = r.RemoveComment(c.ID)
		require.NoError(t, err)

		require.ErrorContains(t, r.FinishDrafting(), k.ID)
	})

	t.Run("dismiss validation and comment linking", func(t *testing.T) {
		r := planned(t)
		k, err := r.AddConcern(review.Concern{Path: "a.go", Line: 2, Severity: "medium", Note: "check"}, files(t))
		require.NoError(t, err)

		_, err = r.DismissConcern(k.ID, "   ", false)
		require.ErrorContains(t, err, "give a reason")
		_, err = r.DismissConcern("k99", "reason", false)
		require.ErrorContains(t, err, "no concern k99")
		_, err = r.AddComment(review.Comment{Path: "a.go", Line: 2, Body: "x", ConcernID: "k99"}, files(t))
		require.ErrorContains(t, err, "no concern k99")

		// Drafting a comment from a dismissed concern clears the dismissal.
		_, err = r.DismissConcern(k.ID, "not sure", false)
		require.NoError(t, err)
		require.True(t, r.Concerns[0].Hidden())
		_, err = r.AddComment(review.Comment{Path: "a.go", Line: 2, Body: "actually fix this", ConcernID: k.ID}, files(t))
		require.NoError(t, err)
		require.Empty(t, r.Concerns[0].Dismissed)
		require.False(t, r.Concerns[0].Hidden())

		r.Phase, r.ReviewURL = review.Submitted, "https://example.test/review/1"
		_, err = r.DismissConcern(k.ID, "late", false)
		require.ErrorContains(t, err, "already submitted")
	})
}

func TestVerificationPhaseAndVerdicts(t *testing.T) {
	policy := review.VerifyPolicy{
		Enabled:    true,
		Kinds:      []string{"bug"},
		Severities: []string{"high", "medium"},
	}

	t.Run("selects matching concerns and advances once all settle", func(t *testing.T) {
		r := planned(t)
		k1, err := r.AddConcern(review.Concern{Path: "a.go", Line: 2, Note: "nil deref", Severity: "high"}, files(t))
		require.NoError(t, err)
		k2, err := r.AddConcern(review.Concern{Path: "b.go", Line: 6, Note: "race condition", Severity: "medium"}, files(t))
		require.NoError(t, err)
		k3, err := r.AddConcern(review.Concern{Path: "a.go", Line: 2, Note: "rename this", Kind: "design", Severity: "high"}, files(t))
		require.NoError(t, err)
		k4, err := r.AddConcern(review.Concern{Path: "a.go", Line: 2, Note: "minor bug", Severity: "low"}, files(t))
		require.NoError(t, err)

		cov := review.Coverage{
			"a.go": {Concerns: []string{k1.ID, k3.ID, k4.ID}},
			"b.go": {Concerns: []string{k2.ID}},
		}
		require.NoError(t, r.FinishReviewing(cov, files(t), policy))
		require.Equal(t, review.Verifying, r.Phase)
		require.True(t, r.Phase.InPrep())
		require.ErrorContains(t, r.FinishDrafting(), "verify candidate concerns first (0 of 2 settled)")

		// FinishReviewing is a no-op once already verifying.
		require.NoError(t, r.FinishReviewing(cov, files(t), policy))
		require.Equal(t, review.Verifying, r.Phase)

		settled, total := r.VerificationProgress()
		require.Equal(t, 0, settled)
		require.Equal(t, 2, total)
		pending := r.PendingVerifications()
		require.Len(t, pending, 2)
		require.Equal(t, []string{k1.ID, k2.ID}, []string{pending[0].ID, pending[1].ID})

		// Empty evidence is refused.
		_, err = r.RecordVerdict(k1.ID, review.VerdictConfirmed, "   ", "claude")
		require.ErrorContains(t, err, "needs evidence")

		updated, err := r.RecordVerdict(k1.ID, review.VerdictConfirmed, "Checked caller at a.go:1; nil reaches line 2.", "claude")
		require.NoError(t, err)
		require.True(t, updated.Confirmed())
		require.Equal(t, review.Verifying, r.Phase)
		settled, total = r.VerificationProgress()
		require.Equal(t, 1, settled)
		require.Equal(t, 2, total)

		updated, err = r.RecordVerdict(k2.ID, review.VerdictRefuted, "Mutex is held by caller in b.go:1.", "claude")
		require.NoError(t, err)
		require.True(t, updated.Refuted())
		require.Equal(t, review.Drafting, r.Phase)

		// Refuted concern is preserved in Concerns with evidence, hidden from ActiveConcerns, ShowsConcern, and UnaddressedConcerns.
		require.Len(t, r.Concerns, 4)
		active := r.ActiveConcerns()
		require.Len(t, active, 3)
		for _, c := range active {
			require.NotEqual(t, k2.ID, c.ID)
		}
		for _, c := range r.UnaddressedConcerns() {
			require.NotEqual(t, k2.ID, c.ID)
		}
		require.NoError(t, r.Go("2"))
		require.False(t, r.ShowsConcern(updated))
		require.NoError(t, r.Go("1"))
		c1, err := r.Concern(k1.ID)
		require.NoError(t, err)
		require.True(t, r.ShowsConcern(c1))
	})

	t.Run("skips verifying when no concerns match policy", func(t *testing.T) {
		r := planned(t)
		k1, err := r.AddConcern(review.Concern{Path: "a.go", Line: 2, Note: "naming", Kind: "design", Severity: "high"}, files(t))
		require.NoError(t, err)

		cov := review.Coverage{"a.go": {Concerns: []string{k1.ID}}, "b.go": {Note: "clean"}}
		require.NoError(t, r.FinishReviewing(cov, files(t), policy))
		require.Equal(t, review.Drafting, r.Phase)
	})

	t.Run("dropping the last pending concern advances to drafting", func(t *testing.T) {
		r := planned(t)
		k1, err := r.AddConcern(review.Concern{Path: "a.go", Line: 2, Note: "bug", Severity: "high"}, files(t))
		require.NoError(t, err)

		cov := review.Coverage{"a.go": {Concerns: []string{k1.ID}}, "b.go": {Note: "clean"}}
		require.NoError(t, r.FinishReviewing(cov, files(t), policy))
		require.Equal(t, review.Verifying, r.Phase)

		_, err = r.RemoveConcern(k1.ID)
		require.NoError(t, err)
		require.Equal(t, review.Drafting, r.Phase)
	})

	t.Run("policy matches empty severity as medium", func(t *testing.T) {
		require.True(t, policy.Matches(review.Concern{Kind: "", Severity: ""}))
		require.False(t, policy.Matches(review.Concern{Kind: "", Severity: "nit"}))
		require.False(t, review.VerifyPolicy{Enabled: false, Kinds: []string{"bug"}, Severities: []string{"high"}}.Matches(review.Concern{Severity: "high"}))
	})
}
