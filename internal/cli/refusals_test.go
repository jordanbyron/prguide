package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/jordanbyron/prguide/internal/cli"
	"github.com/jordanbyron/prguide/internal/review"
)

func TestAgentRefusalsAreLogged(t *testing.T) {
	h := newHarness(t)
	logPath := filepath.Join(h.dir, review.RefusalsFile)

	h.env["PRGUIDE_AGENT"] = "1"
	h.env["PRGUIDE_ROLE"] = "guide"
	h.env["PRGUIDE_HARNESS"] = "claude"

	badPlan := `{"overview":"o","steps":[{"title":"Two","description":"d","changes":[{"path":"a.go","hunks":[3]}]}]}`
	_, err := h.run(badPlan, "plan", "set")
	require.ErrorContains(t, err, "a.go has no hunk 3")

	// Status reports the refusal count even before steps exist.
	require.Contains(t, h.must("", "status"), "refusals: 1\n")

	// A succeeding agent command adds nothing to the refusal log.
	h.must(plan, "plan", "set")

	h.env["PRGUIDE_ROLE"] = "reviewer"
	h.env["PRGUIDE_HARNESS"] = "codex"
	_, err = h.run("", "concern", "add", "--file", "b.go", "--line", "40", "--note", "off diff")
	require.ErrorContains(t, err, "b.go:40 is not a line the diff shows")

	// Flag validation failures from Cobra are recorded too.
	_, err = h.run("", "concern", "add", "--note", "missing location")
	require.ErrorContains(t, err, "required flag(s)")

	// Missing role/harness env vars are omitted cleanly from the JSONL entry.
	delete(h.env, "PRGUIDE_ROLE")
	delete(h.env, "PRGUIDE_HARNESS")
	_, err = h.run("x", "comment", "add", "--file", "missing.go", "--line", "40")
	require.ErrorContains(t, err, "missing.go is not in the diff")

	raw, err := os.ReadFile(logPath)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	require.Len(t, lines, 4)

	var records []review.Refusal
	for _, line := range lines {
		var rec review.Refusal
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		require.False(t, rec.At.IsZero())
		records = append(records, rec)
	}

	require.Equal(t, review.Planning, records[0].Phase)
	require.Equal(t, "plan set", records[0].Command)
	require.Equal(t, "guide", records[0].Role)
	require.Equal(t, "claude", records[0].Harness)
	require.Contains(t, records[0].Error, "a.go has no hunk 3")

	require.Equal(t, review.Walkthrough, records[1].Phase)
	require.Equal(t, "concern add", records[1].Command)
	require.Equal(t, "reviewer", records[1].Role)
	require.Equal(t, "codex", records[1].Harness)
	require.Contains(t, records[1].Error, "b.go:40 is not a line the diff shows")

	require.Equal(t, review.Walkthrough, records[2].Phase)
	require.Equal(t, "concern add", records[2].Command)
	require.Contains(t, records[2].Error, "required flag(s)")

	require.Equal(t, review.Walkthrough, records[3].Phase)
	require.Equal(t, "comment add", records[3].Command)
	require.Empty(t, records[3].Role)
	require.Empty(t, records[3].Harness)
	require.NotContains(t, lines[3], `"role"`)
	require.NotContains(t, lines[3], `"harness"`)

	require.Contains(t, h.must("", "status"), "refusals: 4\n")
}

func TestHumanAndViewerErrorsAreNotLogged(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		args []string
	}{
		{
			name: "human with PRGUIDE_AGENT unset",
			args: []string{"comment", "add", "--file", "missing.go", "--line", "40"},
		},
		{
			name: "viewer with PRGUIDE_VIEWER=1",
			env:  map[string]string{"PRGUIDE_VIEWER": "1"},
			args: []string{"step", "show", "99"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.must(plan, "plan", "set")
			maps.Copy(h.env, tc.env)

			_, err := h.run("body", tc.args...)
			require.Error(t, err)
			require.NoFileExists(t, filepath.Join(h.dir, review.RefusalsFile))
			require.NotContains(t, h.must("", "status"), "refusals:")
		})
	}
}

