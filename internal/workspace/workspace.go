// Package workspace lays out the .prguide folder inside a repository: one
// folder per review holding its saved state, its diff and a worktree checked
// out at the pull request's head.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Folder is the name of the folder prguide keeps inside a repository.
const Folder = ".prguide"

// Runner runs git.
type Runner interface {
	Run(ctx context.Context, dir, name string, args ...string) ([]byte, error)
}

// Workspace is a repository's .prguide folder.
type Workspace struct {
	Root string
}

// Review is one review's folder.
type Review struct {
	Dir string
}

// Locate finds the .prguide folder of the repository holding dir without
// creating it, for commands that only read. A git worktree shares its main
// checkout's folder.
func Locate(ctx context.Context, git Runner, dir string) (Workspace, error) {
	out, err := git.Run(ctx, dir, "git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return Workspace{}, fmt.Errorf("finding the repository: %w", err)
	}
	common := strings.TrimSpace(string(out))
	if filepath.Base(common) != ".git" {
		return Workspace{Root: filepath.Join(common, Folder)}, nil
	}
	return Workspace{Root: filepath.Join(filepath.Dir(common), Folder)}, nil
}

// Open is Locate for commands that write: it makes sure the folder exists.
// The folder ignores itself with its own .gitignore, so the repository's
// files are never touched.
func Open(ctx context.Context, git Runner, dir string) (Workspace, error) {
	ws, err := Locate(ctx, git, dir)
	if err != nil {
		return Workspace{}, err
	}
	root := ws.Root
	if err := os.MkdirAll(root, 0o755); err != nil {
		return Workspace{}, fmt.Errorf("creating %s: %w", root, err)
	}
	ignore := filepath.Join(root, ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, fs.ErrNotExist) {
		if err := os.WriteFile(ignore, []byte("*\n"), 0o644); err != nil {
			return Workspace{}, fmt.Errorf("writing %s: %w", ignore, err)
		}
	}
	return Workspace{Root: root}, nil
}

// Review returns the folder for pull request number.
func (w Workspace) Review(number int) Review {
	return Review{Dir: filepath.Join(w.Root, "reviews", strconv.Itoa(number))}
}

// Config is the repository's own config file.
func (w Workspace) Config() string { return filepath.Join(w.Root, "config.toml") }

// Prompts is where the repository's prompt overrides live.
func (w Workspace) Prompts() string { return filepath.Join(w.Root, "prompts") }

// Voice is the saved sample of the person's past review comments.
func (w Workspace) Voice() string { return filepath.Join(w.Root, "voice.md") }

// Workspace returns the .prguide folder this review sits in.
func (r Review) Workspace() Workspace {
	return Workspace{Root: filepath.Dir(filepath.Dir(r.Dir))}
}

// Worktree is the checkout of the pull request's head.
func (r Review) Worktree() string { return filepath.Join(r.Dir, "worktree") }

// VerifyDir holds temporary detached worktrees created for verification runs.
func (r Review) VerifyDir() string { return filepath.Join(r.Dir, "verify") }

// Diff is the saved diff the plan and comments are checked against.
func (r Review) Diff() string { return filepath.Join(r.Dir, "pr.diff") }

// Drafts holds the files the editor opens.
func (r Review) Drafts() string { return filepath.Join(r.Dir, "drafts") }

// Extension holds the viewer extension written out for this review.
func (r Review) Extension() string { return filepath.Join(r.Dir, "extension") }

// Session is where a review keeps the id a launcher such as agent-inbox knows
// it by.
func (r Review) Session() string { return filepath.Join(r.Dir, "session") }

// Refusals is the JSONL log of commands prguide refused an agent.
func (r Review) Refusals() string { return filepath.Join(r.Dir, "refusals.jsonl") }

// Number is the pull request the review is of.
func (r Review) Number() string { return filepath.Base(r.Dir) }

// BySession returns the review that was started under the session id.
func (w Workspace) BySession(id string) (Review, bool) {
	saved, _ := filepath.Glob(filepath.Join(w.Root, "reviews", "*", "session"))
	for _, path := range saved {
		if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) == id {
			return Review{Dir: filepath.Dir(path)}, true
		}
	}
	return Review{}, false
}

// Find returns the review a command should act on: the one $PRGUIDE_REVIEW
// names, or the one whose folder holds dir, which is where an agent started
// in the worktree finds itself.
func Find(getenv func(string) string, dir string) (Review, error) {
	if env := getenv("PRGUIDE_REVIEW"); env != "" {
		abs, err := filepath.Abs(env)
		if err != nil {
			return Review{}, fmt.Errorf("reading PRGUIDE_REVIEW: %w", err)
		}
		return Review{Dir: abs}, nil
	}
	for d := dir; ; d = filepath.Dir(d) {
		if filepath.Base(filepath.Dir(d)) == "reviews" && filepath.Base(filepath.Dir(filepath.Dir(d))) == Folder {
			return Review{Dir: d}, nil
		}
		if d == filepath.Dir(d) {
			return Review{}, errors.New("not inside a review: run this from a review's worktree, set PRGUIDE_REVIEW, or pass --pr")
		}
	}
}

