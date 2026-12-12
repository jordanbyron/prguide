// Package review holds one guided review: the pull request, the plan that
// groups its changes into steps, the drafted comments and the summary.
package review

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jordanbyron/prguide/internal/diff"
)

// Phase is where a review stands.
type Phase string

// The phases, in the order a review moves through them.
const (
	Planning    Phase = "planning"
	Reviewing   Phase = "reviewing"
	Verifying   Phase = "verifying"
	Drafting    Phase = "drafting"
	Walkthrough Phase = "walkthrough"
	WrapUp      Phase = "wrapup"
	Submitted   Phase = "submitted"
)

// InPrep reports whether the agents are still preparing the review before the
// walkthrough begins.
func (p Phase) InPrep() bool {
	return p == Planning || p == Reviewing || p == Verifying || p == Drafting
}

// Review is everything saved about one guided review.
type Review struct {
	PR       PullRequest `json:"pr"`
	Phase    Phase       `json:"phase"`
	Overview string      `json:"overview"`
	Steps    []Step      `json:"steps"`
	Current  int         `json:"current"`
	// Nits says the current step's minor concerns are unfolded.
	Nits     bool      `json:"nits,omitempty"`
	Concerns []Concern `json:"concerns"`
	Coverage Coverage  `json:"coverage,omitempty"`
	Comments []Comment `json:"comments"`
	Reviewer Reviewer  `json:"reviewer"`
	// Lenses are what the person asked the review to look for, and Depth how
	// hard: quick, standard or deep. Both are chosen before the review begins.
	Lenses    []string `json:"lenses,omitempty"`
	Depth     string   `json:"depth,omitempty"`
	Summary   string   `json:"summary"`
	Event     string   `json:"event,omitempty"`
	ReviewURL string   `json:"reviewUrl,omitempty"`
	LastID    int      `json:"lastId"`
}

// PullRequest identifies the pull request and the two commits its diff spans.
type PullRequest struct {
	Repo    string `json:"repo"`
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Author  string `json:"author"`
	URL     string `json:"url"`
	Body    string `json:"body"`
	BaseRef string `json:"baseRef"`
	HeadRef string `json:"headRef"`
	BaseSHA string `json:"baseSha"`
	HeadSHA string `json:"headSha"`
	// MergeCommit is set once the pull request is merged.
	MergeCommit string `json:"mergeCommit,omitempty"`
	// Viewer is the GitHub login of the person signed into gh.
	Viewer string `json:"viewer,omitempty"`
	// Commits holds the pull request's commit headlines, oldest first.
	Commits []string `json:"commits,omitempty"`
	Standing
	// Threads are existing GitHub review threads on this pull request. They are
	// read-only context and are never adopted into Comments or posted.
	Threads []Thread `json:"threads,omitempty"`
}

// Thread is an existing GitHub pull request review thread: the root inline
// comment and any replies on it.
type Thread struct {
	ID        string          `json:"id"`
	Path      string          `json:"path"`
	Line      int             `json:"line,omitempty"`
	StartLine int             `json:"startLine,omitempty"`
	Side      diff.Side       `json:"side,omitempty"`
	Resolved  bool            `json:"resolved,omitempty"`
	Outdated  bool            `json:"outdated,omitempty"`
	Comments  []ThreadComment `json:"comments"`
}

// ThreadComment is one comment in an existing GitHub review thread.
type ThreadComment struct {
	Author    string `json:"author"`
	Body      string `json:"body"`
	CreatedAt string `json:"createdAt,omitempty"`
}

// Inline reports whether the thread is active and anchored to a line of the
// current diff.
func (t Thread) Inline() bool {
	return !t.Outdated && !t.Resolved && t.Line > 0 && len(t.Comments) > 0
}

// Own reports whether the signed-in person opened the pull request.
func (pr PullRequest) Own() bool {
	return pr.Viewer != "" && strings.EqualFold(pr.Author, pr.Viewer)
}

// Closed reports whether the pull request is no longer open. An empty State,
// as from an older review.json, is treated as open.
func (pr PullRequest) Closed() bool {
	return pr.State != "" && pr.State != "OPEN"
}

// CommentOnlyReason says why GitHub allows only a comment review on this pull
// request, or "" when approve and request-changes are allowed.
func (pr PullRequest) CommentOnlyReason() string {
	switch {
	case pr.Own():
		return "you opened this pull request"
	case pr.State == "MERGED":
		return "this pull request is already merged"
	case pr.Closed():
		return "this pull request is closed"
	default:
		return ""
	}
}

// Standing is where a pull request stands on GitHub as last read: its state,
// what CI says about the head commit and who has approved it. It changes while
// a review is under way, so prguide reads it again before showing or posting.
type Standing struct {
	// State is OPEN, CLOSED or MERGED as GitHub last reported it.
	State string `json:"state,omitempty"`
	// IsDraft says the pull request is still a draft.
	IsDraft bool    `json:"isDraft,omitempty"`
	Checks  []Check `json:"checks,omitempty"`
	// ApprovedBy are the people whose latest review approves the pull request.
	ApprovedBy []string `json:"approvedBy,omitempty"`
	// Mergeable says GitHub would merge it as it stands, its required reviews
	// and checks included.
	Mergeable bool `json:"mergeable,omitempty"`
}

