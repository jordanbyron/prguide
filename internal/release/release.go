package release

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// SignoffContext is the GitHub commit status context gh-signoff writes.
const SignoffContext = "signoff"

// Options holds the flags bin/release takes.
type Options struct {
	DryRun     bool
	FormulaTag string
}

// ParseArgs reads bin/release's command-line flags.
func ParseArgs(args []string) (Options, error) {
	var opts Options
	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&opts.DryRun, "dry-run", false, "show what would be released without changing anything")
	fs.StringVar(&opts.FormulaTag, "formula", "", "only update the Homebrew tap formula for this tag")
	if err := fs.Parse(args); err != nil {
		return Options{}, fmt.Errorf("parsing flags: %w", err)
	}
	if fs.NArg() > 0 {
		return Options{}, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if opts.DryRun && opts.FormulaTag != "" {
		return Options{}, errors.New("--dry-run cannot be combined with --formula")
	}
	return opts, nil
}

// Shell runs a command and returns its trimmed standard output.
type Shell interface {
	Run(name string, args ...string) (string, error)
}

// CI runs bin/ci on commit and, if every step passes, sets its signoff status.
type CI interface {
	SignOff(commit string) error
}

// GitWorkspace is a detached worktree of origin/main beside the maintainer's
// checkout, so signing off a commit cannot race with changes in the working tree.
type GitWorkspace struct {
	sh  Shell
	dir string
}

// OpenWorkspace fetches origin and adds a worktree at origin/main; Close removes it.
func OpenWorkspace(sh Shell) (*GitWorkspace, error) {
	if _, err := sh.Run("git", "fetch", "--quiet", "--tags", "origin"); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "prguide-release")
	if err != nil {
		return nil, fmt.Errorf("making a worktree directory: %w", err)
	}
	if _, err := sh.Run("git", "worktree", "add", "--detach", "--quiet", dir, "origin/main"); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return &GitWorkspace{sh: sh, dir: dir}, nil
}

// Dir is the worktree's directory.
func (w *GitWorkspace) Dir() string { return w.dir }

// Reset moves the worktree to commit.
func (w *GitWorkspace) Reset(commit string) error {
	_, err := w.sh.Run("git", "-C", w.dir, "reset", "--hard", "--quiet", commit)
	return err
}

// Close removes the worktree.
func (w *GitWorkspace) Close() {
	_, _ = w.sh.Run("git", "worktree", "remove", "--force", w.dir)
	_ = os.RemoveAll(w.dir)
}

// Cut releases main's HEAD as the next tag, or with DryRun says what it would do.
func Cut(sh Shell, ci CI, out io.Writer, opts Options) error {
	if opts.FormulaTag != "" {
		return UpdateTap(sh, out, opts.FormulaTag)
	}
	if _, err := sh.Run("git", "fetch", "--quiet", "--tags", "origin"); err != nil {
		return err
	}
	// Everything after this names head rather than HEAD, since bin/ci can run
	// for minutes and another session may move the checkout meanwhile.
	head, err := sh.Run("git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if !opts.DryRun {
		if err := checkReleasable(sh, head); err != nil {
			return err
		}
	}

	last, err := latestTag(sh)
	if err != nil {
		return err
	}
	rangeSpec := head
	if last != "" {
		rangeSpec = last + ".." + head
	}
	log, err := sh.Run("git", "log", rangeSpec, "--format=%B%x00")
	if err != nil {
		return err
	}
	messages := strings.Split(log, "\x00")

	tag, reason := FirstVersion, "the first release"
	if last != "" {
		bump := BumpFor(last, messages)
		if bump == None {
			_, err := fmt.Fprintf(out, "nothing to release since %s\n", last)
			return err
		}
		if tag, err = Next(last, bump); err != nil {
			return err
		}
		reason = fmt.Sprintf("%s bump over %s", bump, last)
	}

	if !opts.DryRun {
		if err := signOff(sh, ci, head); err != nil {
			return err
		}
	}
	if err := labelPullRequests(sh, out, messages, opts.DryRun); err != nil {
		return err
	}
	if opts.DryRun {
		_, err := fmt.Fprintf(out, "would release %s: %s, and move %s to it\n", tag, reason, TapRepo)
		return err
	}
	if err := publish(sh, out, tag, head, last); err != nil {
		return err
	}
	if err := UpdateTap(sh, out, tag); err != nil {
		return fmt.Errorf("%s is released but brew still installs the last one; finish with bin/release --formula %s: %w", tag, tag, err)
	}
	return nil
}

