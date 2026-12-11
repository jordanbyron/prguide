package review_test

import (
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
			wantRest: []review.Change{{Path: "a.go", Hunks: []review.HunkRef{{Number: 2, Old: [2]int{10, 11}, New: [2]int{11, 13}}}}},
		},
		{
			name:     "a file left out gets a step of its own",
			plan:     review.Plan{Overview: "o", Steps: []review.PlanStep{step("first", part("a.go", 1)), step("second", part("a.go", 2))}},
			wantRest: []review.Change{{Path: "b.go"}},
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
			require.Equal(t, review.Walkthrough, r.Phase)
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

	_, err = r.AddComment(review.Comment{Path: "a.go", Line: 7, Body: "x"}, files(t))
	require.ErrorContains(t, err, "a.go:7 is not a line the diff shows")

	_, err = r.AddComment(review.Comment{Path: "a.go", Line: 2, Body: "  "}, files(t))
	require.ErrorContains(t, err, "no body")

	_, err = r.AddComment(review.Comment{Path: "a.go", Line: 2, StartLine: 3, Body: "x"}, files(t))
	require.ErrorContains(t, err, "start line 3 is not before line 2")

	_, err = r.AddComment(review.Comment{Path: "a.go", Line: 12, StartLine: 2, Body: "x"}, files(t))
	require.ErrorContains(t, err, "a.go:2-12 spans two hunks")

	_, err = r.AddComment(review.Comment{Path: "a.go", Line: 13, StartLine: 11, Body: "x"}, files(t))
	require.NoError(t, err)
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