// ReadyToMerge says the pull request needs no more review: someone has
// approved it and GitHub would merge it now.
func (s Standing) ReadyToMerge() bool { return len(s.ApprovedBy) > 0 && s.Mergeable }

// Approval says in a sentence who has approved the pull request and whether
// it can merge, or "" when no one has approved it.
func (s Standing) Approval() string {
	if len(s.ApprovedBy) == 0 {
		return ""
	}
	who := strings.Join(s.ApprovedBy, ", ")
	if s.Mergeable {
		return fmt.Sprintf("Already approved by %s and ready to merge.", who)
	}
	return fmt.Sprintf("Already approved by %s.", who)
}

// Check is one CI check or commit status on the pull request's head commit.
// State is pass, fail, pending or skipped.
type Check struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// Step is one bundle of changes the reviewer looks at together.
type Step struct {
	Title       string        `json:"title"`
	Description string        `json:"description"`
	Context     []StepContext `json:"context,omitempty"`
	Changes     []Change      `json:"changes"`
	// Leftover marks the step SetPlan adds for what the plan put in no step.
	Leftover bool `json:"leftover,omitempty"`
}

// StepContext is one verified background fact about a step, such as where the
// changed code is called from or which test covers it.
type StepContext struct {
	Label string `json:"label"`
	Text  string `json:"text"`
}

// Change is a file in a step. No hunks means the whole file.
type Change struct {
	Path      string    `json:"path"`
	Hunks     []HunkRef `json:"hunks,omitempty"`
	Additions int       `json:"additions,omitempty"`
	Deletions int       `json:"deletions,omitempty"`
	Test      bool      `json:"test,omitempty"`
}

// HunkRef names a hunk by its 1-based number and carries its line ranges, so a
// viewer that splits the diff differently can still find it.
type HunkRef struct {
	Number int    `json:"number"`
	Old    [2]int `json:"old"`
	New    [2]int `json:"new"`
}

// Verdict is the outcome of independent verification on a candidate concern.
type Verdict string

// Verification outcomes for a candidate concern.
const (
	VerdictPending   Verdict = "pending"
	VerdictConfirmed Verdict = "confirmed"
	VerdictRefuted   Verdict = "refuted"
)

// Verification records whether a candidate concern held up under an
// independent check.
type Verification struct {
	Status   Verdict `json:"status"`
	Evidence string  `json:"evidence,omitempty"`
	Verifier string  `json:"verifier,omitempty"`
}

// VerifyPolicy decides which filed concerns require independent verification
// before drafting comments.
type VerifyPolicy struct {
	Enabled    bool
	Kinds      []string
	Severities []string
}

// Matches reports whether c requires verification under p.
func (p VerifyPolicy) Matches(c Concern) bool {
	if !p.Enabled || c.Refuted() {
		return false
	}
	kind := c.Kind
	if kind == "" {
		kind = "bug"
	}
	sev := c.Severity
	switch sev {
	case "":
		sev = "medium"
	case "nit":
		sev = "low"
	}
	return slices.Contains(p.Kinds, kind) && slices.Contains(p.Severities, sev)
}

// Concern is something the person reviewing should look hard at. It is never
// posted; a comment drafted from it is.
type Concern struct {
	ID   string    `json:"id"`
	Path string    `json:"path"`
	Line int       `json:"line"`
	Side diff.Side `json:"side"`
	Note string    `json:"note"`
	// Kind is bug, design or question; empty means bug.
	Kind     string `json:"kind,omitempty"`
	Severity string `json:"severity,omitempty"`
	// Blocking marks a high-severity merge blocker filed outside the chosen lenses.
	Blocking bool   `json:"blocking,omitempty"`
	Source   string `json:"source,omitempty"`
	Step     int    `json:"step,omitempty"`
	NoteID   string `json:"noteId,omitempty"`
	// Dismissed records why this concern was resolved without a review comment.
	// A dismissed concern stays out of the walkthrough unless Kept is true, in
	// which case it stays visible as a note for the person reviewing.
	Dismissed    string        `json:"dismissed,omitempty"`
	Kept         bool          `json:"kept,omitempty"`
	Verification *Verification `json:"verification,omitempty"`
}

// Refuted reports whether an independent check refuted the concern.
func (c Concern) Refuted() bool {
	return c.Verification != nil && c.Verification.Status == VerdictRefuted
}

// Confirmed reports whether an independent check confirmed the concern.
func (c Concern) Confirmed() bool {
	return c.Verification != nil && c.Verification.Status == VerdictConfirmed
}

// PendingVerification reports whether the concern is waiting for a verdict.
func (c Concern) PendingVerification() bool {
	return c.Verification != nil && c.Verification.Status == VerdictPending
}

// Coverage maps every changed file in the diff to the concerns filed on it or
// a short note saying why it is clean.
type Coverage map[string]FileCoverage