func TestRefusalLoggingNeverMasksErrors(t *testing.T) {
	t.Run("outside any review", func(t *testing.T) {
		dir := t.TempDir()
		var out bytes.Buffer
		env := map[string]string{"PRGUIDE_AGENT": "1", "XDG_CONFIG_HOME": t.TempDir()}
		app := &cli.App{
			Run:    noPrograms{t: t},
			Getenv: func(k string) string { return env[k] },
			Dir:    dir, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
		}
		err := app.Execute(context.Background(), []string{"concern", "add", "--file", "a.go", "--line", "1", "--note", "x"})
		require.ErrorContains(t, err, "not inside a review")
		require.Empty(t, out.String())
		require.NoDirExists(t, filepath.Join(dir, ".prguide"))
	})

	t.Run("missing review directory", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), ".prguide", "reviews", "99")
		var out bytes.Buffer
		env := map[string]string{"PRGUIDE_AGENT": "1", "PRGUIDE_REVIEW": missing, "XDG_CONFIG_HOME": t.TempDir()}
		app := &cli.App{
			Run:    noPrograms{t: t},
			Getenv: func(k string) string { return env[k] },
			Dir:    t.TempDir(), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
		}
		err := app.Execute(context.Background(), []string{"status"})
		require.ErrorContains(t, err, "no review in")
		require.Empty(t, out.String())
		require.NoDirExists(t, missing)
	})

	t.Run("unwritable refusals log", func(t *testing.T) {
		h := newHarness(t)
		h.must(plan, "plan", "set")
		require.NoError(t, os.Mkdir(filepath.Join(h.dir, review.RefusalsFile), 0o755))

		h.env["PRGUIDE_AGENT"] = "1"
		out, err := h.run("x", "comment", "add", "--file", "missing.go", "--line", "40")
		require.ErrorContains(t, err, "missing.go is not in the diff")
		require.Empty(t, out)
	})
}

func TestRefusalsCommand(t *testing.T) {
	t.Run("single review", func(t *testing.T) {
		h := newHarness(t)
		require.Equal(t, "No refusals recorded.\n", h.must("", "refusals"))

		h.env["PRGUIDE_AGENT"] = "1"
		h.env["PRGUIDE_ROLE"] = "guide"
		h.env["PRGUIDE_HARNESS"] = "claude"
		_, err := h.run(`{"overview":"","steps":[]}`, "plan", "set")
		require.Error(t, err)
		_, err = h.run("", "wrapup")
		require.Error(t, err)
		delete(h.env, "PRGUIDE_AGENT")

		out := h.must("", "refusals")
		require.Contains(t, out, "planning  guide/claude  plan set  the plan has no overview")
		require.Contains(t, out, "planning  guide/claude  wrapup  the review has no plan yet")

		limited := strings.TrimSpace(h.must("", "refusals", "--limit", "1"))
		require.Len(t, strings.Split(limited, "\n"), 1)
		require.Contains(t, limited, "wrapup")

		var decoded []review.Refusal
		require.NoError(t, json.Unmarshal([]byte(h.must("", "refusals", "--json")), &decoded))
		require.Len(t, decoded, 2)
		require.Equal(t, "plan set", decoded[0].Command)
		require.Equal(t, "wrapup", decoded[1].Command)
	})

	t.Run("across reviews in repository", func(t *testing.T) {
		root := t.TempDir()
		r7 := filepath.Join(root, ".prguide", "reviews", "7")
		r12 := filepath.Join(root, ".prguide", "reviews", "12")
		require.NoError(t, os.MkdirAll(r7, 0o755))
		require.NoError(t, os.MkdirAll(r12, 0o755))

		t1 := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
		t2 := time.Date(2026, 4, 1, 10, 5, 0, 0, time.UTC)
		t3 := time.Date(2026, 4, 1, 10, 10, 0, 0, time.UTC)
		require.NoError(t, review.Store{Dir: r12}.RecordRefusal(review.Refusal{
			At: t2, Phase: review.Walkthrough, Command: "concern add", Role: "reviewer", Harness: "codex", Error: "bad line",
		}))
		require.NoError(t, review.Store{Dir: r7}.RecordRefusal(review.Refusal{
			At: t1, Phase: review.Planning, Command: "plan set", Role: "guide", Harness: "claude", Error: "bad hunk",
		}))
		require.NoError(t, review.Store{Dir: r7}.RecordRefusal(review.Refusal{
			At: t3, Phase: review.WrapUp, Command: "submit", Role: "guide", Harness: "claude", Error: "submitting needs the person",
		}))

		var out bytes.Buffer
		env := map[string]string{"XDG_CONFIG_HOME": t.TempDir()}
		app := &cli.App{
			Run:    scripted{root: root},
			Getenv: func(k string) string { return env[k] },
			Dir:    root, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
		}
		require.NoError(t, app.Execute(context.Background(), []string{"refusals"}))
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		require.Len(t, lines, 3)
		require.Contains(t, lines[0], "#7  2026-04-01T10:00:00Z  planning  guide/claude  plan set  bad hunk")
		require.Contains(t, lines[1], "#12  2026-04-01T10:05:00Z  walkthrough  reviewer/codex  concern add  bad line")
		require.Contains(t, lines[2], "#7  2026-04-01T10:10:00Z  wrapup  guide/claude  submit  submitting needs the person")
	})
}

