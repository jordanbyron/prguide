// Package status says how a review stands as an OSC 7501 program-status
// record, which is how Rex, and through it agent-inbox, learns what the
// program in a pane is doing.
package status

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/jordanbyron/prguide/internal/review"
)

// App is the name the records carry, and the name a launcher's config uses
// to tell a review's pane from an agent's.
const App = "prguide"

// The states a record reports, spelled as the protocol spells them.
const (
	Working = "working"
	Blocked = "blocked"
	Idle    = "idle"
	Done    = "done"
	Failed  = "error"
)

// Record is one report of where a review stands.
type Record struct {
	State string
	Kind  string
	Msg   string
	Title string
}

// Sequence is the escape sequence that reports the record when written to
// the pane's terminal.
func (r Record) Sequence() string {
	fields := []string{"state=" + r.State, "app=" + App}
	if r.Kind != "" {
		fields = append(fields, "kind="+r.Kind)
	}
	// The protocol separates fields with colons, so free text travels as
	// base64.
	if r.Msg != "" {
		fields = append(fields, "msg="+base64.StdEncoding.EncodeToString([]byte(r.Msg)))
	}
	if r.Title != "" {
		fields = append(fields, "title="+base64.StdEncoding.EncodeToString([]byte(r.Title)))
	}
	return "\x1b]7501;" + strings.Join(fields, ":") + "\x1b\\"
}

// Title names the review in a launcher's list.
func Title(pr review.PullRequest) string {
	return fmt.Sprintf("Review %s#%d - %s", pr.Repo, pr.Number, strings.Join(strings.Fields(pr.Title), " "))
}

// Of is the record for a review whose viewer is open. The review is working
// while an agent has the next move and blocked while the person does. The
// message stays the same through a phase, so a launcher that announces every
// change speaks once per phase and not once per step.
func Of(r *review.Review) Record {
	rec := Record{Title: Title(r.PR)}
	switch r.Phase {
	case review.Planning:
		rec.State, rec.Msg = Working, "Planning the walkthrough"
	case review.Reviewing:
		rec.State, rec.Msg = Working, "Looking for concerns"
	case review.Verifying:
		settled, total := r.VerificationProgress()
		rec.State = Working
		if total > 0 {
			rec.Msg = fmt.Sprintf("Verifying concerns (%d/%d settled)", settled, total)
		} else {
			rec.Msg = "Verifying concerns"
		}
	case review.Drafting:
		rec.State, rec.Msg = Working, "Drafting comments"
	case review.WrapUp:
		if strings.TrimSpace(r.Summary) == "" {
			rec.State, rec.Msg = Working, "Writing the summary"
			break
		}
		rec.State, rec.Kind, rec.Msg = Blocked, "question", "Ready for you to decide and submit"
	case review.Submitted:
		rec.State, rec.Msg = Done, "Review posted"
	default:
		rec.State, rec.Kind = Blocked, "question"
		rec.Msg = fmt.Sprintf("Walkthrough ready, %d steps", len(r.Steps))
	}
	return rec
}

// Closed is the record for a review whose viewer has gone: done once it was
// posted, and otherwise idle until someone resumes it.
func Closed(r *review.Review) Record {
	if r.Phase == review.Submitted {
		return Of(r)
	}
	return Record{State: Idle, Title: Title(r.PR), Msg: "Review paused, resume to pick it up"}
}