// FileCoverage records that one changed file was reviewed, either by naming
// the concerns filed on it or with a short clean note.
type FileCoverage struct {
	Concerns []string `json:"concerns,omitempty"`
	Note     string   `json:"note,omitempty"`
}

// UnmarshalJSON accepts a note string ("clean"), an array of concern IDs
// (["k1"]), or an object ({"concerns": [...], "note": "..."}).
func (fc *FileCoverage) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return fmt.Errorf("empty coverage entry")
	}
	switch trimmed[0] {
	case '"':
		var note string
		if err := json.Unmarshal(trimmed, &note); err != nil {
			return err
		}
		*fc = FileCoverage{Note: note}
		return nil
	case '[':
		var ids []string
		if err := json.Unmarshal(trimmed, &ids); err != nil {
			return err
		}
		*fc = FileCoverage{Concerns: ids}
		return nil
	case '{':
		type rawFileCoverage struct {
			Concerns []string `json:"concerns,omitempty"`
			Note     string   `json:"note,omitempty"`
		}
		var raw rawFileCoverage
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		*fc = FileCoverage(raw)
		return nil
	default:
		return fmt.Errorf("coverage entry must be a note string, an array of concern IDs, or an object")
	}
}

// Reviewer is the separate agent that reads the code for concerns, when the
// review has one. Done is set once it has filed everything it found.
type Reviewer struct {
	Harness string `json:"harness,omitempty"`
	Done    bool   `json:"done"`
}

// Comment is a review comment waiting to be posted.
type Comment struct {
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	Line      int       `json:"line"`
	StartLine int       `json:"startLine,omitempty"`
	Side      diff.Side `json:"side"`
	Body      string    `json:"body"`
	Author    string    `json:"author"`
	// Approved says the person has accepted this text. Only approved comments
	// are posted; the rest stay behind as drafts.
	Approved bool `json:"approved,omitempty"`
	// OffDiff says the comment sits outside GitHub's diff hunks, so submission
	// folds it into the review summary instead of posting it inline.
	OffDiff bool   `json:"offDiff,omitempty"`
	Step    int    `json:"step,omitempty"`
	NoteID  string `json:"noteId,omitempty"`
	// ConcernID links a comment drafted with --from back to its concern.
	ConcernID string `json:"concernId,omitempty"`
	// Origin is the viewer note this comment was adopted from, when the person
	// wrote it in the viewer. It outlives NoteID so a note is adopted once.
	Origin string `json:"origin,omitempty"`
}

// Plan is what the agent submits to group the diff into steps.
type Plan struct {
	Overview string     `json:"overview"`
	Steps    []PlanStep `json:"steps"`
}

// PlanStep is a step as the agent writes it, hunks by number.
type PlanStep struct {
	Title       string        `json:"title"`
	Description string        `json:"description"`
	Context     []StepContext `json:"context,omitempty"`
	Changes     []PlanChange  `json:"changes"`
}

// PlanChange is a file in a planned step; no hunks means the whole file.
type PlanChange struct {
	Path  string `json:"path"`
	Hunks []int  `json:"hunks"`
}

// SetPlan replaces the review's steps with plan. It refuses a plan that names
// something the diff does not have. Whatever the plan puts in no step goes in
// a last step of its own, so every change in the pull request is shown.
func (r *Review) SetPlan(plan Plan, files []diff.File) error {
	if r.Phase == Submitted {
		return fmt.Errorf("this review was already submitted: %s", r.ReviewURL)
	}
	if strings.TrimSpace(plan.Overview) == "" {
		return fmt.Errorf("the plan has no overview")
	}
	if len(plan.Steps) == 0 {
		return fmt.Errorf("the plan has no steps")
	}
	covered := map[string]map[int]bool{}
	steps := make([]Step, 0, len(plan.Steps))
	var problems []string
	for i, ps := range plan.Steps {
		name := fmt.Sprintf("step %d", i+1)
		if strings.TrimSpace(ps.Title) == "" {
			problems = append(problems, name+" has no title")
		}
		if len(ps.Changes) == 0 {
			problems = append(problems, name+" has no changes")
		}
		step := Step{Title: ps.Title, Description: ps.Description}
		for _, entry := range ps.Context {
			label := strings.TrimSpace(entry.Label)
			text := strings.TrimSpace(entry.Text)
			if label == "" || text == "" {
				problems = append(problems, name+": context entry needs both label and text")
				continue
			}
			step.Context = append(step.Context, StepContext{Label: label, Text: text})
		}
		for _, pc := range ps.Changes {
			file, ok := diff.Find(files, pc.Path)
			if !ok {
				problems = append(problems, fmt.Sprintf("%s: %s is not in the diff", name, pc.Path))
				continue
			}
			change, err := resolveChange(file, pc, covered)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v", name, err))
				continue
			}
			step.Changes = append(step.Changes, change)
		}
		steps = append(steps, step)
	}
	if len(problems) > 0 {
		return fmt.Errorf("the plan was not saved:\n  - %s", strings.Join(problems, "\n  - "))
	}
	if rest := uncovered(files, covered); len(rest) > 0 {
		steps = append(steps, Step{
			Title:       "Everything else",
			Description: "The changes the plan put in no step. They are here so the walkthrough shows the whole diff.",
			Changes:     rest,
			Leftover:    true,
		})
	}
	r.Overview = plan.Overview
	r.Steps = steps
	r.Current = 0
	r.Nits = false
	switch r.Phase {
	case "", Planning, Reviewing:
		r.Phase = Reviewing
	case WrapUp:
		r.Phase = Walkthrough
	}
	for i, c := range r.Concerns {
		r.Concerns[i].Step = r.StepAt(files, c.Path, c.Side, c.Line)
	}
	for i, c := range r.Comments {
		r.Comments[i].Step = r.StepAt(files, c.Path, c.Side, c.Line)
	}
	return nil
}

