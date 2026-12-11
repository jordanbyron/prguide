// Package voice gathers review comments a person has already posted, so an
// agent drafting for them can write the way they do.
package voice

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// Runner runs gh.
type Runner interface {
	Run(ctx context.Context, dir, name string, args ...string) ([]byte, error)
}

const (
	pullRequestsToRead = 12
	samplesToKeep      = 40
)

// Collect returns a Markdown sample of the inline review comments the
// signed-in person left on other people's recent pull requests.
func Collect(ctx context.Context, gh Runner, dir string) (string, error) {
	out, err := gh.Run(ctx, dir, "gh", "api", "user", "--jq", ".login")
	if err != nil {
		return "", fmt.Errorf("asking GitHub who you are: %w", err)
	}
	login := strings.TrimSpace(string(out))

	query := url.Values{
		"q":        {fmt.Sprintf("type:pr reviewed-by:%s -author:%s", login, login)},
		"sort":     {"updated"},
		"per_page": {fmt.Sprint(pullRequestsToRead)},
	}
	out, err = gh.Run(ctx, dir, "gh", "api", "search/issues?"+query.Encode())
	if err != nil {
		return "", fmt.Errorf("finding pull requests you reviewed: %w", err)
	}
	var found struct {
		Items []struct {
			PullRequest struct {
				URL string `json:"url"`
			} `json:"pull_request"`
		} `json:"items"`
	}
	if err := json.Unmarshal(out, &found); err != nil {
		return "", fmt.Errorf("reading the pull requests you reviewed: %w", err)
	}

	var samples []string
	for _, item := range found.Items {
		if len(samples) >= samplesToKeep {
			break
		}
		if item.PullRequest.URL == "" {
			continue
		}
		out, err := gh.Run(ctx, dir, "gh", "api", item.PullRequest.URL+"/comments?per_page=100")
		if err != nil {
			continue
		}
		var comments []struct {
			Body string `json:"body"`
			User struct {
				Login string `json:"login"`
			} `json:"user"`
		}
		if err := json.Unmarshal(out, &comments); err != nil {
			continue
		}
		for _, c := range comments {
			if c.User.Login == login && strings.TrimSpace(c.Body) != "" && len(samples) < samplesToKeep {
				samples = append(samples, strings.TrimSpace(c.Body))
			}
		}
	}
	if len(samples) == 0 {
		return "", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Review comments %s posted on recent pull requests:\n", login)
	for _, s := range samples {
		fmt.Fprintf(&b, "\n---\n\n%s\n", s)
	}
	return b.String(), nil
}
