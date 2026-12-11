package pull_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/diff"
	"github.com/jordanbyron/prguide/internal/pull"
	"github.com/jordanbyron/prguide/internal/review"
)

type fakeGH struct {
	out   string
	args  []string
	stdin []byte
}

func (f *fakeGH) Run(_ context.Context, _, _ string, args ...string) ([]byte, error) {
	f.args = args
	return []byte(f.out), nil
}

func (f *fakeGH) RunInput(_ context.Context, _ string, stdin []byte, _ string, args ...string) ([]byte, error) {
	f.args, f.stdin = args, stdin
	return []byte(f.out), nil
}

func TestFetch(t *testing.T) {
	gh := &fakeGH{out: `{"number":42,"title":"Add a thing","body":"b","url":"https://github.com/acme/widgets/pull/42",
		"baseRefName":"main","headRefName":"thing","headRefOid":"abc123","author":{"login":"sam"}}`}
	pr, err := pull.Fetch(context.Background(), gh, "", "42")
	require.NoError(t, err)
	require.Equal(t, review.PullRequest{
		Repo: "acme/widgets", Number: 42, Title: "Add a thing", Body: "b", Author: "sam",
		URL: "https://github.com/acme/widgets/pull/42", BaseRef: "main", HeadRef: "thing", HeadSHA: "abc123",
	}, pr)
}

func TestStand(t *testing.T) {
	gh := &fakeGH{out: `{"statusCheckRollup":[
		{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"},
		{"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"FAILURE"},
		{"__typename":"CheckRun","name":"build","status":"IN_PROGRESS","conclusion":""},
		{"__typename":"CheckRun","name":"docs","status":"COMPLETED","conclusion":"SKIPPED"},
		{"__typename":"StatusContext","context":"signoff","state":"SUCCESS"},
		{"__typename":"StatusContext","context":"deploy","state":"PENDING"}],
		"latestReviews":[{"author":{"login":"ana"},"state":"APPROVED"},{"author":{"login":"bo"},"state":"COMMENTED"}],
		"mergeStateStatus":"CLEAN"}`}
	got, err := pull.Stand(context.Background(), gh, "", review.PullRequest{URL: "https://github.com/acme/widgets/pull/42"})
	require.NoError(t, err)
	require.Equal(t, review.Standing{
		Checks: []review.Check{
			{Name: "test", State: "pass"},
			{Name: "lint", State: "fail"},
			{Name: "build", State: "pending"},
			{Name: "docs", State: "skipped"},
			{Name: "signoff", State: "pass"},
			{Name: "deploy", State: "pending"},
		},
		ApprovedBy: []string{"ana"},
		Mergeable:  true,
	}, got)
	require.Contains(t, gh.args, "https://github.com/acme/widgets/pull/42")
}

func TestOnlySomeMergeStatesCanMerge(t *testing.T) {
	for state, mergeable := range map[string]bool{
		"CLEAN": true, "HAS_HOOKS": true, "UNSTABLE": true,
		"BLOCKED": false, "BEHIND": false, "DIRTY": false, "DRAFT": false, "UNKNOWN": false,
	} {
		t.Run(state, func(t *testing.T) {
			gh := &fakeGH{out: `{"mergeStateStatus":"` + state + `"}`}
			got, err := pull.Stand(context.Background(), gh, "", review.PullRequest{})
			require.NoError(t, err)
			require.Equal(t, mergeable, got.Mergeable)
		})
	}
}

func reviewed() *review.Review {
	return &review.Review{
		PR:      review.PullRequest{Repo: "acme/widgets", Number: 42, HeadSHA: "abc123"},
		Summary: "Looks good.\n",
		Comments: []review.Comment{
			{ID: "c1", Path: "a.go", Line: 9, Side: diff.New, Body: "one", Approved: true},
			{ID: "c2", Path: "a.go", Line: 14, StartLine: 12, Side: diff.Old, Body: "two", Approved: true},
			{ID: "c3", Path: "a.go", Line: 9, Side: diff.New, Body: "a draft nobody approved"},
		},
	}
}

func TestNewSubmission(t *testing.T) {
	sub, err := pull.NewSubmission(reviewed(), "request-changes", "Reviewed with prguide.")
	require.NoError(t, err)
	require.Equal(t, pull.Submission{
		CommitID: "abc123", Event: "REQUEST_CHANGES", Body: "Looks good.\n\nReviewed with prguide.",
		Comments: []pull.SubmissionComment{
			{Path: "a.go", Line: 9, Side: "RIGHT", Body: "one"},
			{Path: "a.go", Line: 14, Side: "LEFT", StartLine: 12, StartSide: "LEFT", Body: "two"},
		},
	}, sub)

	_, err = pull.NewSubmission(reviewed(), "merge", "")
	require.ErrorContains(t, err, "not approve, comment or request-changes")

	empty := reviewed()
	empty.Summary = ""
	_, err = pull.NewSubmission(empty, "comment", "")
	require.ErrorContains(t, err, "needs a summary")
	_, err = pull.NewSubmission(empty, "approve", "")
	require.NoError(t, err)
}

func TestPost(t *testing.T) {
	gh := &fakeGH{out: `{"html_url":"https://github.com/acme/widgets/pull/42#pullrequestreview-1"}`}
	r := reviewed()
	sub, err := pull.NewSubmission(r, "approve", "")
	require.NoError(t, err)

	posted, err := pull.Post(context.Background(), gh, "", r.PR, sub)
	require.NoError(t, err)
	require.Equal(t, "https://github.com/acme/widgets/pull/42#pullrequestreview-1", posted)
	require.Contains(t, strings.Join(gh.args, " "), "repos/acme/widgets/pulls/42/reviews")

	var sent pull.Submission
	require.NoError(t, json.Unmarshal(gh.stdin, &sent))
	require.Equal(t, sub, sent)
}