func diffFilePath(f diff.File) string {
	if f.Path != "" {
		return f.Path
	}
	return f.OldPath
}

func (r *Review) validateCoverage(coverage Coverage, files []diff.File) (Coverage, error) {
	concernByID := make(map[string]Concern, len(r.Concerns))
	activeByPath := map[string][]string{}
	for _, c := range r.Concerns {
		concernByID[c.ID] = c
		if !c.Refuted() && c.Dismissed == "" {
			activeByPath[c.Path] = append(activeByPath[c.Path], c.ID)
		}
	}
	known := make(map[string]bool, len(files))
	normalized := make(Coverage, len(files))
	var problems []string
	for _, f := range files {
		path := diffFilePath(f)
		known[path] = true
		entry, ok := coverage[path]
		if !ok {
			problems = append(problems, fmt.Sprintf("missing changed file: %s", path))
			continue
		}
		note := strings.TrimSpace(entry.Note)
		var ids []string
		listed := map[string]bool{}
		for _, rawID := range entry.Concerns {
			id := strings.TrimSpace(rawID)
			if id == "" {
				problems = append(problems, fmt.Sprintf("%s has an empty concern id", path))
				continue
			}
			c, exists := concernByID[id]
			if !exists {
				problems = append(problems, fmt.Sprintf("%s: no concern %s", path, id))
				continue
			}
			if c.Path != path {
				problems = append(problems, fmt.Sprintf("%s: concern %s is on %s, not %s", path, id, c.Path, path))
				continue
			}
			if !listed[id] {
				listed[id] = true
				ids = append(ids, id)
			}
		}
		if len(entry.Concerns) == 0 && note == "" {
			problems = append(problems, fmt.Sprintf("%s has no concerns or clean note", path))
			continue
		}
		var unlisted []string
		for _, id := range activeByPath[path] {
			if !listed[id] {
				unlisted = append(unlisted, id)
			}
		}
		if len(unlisted) > 0 {
			problems = append(problems, fmt.Sprintf("%s has filed concerns not listed in coverage: %s", path, strings.Join(unlisted, ", ")))
		}
		normalized[path] = FileCoverage{Concerns: ids, Note: note}
	}
	for _, path := range slices.Sorted(maps.Keys(coverage)) {
		if !known[path] {
			problems = append(problems, fmt.Sprintf("%s is not in the diff", path))
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("coverage manifest was not accepted:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return normalized, nil
}

// FinishReviewer validates coverage for a separate reviewer agent and marks it
// done. A reviewer may finish before the guide saves a plan, so steps are not
// required yet.
func (r *Review) FinishReviewer(coverage Coverage, files []diff.File) error {
	if r.Phase == Submitted {
		return fmt.Errorf("this review was already submitted: %s", r.ReviewURL)
	}
	normalized, err := r.validateCoverage(coverage, files)
	if err != nil {
		return err
	}
	r.Coverage = normalized
	r.Reviewer.Done = true
	return nil
}

func (r *Review) enterVerificationOrDrafting(policy VerifyPolicy) {
	if r.Phase != Reviewing {
		return
	}
	pending := 0
	for i := range r.Concerns {
		if !policy.Matches(r.Concerns[i]) {
			continue
		}
		if r.Concerns[i].Verification == nil {
			r.Concerns[i].Verification = &Verification{Status: VerdictPending}
		}
		if r.Concerns[i].PendingVerification() {
			pending++
		}
	}
	if pending > 0 {
		r.Phase = Verifying
	} else {
		r.Phase = Drafting
	}
}

// FinishReviewing validates coverage and moves a review from reviewing to
// verifying when policy selects candidate concerns to check, or straight to
// drafting otherwise. Calling it once verifying, drafting or walkthrough has
// begun leaves the phase as it is.
func (r *Review) FinishReviewing(coverage Coverage, files []diff.File, policy VerifyPolicy) error {
	if r.Phase == Submitted {
		return fmt.Errorf("this review was already submitted: %s", r.ReviewURL)
	}
	if r.Phase == Planning || len(r.Steps) == 0 {
		return fmt.Errorf("the review has no plan yet")
	}
	normalized, err := r.validateCoverage(coverage, files)
	if err != nil {
		return err
	}
	r.Coverage = normalized
	r.enterVerificationOrDrafting(policy)
	return nil
}

// AdvanceFromReviewer moves a two-agent review from reviewing to verifying or
// drafting once the separate reviewer has finished.
func (r *Review) AdvanceFromReviewer(policy VerifyPolicy) error {
	if r.Phase == Submitted {
		return fmt.Errorf("this review was already submitted: %s", r.ReviewURL)
	}
	if r.Phase == Planning || len(r.Steps) == 0 {
		return fmt.Errorf("the review has no plan yet")
	}
	if r.Reviewer.Harness != "" && !r.Reviewer.Done {
		return fmt.Errorf("%s is still reviewing: wait for it with `prguide concern list --wait`", r.Reviewer.Harness)
	}
	r.enterVerificationOrDrafting(policy)
	return nil
}

// RecordVerdict records a verifier's outcome for the concern with id. Once
// every candidate concern is settled, a review in verifying advances to
// drafting.
func (r *Review) RecordVerdict(id string, verdict Verdict, evidence, verifier string) (Concern, error) {
	if r.Phase == Submitted {
		return Concern{}, fmt.Errorf("this review was already submitted: %s", r.ReviewURL)
	}
	if verdict != VerdictConfirmed && verdict != VerdictRefuted {
		return Concern{}, fmt.Errorf("verdict must be confirmed or refuted")
	}
	evidence = strings.TrimSpace(evidence)
	if evidence == "" {
		return Concern{}, fmt.Errorf("verdict needs evidence explaining what was checked")
	}
	idx := slices.IndexFunc(r.Concerns, func(c Concern) bool { return c.ID == id })
	if idx < 0 {
		return Concern{}, fmt.Errorf("no concern %s", id)
	}
	r.Concerns[idx].Verification = &Verification{
		Status:   verdict,
		Evidence: evidence,
		Verifier: verifier,
	}
	if r.Phase == Verifying {
		settled, total := r.VerificationProgress()
		if settled == total {
			r.Phase = Drafting
		}
	}
	return r.Concerns[idx], nil
}

// ActiveConcerns returns the concerns that have not been refuted.
func (r *Review) ActiveConcerns() []Concern {
	active := make([]Concern, 0, len(r.Concerns))
	for _, c := range r.Concerns {
		if !c.Refuted() {
			active = append(active, c)
		}
	}
	return active
}

// PendingVerifications returns the candidate concerns still waiting for a
// verdict.
func (r *Review) PendingVerifications() []Concern {
	var pending []Concern
	for _, c := range r.Concerns {
		if c.PendingVerification() {
			pending = append(pending, c)
		}
	}
	return pending
}

// VerificationProgress reports how many candidate concerns have a verdict and
// how many candidate concerns exist in all.
func (r *Review) VerificationProgress() (settled, total int) {
	for _, c := range r.Concerns {
		if c.Verification == nil {
			continue
		}
		total++
		if c.Verification.Status != VerdictPending {
			settled++
		}
	}
	return settled, total
}

// UnaddressedConcerns returns the high- and medium-severity concerns that have
// neither a linked comment nor an explicit dismissal. Refuted concerns do not
// need drafting.
func (r *Review) UnaddressedConcerns() []Concern {
	linked := map[string]bool{}
	for _, c := range r.Comments {
		if c.ConcernID != "" {
			linked[c.ConcernID] = true
		}
	}
	var missing []Concern
	for _, c := range r.Concerns {
		if c.Refuted() {
			continue
		}
		if c.Severity != "high" && c.Severity != "medium" {
			continue
		}
		if linked[c.ID] || c.Dismissed != "" {
			continue
		}
		missing = append(missing, c)
	}
	return missing
}

// FinishDrafting moves a review from drafting to walkthrough once every high-
// and medium-severity concern has been turned into a comment, dismissed or
// removed. Calling it when already in the walkthrough is a no-op.
func (r *Review) FinishDrafting() error {
	if r.Phase == Submitted {
		return fmt.Errorf("this review was already submitted: %s", r.ReviewURL)
	}
	if r.Phase == Planning || len(r.Steps) == 0 {
		return fmt.Errorf("the review has no plan yet")
	}
	switch r.Phase {
	case Reviewing:
		if r.Reviewer.Harness != "" && !r.Reviewer.Done {
			return fmt.Errorf("%s is still reviewing: wait for it with `prguide concern list --wait`", r.Reviewer.Harness)
		}
		return fmt.Errorf("finish looking for concerns first")
	case Verifying:
		settled, total := r.VerificationProgress()
		return fmt.Errorf("verify candidate concerns first (%d of %d settled)", settled, total)
	case WrapUp:
		return fmt.Errorf("the review is already wrapping up")
	case Drafting:
		if unaddressed := r.UnaddressedConcerns(); len(unaddressed) > 0 {
			ids := make([]string, 0, len(unaddressed))
			for _, c := range unaddressed {
				ids = append(ids, fmt.Sprintf("%s (%s, %s:%d)", c.ID, c.Severity, c.Path, c.Line))
			}
			return fmt.Errorf("cannot finish drafting with unaddressed concerns:\n  - %s\nDraft a comment with `prguide comment add --from ID`, dismiss with `prguide concern dismiss ID --reason \"...\"`, or remove with `prguide concern rm ID`",
				strings.Join(ids, "\n  - "))
		}
		r.Phase = Walkthrough
	}
	return nil
}

// StartWrapUp moves the review to the wrap-up phase where the summary is
// written and the person decides how to submit.
func (r *Review) StartWrapUp() error {
	if len(r.Steps) == 0 {
		return fmt.Errorf("the review has no plan yet")
	}
	if r.Phase == Submitted {
		return fmt.Errorf("this review was already submitted: %s", r.ReviewURL)
	}
	r.Phase = WrapUp
	return nil
}

func resolveChange(file diff.File, pc PlanChange, covered map[string]map[int]bool) (Change, error) {
	if covered[file.Path] == nil {
		covered[file.Path] = map[int]bool{}
	}
	change := Change{Path: file.Path, Test: diff.IsTestFile(file.Path)}
	if len(pc.Hunks) == 0 {
		change.Additions, change.Deletions = file.Additions, file.Deletions
		for n := range file.Hunks {
			covered[file.Path][n+1] = true
		}
		covered[file.Path][0] = true
		return change, nil
	}
	for _, n := range pc.Hunks {
		if n < 1 || n > len(file.Hunks) {
			return Change{}, fmt.Errorf("%s has no hunk %d (it has %d)", file.Path, n, len(file.Hunks))
		}
		h := file.Hunks[n-1]
		add, del := h.Stats()
		change.Additions += add
		change.Deletions += del
		change.Hunks = append(change.Hunks, HunkRef{Number: n, Old: h.Old, New: h.New})
		covered[file.Path][n] = true
	}
	return change, nil
}

// uncovered returns the files and hunks that no step claimed.
func uncovered(files []diff.File, covered map[string]map[int]bool) []Change {
	var rest []Change
	for _, f := range files {
		seen := covered[f.Path]
		test := diff.IsTestFile(f.Path)
		if len(f.Hunks) == 0 {
			if seen == nil {
				rest = append(rest, Change{Path: f.Path, Test: test})
			}
			continue
		}
		change := Change{Path: f.Path, Test: test}
		for n, h := range f.Hunks {
			if !seen[n+1] {
				add, del := h.Stats()
				change.Additions += add
				change.Deletions += del
				change.Hunks = append(change.Hunks, HunkRef{Number: n + 1, Old: h.Old, New: h.New})
			}
		}
		switch len(change.Hunks) {
		case 0:
		case len(f.Hunks):
			rest = append(rest, Change{Path: f.Path, Additions: f.Additions, Deletions: f.Deletions, Test: test})
		default:
			rest = append(rest, change)
		}
	}
	return rest
}

func checkAnchor(files []diff.File, path string, side diff.Side, line int) error {
	file, ok := diff.Find(files, path)
	if !ok {
		return fmt.Errorf("%s is not in the diff", path)
	}
	if file.HunkAt(side, line) == 0 {
		return fmt.Errorf("%s:%d is not a line the diff shows on the %s side", path, line, sideName(side))
	}
	return nil
}

// CheckRange checks that path and lines name a valid location in the diff and
// reports whether the comment sits outside GitHub's diff hunks (off-diff). A
// start line of 0 means the comment sits on one line. GitHub accepts an inline
// range only when both ends sit inside the same hunk; anything else on a file
// in the diff is allowed as off-diff and folded into the review summary.
func CheckRange(files []diff.File, path string, side diff.Side, startLine, line int) (offDiff bool, err error) {
	file, ok := diff.Find(files, path)
	if !ok {
		return false, fmt.Errorf("%s is not in the diff", path)
	}
	if line <= 0 {
		return false, fmt.Errorf("line %d must be positive", line)
	}
	if startLine < 0 {
		return false, fmt.Errorf("start line %d must be positive", startLine)
	}
	if startLine != 0 && startLine >= line {
		return false, fmt.Errorf("start line %d is not before line %d", startLine, line)
	}
	endHunk := file.HunkAt(side, line)
	if endHunk == 0 {
		return true, nil
	}
	if startLine == 0 {
		return false, nil
	}
	startHunk := file.HunkAt(side, startLine)
	if startHunk == 0 || startHunk != endHunk {
		return true, nil
	}
	return false, nil
}

func sideName(side diff.Side) string {
	if side == diff.Old {
		return "old"
	}
	return "new"
}

// AddComment drafts a comment on a file in the diff and files it under the
// step that covers that line. Comments outside GitHub's diff hunks are kept as
// off-diff so submission can fold them into the review summary. One the person
// wrote is approved as written.
func (r *Review) AddComment(c Comment, files []diff.File) (Comment, error) {
	if strings.TrimSpace(c.Body) == "" {
		return Comment{}, fmt.Errorf("the comment has no body")
	}
	if c.Side == "" {
		c.Side = diff.New
	}
	concernIdx := -1
	if c.ConcernID != "" {
		concernIdx = slices.IndexFunc(r.Concerns, func(k Concern) bool { return k.ID == c.ConcernID })
		if concernIdx < 0 {
			return Comment{}, fmt.Errorf("no concern %s", c.ConcernID)
		}
	}
	offDiff, err := CheckRange(files, c.Path, c.Side, c.StartLine, c.Line)
	if err != nil {
		return Comment{}, err
	}
	if concernIdx >= 0 {
		r.Concerns[concernIdx].Dismissed = ""
		r.Concerns[concernIdx].Kept = false
	}
	r.LastID++
	c.ID = fmt.Sprintf("c%d", r.LastID)
	c.OffDiff = offDiff
	c.Step = r.StepAt(files, c.Path, c.Side, c.Line)
	c.Approved = c.Author == "user"
	r.Comments = append(r.Comments, c)
	return c, nil
}

// Approved returns the comments the person has accepted, which are the ones
// a submission posts.
func (r *Review) Approved() []Comment {
	var approved []Comment
	for _, c := range r.Comments {
		if c.Approved {
			approved = append(approved, c)
		}
	}
	return approved
}

// Concern returns the concern with id.
func (r *Review) Concern(id string) (Concern, error) {
	for _, c := range r.Concerns {
		if c.ID == id {
			return c, nil
		}
	}
	return Concern{}, fmt.Errorf("no concern %s", id)
}

// Depths are how hard a review can be asked to look, lightest first.
var Depths = []string{"quick", "standard", "deep"}

// ConcernKinds are what a concern can be about. A bug is something that could
// go wrong, design is how the change is shaped or named, and a question is
// something only the author can answer. The empty kind is a bug.
var ConcernKinds = []string{"", "bug", "design", "question"}

// ConcernSeverities are how urgently a concern needs attention.
var ConcernSeverities = []string{"", "high", "medium", "low", "nit"}

var builtinKindLens = map[string]string{
	"":         "bugs",
	"bug":      "bugs",
	"design":   "design",
	"question": "questions",
}

func allBuiltinLenses(lenses []string) bool {
	for _, lens := range lenses {
		if lens != "bugs" && lens != "design" && lens != "questions" {
			return false
		}
	}
	return true
}

// AddConcern records a concern on a line the diff shows, enforcing the
// review's chosen depth and lenses.
func (r *Review) AddConcern(c Concern, files []diff.File) (Concern, error) {
	if strings.TrimSpace(c.Note) == "" {
		return Concern{}, fmt.Errorf("the concern has no note")
	}
	if c.Side == "" {
		c.Side = diff.New
	}
	if !slices.Contains(ConcernKinds, c.Kind) {
		return Concern{}, fmt.Errorf("%q is not a kind of concern: use %s", c.Kind, strings.Join(ConcernKinds[1:], ", "))
	}
	if !slices.Contains(ConcernSeverities, c.Severity) {
		return Concern{}, fmt.Errorf("%q is not a severity: use high, medium, low", c.Severity)
	}
	if r.Depth == "quick" && c.Nit() {
		return Concern{}, fmt.Errorf("quick depth does not accept %s-severity concerns: drop it, or raise the severity if it should hold up the merge", c.Severity)
	}
	if c.Blocking && c.Severity != "high" {
		return Concern{}, fmt.Errorf("--blocking is only for high-severity merge blockers: pass --severity high or drop the concern")
	}
	if len(r.Lenses) > 0 && allBuiltinLenses(r.Lenses) {
		lens := builtinKindLens[c.Kind]
		if !slices.Contains(r.Lenses, lens) && !c.Blocking {
			kindName := c.Kind
			if kindName == "" {
				kindName = "bug"
			}
			return Concern{}, fmt.Errorf("%s concerns are outside this review's lenses (%s): drop it, or pass --blocking with --severity high if merging without knowing it would be a mistake",
				kindName, strings.Join(r.Lenses, ", "))
		}
	}
	if c.Kind == "bug" {
		c.Kind = ""
	}
	if err := checkAnchor(files, c.Path, c.Side, c.Line); err != nil {
		return Concern{}, err
	}
	r.LastID++
	c.ID = fmt.Sprintf("k%d", r.LastID)
	c.Step = r.StepAt(files, c.Path, c.Side, c.Line)
	r.Concerns = append(r.Concerns, c)
	return c, nil
}

// DismissConcern resolves a concern without drafting a comment for the author.
// By default a dismissed concern stays out of the walkthrough; keep leaves it
// visible inline as a note for the person reviewing.
func (r *Review) DismissConcern(id, reason string, keep bool) (Concern, error) {
	if r.Phase == Submitted {
		return Concern{}, fmt.Errorf("this review was already submitted: %s", r.ReviewURL)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Concern{}, fmt.Errorf("give a reason for dismissing %s", id)
	}
	for i := range r.Concerns {
		if r.Concerns[i].ID == id {
			r.Concerns[i].Dismissed = reason
			r.Concerns[i].Kept = keep
			return r.Concerns[i], nil
		}
	}
	return Concern{}, fmt.Errorf("no concern %s", id)
}

// RemoveConcern drops the concern with id and returns it.
func (r *Review) RemoveConcern(id string) (Concern, error) {
	for i, c := range r.Concerns {
		if c.ID == id {
			r.Concerns = slices.Delete(r.Concerns, i, i+1)
			if r.Phase == Verifying {
				settled, total := r.VerificationProgress()
				if settled == total {
					r.Phase = Drafting
				}
			}
			return c, nil
		}
	}
	return Concern{}, fmt.Errorf("no concern %s", id)
}

// StepAt returns the 1-based step number covering line on side of path, or 0
// when no step claims it.
func (r *Review) StepAt(files []diff.File, path string, side diff.Side, line int) int {
	file, _ := diff.Find(files, path)
	hunk := file.HunkAt(side, line)
	for i, s := range r.Steps {
		for _, ch := range s.Changes {
			if ch.Path != path {
				continue
			}
			if len(ch.Hunks) == 0 || slices.ContainsFunc(ch.Hunks, func(h HunkRef) bool { return h.Number == hunk }) {
				return i + 1
			}
		}
	}
	if hunk == 0 {
		if r.Current > 0 && r.Current <= len(r.Steps) && stepHasPath(r.Steps[r.Current-1], path) {
			return r.Current
		}
		return r.nearestStep(path, side, line)
	}
	return 0
}

func stepHasPath(s Step, path string) bool {
	return slices.ContainsFunc(s.Changes, func(ch Change) bool { return ch.Path == path })
}

func (r *Review) nearestStep(path string, side diff.Side, line int) int {
	bestStep, bestDist := 0, -1
	for i, s := range r.Steps {
		for _, ch := range s.Changes {
			if ch.Path != path {
				continue
			}
			if bestStep == 0 {
				bestStep = i + 1
			}
			for _, h := range ch.Hunks {
				span := h.New
				if side == diff.Old {
					span = h.Old
				}
				if span[1] == 0 {
					continue
				}
				dist := 0
				if line < span[0] {
					dist = span[0] - line
				} else if line > span[1] {
					dist = line - span[1]
				}
				if bestDist < 0 || dist < bestDist {
					bestStep, bestDist = i+1, dist
				}
			}
		}
	}
	return bestStep
}

// Comment returns the comment with id, or with that viewer note id.
func (r *Review) Comment(id string) (*Comment, error) {
	for i := range r.Comments {
		if r.Comments[i].ID == id || (id != "" && r.Comments[i].NoteID == id) {
			return &r.Comments[i], nil
		}
	}
	return nil, fmt.Errorf("no comment %s", id)
}

// RemoveComment drops the comment with id and returns it.
func (r *Review) RemoveComment(id string) (Comment, error) {
	c, err := r.Comment(id)
	if err != nil {
		return Comment{}, err
	}
	removed := *c
	r.Comments = slices.DeleteFunc(r.Comments, func(o Comment) bool { return o.ID == removed.ID })
	return removed, nil
}

// browsing reports whether the review has steps the person can move through.
func (r *Review) browsing() bool {
	return r.Phase == Reviewing || r.Phase == Verifying || r.Phase == Drafting || r.Phase == Walkthrough
}

// ShowsConcern reports whether a concern belongs on screen now. A concern
// shows only during its own step, so the person meets a few at a time and
// the overview stays clear. Refuted concerns stay hidden, and a nit stays
// folded away until the person asks for the step's nits.
func (r *Review) ShowsConcern(c Concern) bool {
	return !c.Hidden() && r.browsing() && r.Current > 0 && c.Step == r.Current && (r.Nits || !c.Nit())
}

// Hidden reports whether a concern was refuted or dismissed and should stay out
// of the walkthrough.
func (c Concern) Hidden() bool {
	return c.Refuted() || (c.Dismissed != "" && !c.Kept)
}

// Nit reports whether the concern is minor enough to fold away.
func (c Concern) Nit() bool {
	return c.Severity == "low" || c.Severity == "nit"
}

// ShowsComment is ShowsConcern for a comment. Every comment also shows at the
// wrap-up, where the person checks what goes out, and one the person wrote
// themselves never leaves the screen under them.
func (r *Review) ShowsComment(c Comment) bool {
	switch {
	case r.Phase == WrapUp || r.Phase == Submitted, c.Author == "user":
		return true
	default:
		return r.browsing() && r.Current > 0 && c.Step == r.Current
	}
}

// Go moves to a step: "overview", "next", "prev" or a step number.
func (r *Review) Go(target string) error {
	if len(r.Steps) == 0 {
		return fmt.Errorf("the review has no plan yet")
	}
	next := r.Current
	switch target {
	case "overview":
		next = 0
	case "next":
		next++
	case "prev":
		next--
	default:
		number, err := strconv.Atoi(target)
		if err != nil || number < 0 {
			return fmt.Errorf("%q is not overview, next, prev or a step number", target)
		}
		next = number
	}
	if next < 0 {
		return fmt.Errorf("already at the overview")
	}
	if next > len(r.Steps) {
		return fmt.Errorf("step %d is the last step; wrap up from here", len(r.Steps))
	}
	r.Current, r.Nits = next, false
	if r.Phase == WrapUp {
		r.Phase = Walkthrough
	}
	return nil
}
