package pull_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/diff"
	"github.com/jordanbyron/prguide/internal/pull"
	"github.com/jordanbyron/prguide/internal/review"
)

type fakeGH struct {
	out       string
	outs      []string
	viewer    string
	viewerErr error
	args      []string
	calls     [][]string
	stdin     []byte
}

func (f *fakeGH) Run(_ context.Context, _, _ string, args ...string) ([]byte, error) {
	if len(args) > 1 && args[0] == "api" && args[1] == "user" {
		if f.viewerErr != nil {
			return nil, f.viewerErr
		}
		return []byte(f.viewer), nil
	}
	f.args = args
	f.calls = append(f.calls, args)
	if len(f.outs) > 0 {
		out := f.outs[0]
		f.outs = f.outs[1:]
		return []byte(out), nil
	}
	return []byte(f.out), nil
}

func (f *fakeGH) RunInput(_ context.Context, _ string, stdin []byte, _ string, args ...string) ([]byte, error) {
	f.args, f.stdin = args, stdin
	return []byte(f.out), nil
}

func TestFetch(t *testing.T) {
	gh := &fakeGH{
		out: `{"number":42,"title":"Add a thing","body":"b","url":"https://github.com/acme/widgets/pull/42",
		"baseRefName":"main","headRefName":"thing","headRefOid":"abc123","author":{"login":"sam"},
		"state":"OPEN","isDraft":true,
		"commits":[{"messageHeadline":"refactor: extract parser"},{"messageHeadline":"  "},{"messageHeadline":"feat: add thing"}]}`,
		viewer: "jordan\n",
	}
	pr, err := pull.Fetch(context.Background(), gh, "", "42")
	require.NoError(t, err)
	require.Equal(t, review.PullRequest{
		Repo: "acme/widgets", Number: 42, Title: "Add a thing", Body: "b", Author: "sam", Viewer: "jordan",
		URL: "https://github.com/acme/widgets/pull/42", BaseRef: "main", HeadRef: "thing", HeadSHA: "abc123",
		Commits: []string{"refactor: extract parser", "feat: add thing"},
		State:   "OPEN", IsDraft: true,
	}, pr)
	require.Contains(t, strings.Join(gh.args, " "), "commits")

	gh.viewerErr = errors.New("no user scope")
	pr, err = pull.Fetch(context.Background(), gh, "", "42")
	require.NoError(t, err)
	require.Empty(t, pr.Viewer)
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
		"mergeStateStatus":"CLEAN","state":"MERGED","isDraft":false}`}
	got, err := pull.Stand(context.Background(), gh, "", review.PullRequest{URL: "https://github.com/acme/widgets/pull/42"})
	require.NoError(t, err)
	require.Equal(t, review.Standing{
		State: "MERGED",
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

func TestNewSubmissionFoldsOffDiffCommentsIntoBody(t *testing.T) {
	r := reviewed()
	r.Comments = append(r.Comments,
		review.Comment{ID: "c4", Path: "a.go", Line: 7, Side: diff.New, Body: "Check this helper.", Approved: true, OffDiff: true},
		review.Comment{ID: "c5", Path: "b.go", StartLine: 10, Line: 12, Side: diff.Old, Body: "Was this dropped on purpose?", Approved: true, OffDiff: true},
		review.Comment{ID: "c6", Path: "b.go", Line: 20, Side: diff.New, Body: "unapproved off-diff", Approved: false, OffDiff: true},
	)

	sub, err := pull.NewSubmission(r, "comment", "Reviewed with prguide.")
	require.NoError(t, err)
	require.Len(t, sub.Comments, 2, "off-diff comments are not sent inline")
	require.Equal(t,
		"Looks good.\n\n### Comments outside the diff\n\n**`a.go:7`**\n\nCheck this helper.\n\n**`b.go:10-12`** (old)\n\nWas this dropped on purpose?\n\nReviewed with prguide.",
		sub.Body,
	)

	// An approved off-diff comment supplies a body even without a separate summary.
	onlyOffDiff := &review.Review{
		PR: review.PullRequest{Repo: "acme/widgets", Number: 42, HeadSHA: "abc123"},
		Comments: []review.Comment{
			{ID: "c1", Path: "a.go", Line: 7, Side: diff.New, Body: "Check this helper.", Approved: true, OffDiff: true},
		},
	}
	sub, err = pull.NewSubmission(onlyOffDiff, "comment", "")
	require.NoError(t, err)
	require.Empty(t, sub.Comments)
	require.Equal(t, "### Comments outside the diff\n\n**`a.go:7`**\n\nCheck this helper.", sub.Body)
}

func TestNewSubmissionRestrictsEventsOnOwnOrClosedPRs(t *testing.T) {
	cases := []struct {
		name    string
		pr      review.PullRequest
		event   string
		wantErr string
	}{
		{
			name:    "approve own PR",
			pr:      review.PullRequest{Author: "sam", Viewer: "sam", Standing: review.Standing{State: "OPEN"}},
			event:   "approve",
			wantErr: "you opened this pull request",
		},
		{
			name:    "request changes on own PR",
			pr:      review.PullRequest{Author: "Sam", Viewer: "sam", Standing: review.Standing{State: "OPEN"}},
			event:   "request-changes",
			wantErr: "you opened this pull request",
		},
		{
			name:  "comment on own PR",
			pr:    review.PullRequest{Author: "sam", Viewer: "sam", Standing: review.Standing{State: "OPEN"}},
			event: "comment",
		},
		{
			name:    "approve merged PR",
			pr:      review.PullRequest{Author: "sam", Viewer: "ana", Standing: review.Standing{State: "MERGED"}},
			event:   "approve",
			wantErr: "already merged",
		},
		{
			name:    "request changes on closed PR",
			pr:      review.PullRequest{Author: "sam", Viewer: "ana", Standing: review.Standing{State: "CLOSED"}},
			event:   "request-changes",
			wantErr: "closed",
		},
		{
			name:  "comment on merged PR",
			pr:    review.PullRequest{Author: "sam", Viewer: "ana", Standing: review.Standing{State: "MERGED"}},
			event: "comment",
		},
		{
			name:  "approve open draft PR by someone else",
			pr:    review.PullRequest{Author: "sam", Viewer: "ana", Standing: review.Standing{State: "OPEN", IsDraft: true}},
			event: "approve",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := reviewed()
			r.PR = tc.pr
			r.PR.HeadSHA = "abc123"
			_, err := pull.NewSubmission(r, tc.event, "")
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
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

func TestThreads(t *testing.T) {
	page1 := `{"data":{"repository":{"pullRequest":{"reviewThreads":{
		"pageInfo":{"hasNextPage":true,"endCursor":"cursor-1"},
		"nodes":[
			{
				"id":"t1","path":"a.go","line":12,"startLine":10,"diffSide":"RIGHT",
				"isResolved":false,"isOutdated":false,
				"comments":{"nodes":[
					{"author":{"login":"ana"},"body":"  Should we guard nil? ","createdAt":"2026-04-01T10:00:00Z"},
					{"author":{"login":"sam"},"body":"Done in the next commit.","createdAt":"2026-04-01T10:05:00Z"}
				]}
			},
			{
				"id":"t2","path":"old.go","line":null,"originalLine":7,"originalStartLine":5,"diffSide":"LEFT",
				"isResolved":false,"isOutdated":true,
				"comments":{"nodes":[
					{"author":null,"body":"Why drop this?","createdAt":"2026-04-01T09:00:00Z"}
				]}
			},
			{
				"id":"t-empty","path":"a.go","line":2,"diffSide":"RIGHT",
				"isResolved":false,"isOutdated":false,
				"comments":{"nodes":[{"author":{"login":"ana"},"body":"   "}]}
			}
		]
	}}}}}`
	page2 := `{"data":{"repository":{"pullRequest":{"reviewThreads":{
		"pageInfo":{"hasNextPage":false,"endCursor":""},
		"nodes":[
			{
				"id":"t3","path":"b.go","line":6,"diffSide":"RIGHT",
				"isResolved":true,"isOutdated":false,
				"comments":{"nodes":[
					{"author":{"login":"bo"},"body":"Looks good now.","createdAt":"2026-04-01T11:00:00Z"}
				]}
			}
		]
	}}}}}`

	gh := &fakeGH{outs: []string{page1, page2}}
	pr := review.PullRequest{Repo: "acme/widgets", Number: 42}
	got, err := pull.Threads(context.Background(), gh, "", pr)
	require.NoError(t, err)
	require.Equal(t, []review.Thread{
		{
			ID: "t1", Path: "a.go", Line: 12, StartLine: 10, Side: diff.New,
			Comments: []review.ThreadComment{
				{Author: "ana", Body: "Should we guard nil?", CreatedAt: "2026-04-01T10:00:00Z"},
				{Author: "sam", Body: "Done in the next commit.", CreatedAt: "2026-04-01T10:05:00Z"},
			},
		},
		{
			ID: "t2", Path: "old.go", Line: 7, StartLine: 5, Side: diff.Old, Outdated: true,
			Comments: []review.ThreadComment{
				{Author: "ghost", Body: "Why drop this?", CreatedAt: "2026-04-01T09:00:00Z"},
			},
		},
		{
			ID: "t3", Path: "b.go", Line: 6, Side: diff.New, Resolved: true,
			Comments: []review.ThreadComment{
				{Author: "bo", Body: "Looks good now.", CreatedAt: "2026-04-01T11:00:00Z"},
			},
		},
	}, got)
	require.Len(t, gh.calls, 2)
	require.Contains(t, gh.calls[0], "owner=acme")
	require.Contains(t, gh.calls[0], "repo=widgets")
	require.Contains(t, gh.calls[0], "number=42")
	require.Contains(t, gh.calls[1], "after=cursor-1")
}

func TestThreadsErrors(t *testing.T) {
	cases := []struct {
		name    string
		repo    string
		out     string
		wantErr string
	}{
		{"bad repo", "not-a-repo", "", "is not owner/repo"},
		{"graphql error", "acme/widgets", `{"errors":[{"message":"Could not resolve to a PullRequest"}]}`, "Could not resolve to a PullRequest"},
		{"bad json", "acme/widgets", "{", "reading the review threads"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gh := &fakeGH{out: tc.out}
			_, err := pull.Threads(context.Background(), gh, "", review.PullRequest{Repo: tc.repo, Number: 42})
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestNewSubmissionNeverIncludesExistingThreads(t *testing.T) {
	r := reviewed()
	r.PR.Threads = []review.Thread{
		{
			ID: "t1", Path: "a.go", Line: 9, Side: diff.New,
			Comments: []review.ThreadComment{{Author: "ana", Body: "existing GitHub comment"}},
		},
	}
	sub, err := pull.NewSubmission(r, "comment", "")
	require.NoError(t, err)
	require.Len(t, sub.Comments, 2)
	for _, c := range sub.Comments {
		require.NotContains(t, c.Body, "existing GitHub comment")
	}
}