func latestTag(sh Shell) (string, error) {
	tags, err := sh.Run("git", "tag", "--list", "v*", "--sort=-v:refname")
	if err != nil {
		return "", err
	}
	last, _, _ := strings.Cut(tags, "\n")
	return last, nil
}

func checkReleasable(sh Shell, head string) error {
	branch, err := sh.Run("git", "branch", "--show-current")
	if err != nil {
		return err
	}
	if branch != "main" {
		return fmt.Errorf("release from main, not %s", branch)
	}
	if status, err := sh.Run("git", "status", "--porcelain"); err != nil || status != "" {
		return errors.Join(err, errors.New("commit or discard your changes first: the working tree is dirty"))
	}
	if remote, err := sh.Run("git", "rev-parse", "origin/main"); err != nil || remote != head {
		return errors.Join(err, errors.New("pull first: HEAD is not origin/main"))
	}
	return nil
}

// signOff makes sure head has its own green signoff, running bin/ci when it has none.
func signOff(sh Shell, ci CI, head string) error {
	// A squash merge makes a new commit, so the PR's signoff doesn't carry over.
	if signed, err := headSignedOff(sh, head); err != nil || signed {
		return err
	}
	if err := ci.SignOff(head); err != nil {
		return fmt.Errorf("fix main before releasing: %.7s did not pass: %w", head, err)
	}
	if signed, err := headSignedOff(sh, head); err != nil || signed {
		return err
	}
	return fmt.Errorf("bin/ci passed on %.7s but left no green %s status", head, SignoffContext)
}

func headSignedOff(sh Shell, head string) (bool, error) {
	state, err := sh.Run("gh", "api", "repos/{owner}/{repo}/commits/"+head+"/status",
		"--jq", `[.statuses[] | select(.context == "`+SignoffContext+`")][0].state // ""`)
	return state == "success", err
}

func labelPullRequests(sh Shell, out io.Writer, messages []string, dryRun bool) error {
	for _, number := range PullRequestNumbers(messages) {
		n := strconv.Itoa(number)
		data, err := sh.Run("gh", "pr", "view", n, "--json", PullRequestFields)
		if err != nil {
			return err
		}
		pr, err := ParsePullRequest([]byte(data))
		if err != nil {
			return err
		}
		label := pr.MissingLabel()
		switch {
		case label == "":
		case dryRun:
			if _, err := fmt.Fprintf(out, "would label #%d %s\n", number, label); err != nil {
				return err
			}
		default:
			if _, err := sh.Run("gh", "pr", "edit", n, "--add-label", label); err != nil {
				return err
			}
		}
	}
	return nil
}

func publish(sh Shell, out io.Writer, tag, head, last string) error {
	if _, err := sh.Run("git", "tag", "--annotate", tag, "--message", tag, head); err != nil {
		return err
	}
	if _, err := sh.Run("git", "push", "--quiet", "origin", tag); err != nil {
		_, _ = sh.Run("git", "tag", "--delete", tag)
		return fmt.Errorf("pushing %s, so the local tag is deleted again: %w", tag, err)
	}
	args := []string{"release", "create", tag, "--generate-notes", "--verify-tag"}
	if last != "" {
		args = append(args, "--notes-start-tag", last)
	}
	url, err := sh.Run("gh", args...)
	if err != nil {
		return fmt.Errorf("%s is pushed but has no release; finish with gh %s: %w", tag, strings.Join(args, " "), err)
	}
	_, err = fmt.Fprintln(out, url)
	return err
}
