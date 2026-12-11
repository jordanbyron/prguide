// Package pull talks to GitHub through gh: it reads a pull request and posts
// the finished review.
package pull

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/jordanbyron/prguide/internal/diff"
	"github.com/jordanbyron/prguide/internal/review"
)

// Runner runs gh.
type Runner interface {
	Run(ctx context.Context, dir, name string, args ...string) ([]byte, error)
	RunInput(ctx context.Context, dir string, stdin []byte, name string, args ...string) ([]byte, error)
}

// Fetch reads the pull request that ref names: a number, a URL or a branch.
func Fetch(ctx context.Context, gh Runner, dir, ref string) (review.PullRequest, error) {
	out, err := gh.Run(ctx, dir, "gh", "pr", "view", ref, "--json",
		"number,title,body,author,url,baseRefName,headRefName,headRefOid,mergeCommit,commits,"+standingFields)
	if err != nil {
		return review.PullRequest{}, fmt.Errorf("reading the pull request: %w", err)
	}
	var raw struct {
		Number      int
		Title       string
		Body        string
		URL         string
		BaseRefName string
		HeadRefName string
		HeadRefOid  string
		Author      struct{ Login string }
		MergeCommit struct{ Oid string }
		Commits     []struct{ MessageHeadline string }
		standing
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return review.PullRequest{}, fmt.Errorf("reading the pull request: %w", err)
	}
	repo, err := repoOf(raw.URL)
	if err != nil {
		return review.PullRequest{}, err
	}
	var commits []string
	for _, c := range raw.Commits {
		if headline := strings.TrimSpace(c.MessageHeadline); headline != "" {
			commits = append(commits, headline)
		}
	}
	pr := review.PullRequest{
		Repo: repo, Number: raw.Number, Title: raw.Title, Body: raw.Body, URL: raw.URL,
		Author: raw.Author.Login, BaseRef: raw.BaseRefName, HeadRef: raw.HeadRefName, HeadSHA: raw.HeadRefOid,
		MergeCommit: raw.MergeCommit.Oid, Commits: commits, Standing: raw.read(),
	}
	if login, err := gh.Run(ctx, dir, "gh", "api", "user", "--jq", ".login"); err == nil {
		pr.Viewer = strings.TrimSpace(string(login))
	}
	return pr, nil
}

// standingFields are the fields of gh pr view's JSON that standing reads.
const standingFields = "statusCheckRollup,latestReviews,mergeStateStatus,state,isDraft"

// standing is how GitHub reports where a pull request stands. The rollup
// lists check runs and commit statuses: a check run has a name, a status and
// a conclusion, and a commit status has a context and a state.
type standing struct {
	StatusCheckRollup []struct {
		Name       string
		Context    string
		Status     string
		Conclusion string
		State      string
	}
	LatestReviews []struct {
		Author struct{ Login string }
		State  string
	}
	MergeStateStatus string
	State            string
	IsDraft          bool
}

func (r standing) read() review.Standing {
	s := review.Standing{
		State:   r.State,
		IsDraft: r.IsDraft,
		Checks:  r.checks(),
	}
	for _, rv := range r.LatestReviews {
		if rv.State == "APPROVED" {
			s.ApprovedBy = append(s.ApprovedBy, rv.Author.Login)
		}
	}
	// CLEAN and HAS_HOOKS can merge with everything passing, UNSTABLE with a
	// check that is not required failing. GitHub reports UNKNOWN until it has
	// worked the answer out, which counts as not mergeable.
	switch r.MergeStateStatus {
	case "CLEAN", "HAS_HOOKS", "UNSTABLE":
		s.Mergeable = true
	}
	return s
}

func (r standing) checks() []review.Check {
	var checks []review.Check
	for _, c := range r.StatusCheckRollup {
		check := review.Check{Name: c.Name, State: "pending"}
		result := c.Conclusion
		if c.Context != "" {
			check.Name, result = c.Context, c.State
		}
		switch result {
		case "SUCCESS":
			check.State = "pass"
		case "NEUTRAL", "SKIPPED":
			check.State = "skipped"
		case "FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE", "STALE": //nolint:misspell // CANCELLED is how GitHub spells it
			check.State = "fail"
		}
		checks = append(checks, check)
	}
	return checks
}

// Stand reads where the pull request stands on GitHub now: its checks and
// who has approved it.
func Stand(ctx context.Context, gh Runner, dir string, pr review.PullRequest) (review.Standing, error) {
	out, err := gh.Run(ctx, dir, "gh", "pr", "view", pr.URL, "--json", standingFields)
	if err != nil {
		return review.Standing{}, fmt.Errorf("reading the checks and approvals: %w", err)
	}
	var raw standing
	if err := json.Unmarshal(out, &raw); err != nil {
		return review.Standing{}, fmt.Errorf("reading the checks and approvals: %w", err)
	}
	return raw.read(), nil
}