// Checkout fetches the pull request and its base branch from remote, checks
// the head out in the review's worktree and returns the commit the diff
// starts from: the merge base, which is what GitHub diffs against.
//
// Once a pull request is merged with a merge commit its head is already in
// the base branch and the merge base is the head itself, so mergeCommit, when
// given, supplies the base branch as it stood before the merge.
func (r Review) Checkout(ctx context.Context, git Runner, remote string, number int, baseRef, headSHA, mergeCommit string) (string, error) {
	repo := filepath.Dir(r.Workspace().Root)
	headRef := fmt.Sprintf("refs/prguide/%d/head", number)
	baseRefLocal := fmt.Sprintf("refs/prguide/%d/base", number)
	_, err := git.Run(ctx, repo, "git", "fetch", "--quiet", "--force", remote,
		fmt.Sprintf("+refs/pull/%d/head:%s", number, headRef),
		fmt.Sprintf("+refs/heads/%s:%s", baseRef, baseRefLocal))
	if err != nil {
		return "", fmt.Errorf("fetching the pull request: %w", err)
	}
	if headSHA == "" {
		headSHA = headRef
	}
	out, err := git.Run(ctx, repo, "git", "merge-base", baseRefLocal, headSHA)
	if err != nil {
		return "", fmt.Errorf("finding where the pull request branched: %w", err)
	}
	base := strings.TrimSpace(string(out))
	if resolved, err := git.Run(ctx, repo, "git", "rev-parse", headSHA); err == nil && mergeCommit != "" && strings.TrimSpace(string(resolved)) == base {
		if out, err := git.Run(ctx, repo, "git", "merge-base", mergeCommit+"^1", headSHA); err == nil {
			base = strings.TrimSpace(string(out))
		}
	}

	if _, statErr := os.Stat(r.Worktree()); statErr == nil {
		if _, err := git.Run(ctx, r.Worktree(), "git", "checkout", "--quiet", "--detach", headSHA); err != nil {
			return "", fmt.Errorf("updating the worktree: %w", err)
		}
		return base, nil
	}
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		return "", fmt.Errorf("creating %s: %w", r.Dir, err)
	}
	if _, err := git.Run(ctx, repo, "git", "worktree", "add", "--quiet", "--detach", r.Worktree(), headSHA); err != nil {
		return "", fmt.Errorf("creating the worktree: %w", err)
	}
	return base, nil
}

// SaveDiff writes the diff between base and head beside the review.
func (r Review) SaveDiff(ctx context.Context, git Runner, base, head string) (string, error) {
	out, err := git.Run(ctx, r.Worktree(), "git", "-c", "core.quotePath=false", "diff",
		"--no-color", "--no-ext-diff", "--find-renames", "--src-prefix=a/", "--dst-prefix=b/", base, head)
	if err != nil {
		return "", fmt.Errorf("reading the diff: %w", err)
	}
	if err := os.WriteFile(r.Diff(), out, 0o644); err != nil {
		return "", fmt.Errorf("saving the diff: %w", err)
	}
	return string(out), nil
}

// CreateScratchWorktree checks out headSHA into a fresh detached git worktree
// under the review's verify directory so verification never dirties Worktree.
func (r Review) CreateScratchWorktree(ctx context.Context, git Runner, label, headSHA string) (string, error) {
	repo := filepath.Dir(r.Workspace().Root)
	if headSHA == "" {
		headSHA = "HEAD"
	}
	if err := os.MkdirAll(r.VerifyDir(), 0o755); err != nil {
		return "", fmt.Errorf("creating %s: %w", r.VerifyDir(), err)
	}
	dir, err := os.MkdirTemp(r.VerifyDir(), label+"-*")
	if err != nil {
		return "", fmt.Errorf("creating scratch worktree dir: %w", err)
	}
	if err := os.Remove(dir); err != nil {
		return "", fmt.Errorf("preparing scratch worktree path: %w", err)
	}
	if _, err := git.Run(ctx, repo, "git", "worktree", "add", "--quiet", "--detach", dir, headSHA); err != nil {
		return "", fmt.Errorf("creating scratch worktree: %w", err)
	}
	return dir, nil
}

// RemoveScratchWorktree deletes a temporary detached worktree created by
// CreateScratchWorktree.
func (r Review) RemoveScratchWorktree(ctx context.Context, git Runner, dir string) error {
	repo := filepath.Dir(r.Workspace().Root)
	var removeErr error
	if _, err := git.Run(ctx, repo, "git", "worktree", "remove", "--force", dir); err != nil {
		removeErr = fmt.Errorf("removing scratch worktree: %w", err)
	}
	if err := os.RemoveAll(dir); err != nil && removeErr == nil {
		removeErr = fmt.Errorf("removing %s: %w", dir, err)
	}
	return removeErr
}

// Remove deletes the review's worktree, refs and folder.
func (r Review) Remove(ctx context.Context, git Runner) error {
	repo := filepath.Dir(r.Workspace().Root)
	if entries, err := os.ReadDir(r.VerifyDir()); err == nil {
		for _, e := range entries {
			_, _ = git.Run(ctx, repo, "git", "worktree", "remove", "--force", filepath.Join(r.VerifyDir(), e.Name()))
		}
	}
	if _, err := os.Stat(r.Worktree()); err == nil {
		if _, err := git.Run(ctx, repo, "git", "worktree", "remove", "--force", r.Worktree()); err != nil {
			return fmt.Errorf("removing the worktree: %w", err)
		}
	}
	number := filepath.Base(r.Dir)
	for _, ref := range []string{"head", "base"} {
		// A missing ref is already what this wants.
		_, _ = git.Run(ctx, repo, "git", "update-ref", "-d", fmt.Sprintf("refs/prguide/%s/%s", number, ref))
	}
	if err := os.RemoveAll(r.Dir); err != nil {
		return fmt.Errorf("removing %s: %w", r.Dir, err)
	}
	return nil
}
