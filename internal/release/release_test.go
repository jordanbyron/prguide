package release_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/release"
)

func TestBumpFor(t *testing.T) {
	cases := []struct {
		name     string
		current  string
		messages []string
		want     release.Bump
	}{
		{"nothing", "v0.1.0", []string{"chore: tidy", "docs: readme"}, release.None},
		{"fix", "v0.1.0", []string{"fix: handle empty diff"}, release.Patch},
		{"feat beats fix", "v0.1.0", []string{"fix: one", "feat(cli): two"}, release.Minor},
		{"breaking on 0.x bumps minor", "v0.2.0", []string{"feat!: change flag"}, release.Minor},
		{"breaking on 1.x bumps major", "v1.2.0", []string{"feat!: change flag"}, release.Major},
		{"breaking footer", "v1.2.0", []string{"feat: change\n\nBREAKING CHANGE: flag removed"}, release.Major},
		{"squash body bullets", "v0.1.0", []string{"Update stuff (#4)\n\n* fix: one\n* feat: two"}, release.Minor},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, release.BumpFor(tc.current, tc.messages))
		})
	}
}

func TestNext(t *testing.T) {
	cases := []struct {
		name    string
		current string
		bump    release.Bump
		want    string
		wantErr bool
	}{
		{"patch", "v0.1.0", release.Patch, "v0.1.1", false},
		{"minor", "v0.1.2", release.Minor, "v0.2.0", false},
		{"major", "v1.2.3", release.Major, "v2.0.0", false},
		{"none", "v1.2.3", release.None, "v1.2.3", false},
		{"invalid", "0.1.0", release.Patch, "", true},
		{"prerelease suffix", "v1.0.0-rc1", release.Patch, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := release.Next(tc.current, tc.bump)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestPullRequestMissingLabel(t *testing.T) {
	cases := []struct {
		name string
		pr   release.PullRequest
		want string
	}{
		{"already labeled", release.PullRequest{Title: "feat: add", LabelNames: []string{"enhancement"}}, ""},
		{"from title feat", release.PullRequest{Title: "feat(cli): add version"}, "enhancement"},
		{"from title fix", release.PullRequest{Title: "fix: nil pointer"}, "bug"},
		{"from commits when title has no prefix", release.PullRequest{
			Title:          "Polish notes",
			CommitSubjects: []string{"docs: clarify", "fix: crash"},
		}, "bug"},
		{"chore needs no label", release.PullRequest{Title: "chore: bump deps"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, tc.pr.MissingLabel())
		})
	}
}

func TestPullRequestNumbers(t *testing.T) {
	messages := []string{
		"feat: add version (#12)\n\nbody",
		"Merge pull request #15 from jordanbyron/fix-it\n\nfix: bug",
		"feat: duplicate (#12)",
		"chore: direct commit",
	}
	require.Equal(t, []int{12, 15}, release.PullRequestNumbers(messages))
}

func TestParsePullRequest(t *testing.T) {
	raw := `{"number":7,"title":"feat: version","labels":[{"name":"ready"}],"commits":[{"messageHeadline":"feat: version"}]}`
	pr, err := release.ParsePullRequest([]byte(raw))
	require.NoError(t, err)
	require.Equal(t, release.PullRequest{
		Number:         7,
		Title:          "feat: version",
		LabelNames:     []string{"ready"},
		CommitSubjects: []string{"feat: version"},
	}, pr)
}

func TestBumpFormula(t *testing.T) {
	url := release.ArchiveURL("v0.1.0")
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

	t.Run("renders a new formula when empty", func(t *testing.T) {
		got, err := release.BumpFormula("", url, sha)
		require.NoError(t, err)
		require.Contains(t, got, "class Prguide < Formula")
		require.Contains(t, got, `url "`+url+`"`)
		require.Contains(t, got, `sha256 "`+sha+`"`)
		require.Contains(t, got, "github.com/jordanbyron/prguide/internal/cli.stampedVersion=v#{version}")
	})

	t.Run("updates url and sha256 in an existing formula", func(t *testing.T) {
		initial := release.RenderFormula(url, sha)
		nextURL := release.ArchiveURL("v0.2.0")
		nextSHA := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		got, err := release.BumpFormula(initial, nextURL, nextSHA)
		require.NoError(t, err)
		require.Contains(t, got, `url "`+nextURL+`"`)
		require.Contains(t, got, `sha256 "`+nextSHA+`"`)
		require.NotContains(t, got, sha)
	})

	t.Run("rejects a formula missing url or sha256", func(t *testing.T) {
		_, err := release.BumpFormula("class Prguide < Formula\nend\n", url, sha)
		require.Error(t, err)
	})
}

func TestParseArgs(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		want    release.Options
		wantErr bool
	}{
		{"default", nil, release.Options{}, false},
		{"dry run", []string{"--dry-run"}, release.Options{DryRun: true}, false},
		{"formula", []string{"--formula", "v0.1.0"}, release.Options{FormulaTag: "v0.1.0"}, false},
		{"conflict", []string{"--dry-run", "--formula", "v0.1.0"}, release.Options{}, true},
		{"extra arg", []string{"stable"}, release.Options{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := release.ParseArgs(tc.args)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

type fakeShell struct {
	calls []string
	reply func(name string, args []string) (string, error)
}

func (f *fakeShell) Run(name string, args ...string) (string, error) {
	f.calls = append(f.calls, strings.Join(append([]string{name}, args...), " "))
	return f.reply(name, args)
}

type fakeCI struct {
	signed []string
	onSign func(commit string) error
}

func (f *fakeCI) SignOff(commit string) error {
	f.signed = append(f.signed, commit)
	if f.onSign != nil {
		return f.onSign(commit)
	}
	return nil
}

func TestCutDryRunFirstRelease(t *testing.T) {
	sh := &fakeShell{reply: func(name string, args []string) (string, error) {
		cmd := strings.Join(append([]string{name}, args...), " ")
		switch {
		case cmd == "git fetch --quiet --tags origin":
			return "", nil
		case cmd == "git rev-parse HEAD":
			return "abc1234567890", nil
		case cmd == "git tag --list v* --sort=-v:refname":
			return "", nil
		case strings.HasPrefix(cmd, "git log "):
			return "feat: initial release (#1)\x00", nil
		case strings.HasPrefix(cmd, "gh pr view 1 "):
			return `{"number":1,"title":"feat: initial release","labels":[],"commits":[]}`, nil
		default:
			return "", errors.New("unexpected: " + cmd)
		}
	}}
	var out bytes.Buffer
	err := release.Cut(sh, &fakeCI{}, &out, release.Options{DryRun: true})
	require.NoError(t, err)
	require.Contains(t, out.String(), "would label #1 enhancement")
	require.Contains(t, out.String(), "would release v0.1.0: the first release, and move jordanbyron/homebrew-tap to it")
}

func TestCutNothingToRelease(t *testing.T) {
	sh := &fakeShell{reply: func(name string, args []string) (string, error) {
		cmd := strings.Join(append([]string{name}, args...), " ")
		switch {
		case cmd == "git fetch --quiet --tags origin":
			return "", nil
		case cmd == "git rev-parse HEAD":
			return "abc1234567890", nil
		case cmd == "git branch --show-current":
			return "main", nil
		case cmd == "git status --porcelain":
			return "", nil
		case cmd == "git rev-parse origin/main":
			return "abc1234567890", nil
		case cmd == "git tag --list v* --sort=-v:refname":
			return "v0.1.0", nil
		case strings.HasPrefix(cmd, "git log "):
			return "docs: typo\x00", nil
		default:
			return "", errors.New("unexpected: " + cmd)
		}
	}}
	var out bytes.Buffer
	err := release.Cut(sh, &fakeCI{}, &out, release.Options{})
	require.NoError(t, err)
	require.Equal(t, "nothing to release since v0.1.0\n", out.String())
}

func TestCutFullReleaseSignsOffAndUpdatesTap(t *testing.T) {
	signed := false
	var tapDir string
	sh := &fakeShell{reply: func(name string, args []string) (string, error) {
		cmd := strings.Join(append([]string{name}, args...), " ")
		switch {
		case cmd == "git fetch --quiet --tags origin",
			cmd == "git status --porcelain",
			cmd == "git tag --annotate v0.2.0 --message v0.2.0 abc1234567890",
			cmd == "git push --quiet origin v0.2.0",
			cmd == "gh pr edit 2 --add-label enhancement":
			return "", nil
		case cmd == "git rev-parse HEAD", cmd == "git rev-parse origin/main":
			return "abc1234567890", nil
		case cmd == "git branch --show-current":
			return "main", nil
		case cmd == "git tag --list v* --sort=-v:refname":
			return "v0.1.0", nil
		case strings.HasPrefix(cmd, "git log "):
			return "feat: add version (#2)\x00", nil
		case strings.HasPrefix(cmd, "gh api repos/{owner}/{repo}/commits/abc1234567890/status"):
			if signed {
				return "success", nil
			}
			return "", nil
		case strings.HasPrefix(cmd, "gh pr view 2 "):
			return `{"number":2,"title":"feat: add version","labels":[],"commits":[]}`, nil
		case strings.HasPrefix(cmd, "gh release create v0.2.0 "):
			return "https://github.com/jordanbyron/prguide/releases/tag/v0.2.0", nil
		case name == "curl":
			return "", nil
		case name == "shasum":
			return "deadbeef00000000000000000000000000000000000000000000000000000000  source.tar.gz", nil
		case strings.HasPrefix(cmd, "gh repo clone jordanbyron/homebrew-tap "):
			tapDir = args[3]
			return "", os.MkdirAll(tapDir, 0o755)
		case name == "git" && len(args) >= 2 && args[0] == "-C":
			return "", nil
		default:
			return "", errors.New("unexpected: " + cmd)
		}
	}}
	ci := &fakeCI{onSign: func(string) error {
		signed = true
		return nil
	}}
	var out bytes.Buffer
	err := release.Cut(sh, ci, &out, release.Options{})
	require.NoError(t, err)
	require.Equal(t, []string{"abc1234567890"}, ci.signed)
	require.Contains(t, out.String(), "https://github.com/jordanbyron/prguide/releases/tag/v0.2.0")
	require.Contains(t, out.String(), "jordanbyron/homebrew-tap now installs v0.2.0")
	require.NotEmpty(t, tapDir)
	_, err = os.Stat(filepath.Join(tapDir, release.FormulaPath))
	require.True(t, os.IsNotExist(err), "tap clone should be cleaned up")
}