const reviewThreadsQuery = `query($owner: String!, $repo: String!, $number: Int!, $after: String) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $number) {
      reviewThreads(first: 100, after: $after) {
        pageInfo {
          hasNextPage
          endCursor
        }
        nodes {
          id
          path
          line
          originalLine
          startLine
          originalStartLine
          diffSide
          isResolved
          isOutdated
          comments(first: 100) {
            nodes {
              author { login }
              body
              createdAt
            }
          }
        }
      }
    }
  }
}`

type reviewThreadNode struct {
	ID                string
	Path              string
	Line              *int
	OriginalLine      *int
	StartLine         *int
	OriginalStartLine *int
	DiffSide          string
	IsResolved        bool
	IsOutdated        bool
	Comments          struct {
		Nodes []struct {
			Author    *struct{ Login string }
			Body      string
			CreatedAt string
		}
	}
}

// Threads reads existing inline review threads on pr from GitHub, including
// replies and outdated or resolved threads.
func Threads(ctx context.Context, gh Runner, dir string, pr review.PullRequest) ([]review.Thread, error) {
	owner, repo, ok := strings.Cut(pr.Repo, "/")
	if !ok || owner == "" || repo == "" {
		return nil, fmt.Errorf("reading the review threads: %q is not owner/repo", pr.Repo)
	}
	var threads []review.Thread
	var after string
	for {
		args := []string{
			"api", "graphql",
			"-f", "query=" + reviewThreadsQuery,
			"-f", "owner=" + owner,
			"-f", "repo=" + repo,
			"-F", fmt.Sprintf("number=%d", pr.Number),
		}
		if after != "" {
			args = append(args, "-f", "after="+after)
		}
		out, err := gh.Run(ctx, dir, "gh", args...)
		if err != nil {
			return nil, fmt.Errorf("reading the review threads: %w", err)
		}
		var resp struct {
			Data struct {
				Repository struct {
					PullRequest struct {
						ReviewThreads struct {
							PageInfo struct {
								HasNextPage bool
								EndCursor   string
							}
							Nodes []reviewThreadNode
						}
					}
				}
			}
			Errors []struct {
				Message string
			}
		}
		if err := json.Unmarshal(out, &resp); err != nil {
			return nil, fmt.Errorf("reading the review threads: %w", err)
		}
		if len(resp.Errors) > 0 {
			return nil, fmt.Errorf("reading the review threads: %s", resp.Errors[0].Message)
		}
		page := resp.Data.Repository.PullRequest.ReviewThreads
		for _, node := range page.Nodes {
			if thread, ok := parseThread(node); ok {
				threads = append(threads, thread)
			}
		}
		if !page.PageInfo.HasNextPage || page.PageInfo.EndCursor == "" {
			break
		}
		after = page.PageInfo.EndCursor
	}
	return threads, nil
}

func parseThread(node reviewThreadNode) (review.Thread, bool) {
	comments := make([]review.ThreadComment, 0, len(node.Comments.Nodes))
	for _, c := range node.Comments.Nodes {
		body := strings.TrimSpace(c.Body)
		if body == "" {
			continue
		}
		author := "ghost"
		if c.Author != nil && c.Author.Login != "" {
			author = c.Author.Login
		}
		comments = append(comments, review.ThreadComment{
			Author:    author,
			Body:      body,
			CreatedAt: c.CreatedAt,
		})
	}
	if len(comments) == 0 {
		return review.Thread{}, false
	}
	side := diff.New
	if node.DiffSide == string(diff.Old) {
		side = diff.Old
	}
	outdated := node.IsOutdated
	var line, startLine int
	if node.Line != nil && *node.Line > 0 {
		line = *node.Line
		if node.StartLine != nil && *node.StartLine > 0 && *node.StartLine < line {
			startLine = *node.StartLine
		}
	} else {
		outdated = true
		if node.OriginalLine != nil && *node.OriginalLine > 0 {
			line = *node.OriginalLine
			if node.OriginalStartLine != nil && *node.OriginalStartLine > 0 && *node.OriginalStartLine < line {
				startLine = *node.OriginalStartLine
			}
		}
	}
	return review.Thread{
		ID:        node.ID,
		Path:      node.Path,
		Line:      line,
		StartLine: startLine,
		Side:      side,
		Resolved:  node.IsResolved,
		Outdated:  outdated,
		Comments:  comments,
	}, true
}

func repoOf(prURL string) (string, error) {
	u, err := url.Parse(prURL)
	if err != nil {
		return "", fmt.Errorf("reading the pull request URL %q: %w", prURL, err)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return "", fmt.Errorf("the pull request URL %q names no repository", prURL)
	}
	return parts[0] + "/" + parts[1], nil
}

// Events are the ways GitHub lets a review conclude, by the name a person
// types for each.
var Events = map[string]string{
	"approve":         "APPROVE",
	"comment":         "COMMENT",
	"request-changes": "REQUEST_CHANGES",
}