type launchScript struct {
	root     string
	rexCalls [][]string
}

func (s *launchScript) Run(_ context.Context, _, name string, args ...string) ([]byte, error) {
	switch {
	case name == "git" && args[0] == "rev-parse" && args[1] == "--path-format=absolute":
		return []byte(filepath.Join(s.root, ".git")), nil
	case name == "git" && args[0] == "remote":
		return []byte("git@github.com:acme/widgets.git\n"), nil
	case name == "git" && args[0] == "fetch":
		return nil, nil
	case name == "git" && args[0] == "merge-base":
		return []byte("base123\n"), nil
	case name == "git" && args[0] == "rev-parse":
		return []byte("head456\n"), nil
	case name == "git" && args[0] == "worktree":
		return nil, os.MkdirAll(args[len(args)-2], 0o755)
	case name == "git" && len(args) >= 3 && args[2] == "diff":
		return []byte(patch), nil
	case name == "gh" && args[0] == "pr":
		return []byte(`{"number":9,"title":"Fix it","url":"https://github.com/acme/widgets/pull/9","baseRefName":"main","headRefName":"fix","headRefOid":"head456","author":{"login":"sam"}}`), nil
	case name == "gh" && args[0] == "api" && args[1] == "graphql":
		return []byte(`{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":{"hasNextPage":false,"endCursor":""},"nodes":[]}}}}}`), nil
	case name == "rex":
		s.rexCalls = append(s.rexCalls, append([]string{name}, args...))
		if slices.Contains(args, "session.float_block") {
			return []byte(`{"layer_id":"layer-1"}`), nil
		}
		if args[0] == "api" {
			return []byte(`{}`), nil
		}
		return []byte(`{"block_ids":["block-1"]}`), nil
	}
	return nil, fmt.Errorf("%s %v is not scripted", name, args)
}

func (s *launchScript) RunInput(ctx context.Context, dir string, _ []byte, name string, args ...string) ([]byte, error) {
	return s.Run(ctx, dir, name, args...)
}

func TestStartSetsAgentRoleAndHarnessEnv(t *testing.T) {
	root := t.TempDir()
	runner := &launchScript{root: root}
	var out bytes.Buffer
	env := map[string]string{"XDG_CONFIG_HOME": t.TempDir(), "PATH": "/usr/bin"}
	app := &cli.App{
		Run: runner, Getenv: func(k string) string { return env[k] },
		Dir: root, Self: "/usr/local/bin/prguide",
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
	}

	err := app.Execute(context.Background(), []string{
		"start", "9", "--guide", "claude", "--reviewer", "codex", "--lens", "bugs", "--depth", "quick",
	})
	require.NoError(t, err, out.String())

	var guideCall, reviewerCall string
	for _, call := range runner.rexCalls {
		joined := strings.Join(call, " ")
		if strings.Contains(joined, "--label Guide") {
			guideCall = joined
		}
		if strings.Contains(joined, "--label Reviewer") {
			reviewerCall = joined
		}
	}
	require.Contains(t, guideCall, "PRGUIDE_AGENT=1")
	require.Contains(t, guideCall, "PRGUIDE_ROLE=guide")
	require.Contains(t, guideCall, "PRGUIDE_HARNESS=claude")

	require.Contains(t, reviewerCall, "PRGUIDE_AGENT=1")
	require.Contains(t, reviewerCall, "PRGUIDE_ROLE=reviewer")
	require.Contains(t, reviewerCall, "PRGUIDE_HARNESS=codex")
}
