// Command release cuts a prguide release from main and updates the Homebrew
// tap; bin/release runs it. See CONTRIBUTING.md.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jordanbyron/prguide/internal/release"
)

type shell struct{}

func (shell) Run(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// mainCI checks a commit in a scratch worktree, so a session moving the
// maintainer's checkout can't change what is tested or what gets signed off.
type mainCI struct{ sh shell }

func (c mainCI) SignOff(commit string) error {
	ws, err := release.OpenWorkspace(c.sh)
	if err != nil {
		return err
	}
	defer ws.Close()
	if err := ws.Reset(commit); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(os.Stderr, "%.7s is not signed off; running bin/ci on it\n", commit)
	ci := exec.Command(filepath.Join(ws.Dir(), "bin", "ci"), "--no-signoff")
	ci.Stdout, ci.Stderr = os.Stderr, os.Stderr
	if err := ci.Run(); err != nil {
		return fmt.Errorf("running bin/ci: %w", err)
	}
	signoff := exec.Command("gh", "signoff", "--commit", commit)
	signoff.Dir, signoff.Stdout, signoff.Stderr = ws.Dir(), os.Stderr, os.Stderr
	if err := signoff.Run(); err != nil {
		return fmt.Errorf("signing off: %w", err)
	}
	return nil
}

func main() {
	opts, err := release.ParseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := release.Cut(shell{}, mainCI{}, os.Stdout, opts); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