// Event returns GitHub's API event name for event, or an error when event is
// unknown or not allowed on pr.
func Event(pr review.PullRequest, event string) (string, error) {
	apiEvent, ok := Events[event]
	if !ok {
		return "", fmt.Errorf("%q is not approve, comment or request-changes", event)
	}
	if event != "comment" {
		if reason := pr.CommentOnlyReason(); reason != "" {
			return "", fmt.Errorf("only a comment review is allowed because %s", reason)
		}
	}
	return apiEvent, nil
}

// Submission is the body gh sends to GitHub's create-review endpoint.
type Submission struct {
	CommitID string              `json:"commit_id"`
	Event    string              `json:"event"`
	Body     string              `json:"body"`
	Comments []SubmissionComment `json:"comments"`
}

// SubmissionComment is one inline comment of a Submission.
type SubmissionComment struct {
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Side      string `json:"side"`
	StartLine int    `json:"start_line,omitempty"`
	StartSide string `json:"start_side,omitempty"`
	Body      string `json:"body"`
}

// NewSubmission builds what would be posted for r, concluding with event.
// Comments the person has not approved are left out, and approved off-diff
// comments are folded into the review body instead of sent inline.
func NewSubmission(r *review.Review, event, footer string) (Submission, error) {
	apiEvent, err := Event(r.PR, event)
	if err != nil {
		return Submission{}, err
	}
	sub := Submission{CommitID: r.PR.HeadSHA, Event: apiEvent, Comments: []SubmissionComment{}}
	var offDiff []review.Comment
	for _, c := range r.Approved() {
		if c.OffDiff {
			offDiff = append(offDiff, c)
			continue
		}
		sc := SubmissionComment{Path: c.Path, Line: c.Line, Side: string(c.Side), Body: c.Body}
		if c.StartLine != 0 {
			sc.StartLine, sc.StartSide = c.StartLine, string(c.Side)
		}
		sub.Comments = append(sub.Comments, sc)
	}
	var parts []string
	if summary := strings.TrimSpace(r.Summary); summary != "" {
		parts = append(parts, summary)
	}
	if len(offDiff) > 0 {
		parts = append(parts, formatOffDiff(offDiff))
	}
	if trimmedFooter := strings.TrimSpace(footer); trimmedFooter != "" {
		parts = append(parts, trimmedFooter)
	}
	sub.Body = strings.Join(parts, "\n\n")
	if sub.Body == "" && apiEvent != "APPROVE" {
		return Submission{}, fmt.Errorf("a %s review needs a summary", event)
	}
	return sub, nil
}

func formatOffDiff(comments []review.Comment) string {
	var b strings.Builder
	b.WriteString("### Comments outside the diff")
	for _, c := range comments {
		fmt.Fprintf(&b, "\n\n**`%s`**", commentLocation(c))
		if c.Side == diff.Old {
			b.WriteString(" (old)")
		}
		fmt.Fprintf(&b, "\n\n%s", strings.TrimSpace(c.Body))
	}
	return b.String()
}

func commentLocation(c review.Comment) string {
	if c.StartLine != 0 {
		return fmt.Sprintf("%s:%d-%d", c.Path, c.StartLine, c.Line)
	}
	return fmt.Sprintf("%s:%d", c.Path, c.Line)
}

// Post sends the submission and returns the URL of the review it created.
func Post(ctx context.Context, gh Runner, dir string, pr review.PullRequest, sub Submission) (string, error) {
	payload, err := json.Marshal(sub)
	if err != nil {
		return "", fmt.Errorf("encoding the review: %w", err)
	}
	out, err := gh.RunInput(ctx, dir, payload, "gh", "api", "--method", "POST",
		fmt.Sprintf("repos/%s/pulls/%d/reviews", pr.Repo, pr.Number), "--input", "-")
	if err != nil {
		return "", fmt.Errorf("posting the review: %w", err)
	}
	var created struct {
		HTMLURL string `json:"html_url"`
	}
	if err := json.Unmarshal(out, &created); err != nil {
		return "", fmt.Errorf("reading GitHub's reply: %w", err)
	}
	return created.HTMLURL, nil
}

// RemoteRepo reads owner/name from a git remote's URL, or "" when the URL
// does not end in one.
func RemoteRepo(remote string) string {
	remote = strings.TrimSuffix(strings.TrimSuffix(remote, "/"), ".git")
	// git@host:owner/name has no slash before the owner.
	if i := strings.LastIndex(remote, ":"); i >= 0 && !strings.Contains(remote[:i], "/") {
		remote = remote[:i] + "/" + remote[i+1:]
	}
	parts := strings.Split(remote, "/")
	if len(parts) < 3 || parts[len(parts)-1] == "" || parts[len(parts)-2] == "" {
		return ""
	}
	return parts[len(parts)-2] + "/" + parts[len(parts)-1]
}
