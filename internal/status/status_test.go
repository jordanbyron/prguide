package status_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/review"
	"github.com/jordanbyron/prguide/internal/status"
)

func TestSequence(t *testing.T) {
	rec := status.Record{State: status.Blocked, Kind: "question", Msg: "a: b", Title: "Review #7"}
	require.Equal(t,
		"\x1b]7501;state=blocked:app=prguide:kind=question:msg=YTogYg==:title=UmV2aWV3ICM3\x1b\\",
		rec.Sequence())
	require.Equal(t, "\x1b]7501;state=working:app=prguide\x1b\\", status.Record{State: status.Working}.Sequence())
}

func TestTitle(t *testing.T) {
	pr := review.PullRequest{Repo: "acme/widgets", Number: 9, Title: " Fix\n it "}
	require.Equal(t, "Review acme/widgets#9 - Fix it", status.Title(pr))
}

func TestOf(t *testing.T) {
	steps := []review.Step{{Title: "one"}, {Title: "two"}}
	cases := []struct {
		name   string
		review review.Review
		state  string
		kind   string
		msg    string
	}{
		{"the guide is planning", review.Review{Phase: review.Planning}, status.Working, "", "Planning the walkthrough"},
		{"looking for concerns", review.Review{Phase: review.Reviewing, Steps: steps}, status.Working, "", "Looking for concerns"},
		{"verifying concerns with progress", review.Review{
			Phase: review.Verifying,
			Steps: steps,
			Concerns: []review.Concern{
				{ID: "k1", Verification: &review.Verification{Status: review.VerdictConfirmed}},
				{ID: "k2", Verification: &review.Verification{Status: review.VerdictPending}},
			},
		}, status.Working, "", "Verifying concerns (1/2 settled)"},
		{"verifying concerns without candidates", review.Review{Phase: review.Verifying, Steps: steps}, status.Working, "", "Verifying concerns"},
		{"drafting comments", review.Review{Phase: review.Drafting, Steps: steps}, status.Working, "", "Drafting comments"},
		{"the person is reading", review.Review{Phase: review.Walkthrough, Steps: steps}, status.Blocked, "question", "Walkthrough ready, 2 steps"},
		{"the guide is summing up", review.Review{Phase: review.WrapUp}, status.Working, "", "Writing the summary"},
		{"the person decides", review.Review{Phase: review.WrapUp, Summary: "Fine."}, status.Blocked, "question", "Ready for you to decide and submit"},
		{"posted", review.Review{Phase: review.Submitted}, status.Done, "", "Review posted"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := status.Of(&c.review)
			require.Equal(t, c.state, rec.State)
			require.Equal(t, c.kind, rec.Kind)
			require.Equal(t, c.msg, rec.Msg)
		})
	}
}

func TestClosed(t *testing.T) {
	require.Equal(t, status.Idle, status.Closed(&review.Review{Phase: review.Walkthrough}).State)
	require.Equal(t, status.Done, status.Closed(&review.Review{Phase: review.Submitted}).State)
}
