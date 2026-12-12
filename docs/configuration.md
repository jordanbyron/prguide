# Configuration

`~/.config/prguide/config.toml` applies everywhere, and `.prguide/config.toml` overrides it for one repository.

```toml
remote = "origin"
editor = "nvim"            # default: $VISUAL, then $EDITOR, then vi

[roles]
guide = "claude"
reviewer = "codex"         # leave out and the guide reviews too
verifier = ""              # optional non-interactive harness for concern verification

[review]
lenses = ["bugs", "design", "questions"]  # what a review looks for by default
depth = "standard"         # quick, standard or deep
ask = true                 # false starts with the defaults and no questions
verify = "auto"            # auto (deep depth), always, or never
verify_kinds = ["bug"]     # concern kinds checked before drafting
verify_severity = ["high", "medium"]

[harnesses.claude]
command = ["claude", "--allowedTools", "Bash(prguide:*)", "--", "{prompt}"]
verify = ["claude", "-p", "--allowedTools", "Bash(prguide:*)", "--", "{prompt}"]

[harnesses.opus-careful]   # add as many as you like
command = ["claude", "--model", "opus", "{prompt}"]

[layout]
guide = "float"            # float over the viewer, or right, left, above, below
float = "right"            # the edge a floating pane sits against: right, left, bottom, top, or center
float_ratio = 45           # percent of the tab it covers from that edge
guide_ratio = 30           # percent of the tab, when the guide does not float
reviewer = "below"         # relative to the guide, or to the viewer when the guide floats
reviewer_ratio = 25
keep_reviewer = false      # true leaves the reviewer's pane open when it is done
editor = "float"           # float over the viewer, or right, left, above, below
editor_ratio = 45          # percent of the pane it splits, when it does not float
editor_beside = "viewer"   # or "guide", when neither floats

[viewer]
args = ["--mode", "split"] # extra arguments for hunk

[submit]
footer = ""                # appended to every summary
```

A harness is any command that takes a prompt. prguide replaces `{prompt}` with the role's brief.

## Two agents

One agent can do everything. You can also split the work so a second agent reads the code for problems while the first one guides you:

```sh
prguide start 1234 --guide claude --reviewer codex
```

The reviewer opens in a third pane, files its concerns with `prguide concern add`, and its pane closes when it is done. That leaves Hunk and the guide, which is the one you talk to. The guide plans the steps straight away, waits for the reviewer, then drafts comments from what it found. Set `[roles]` in config to make the pair the default.

## Concern verification

At `deep` depth, or when `verify = "always"` under `[review]`, candidate `high` and `medium` bug concerns enter a `verifying` phase before the guide drafts comments. Each candidate gets an isolated prompt from `prguide concern verify <id>` with only the file, line, diff hunk and claim, without the reviewer's reasoning. A separate subagent, or a non-interactive harness set under `[roles] verifier` and run through `prguide concern verify --all` in a temporary detached worktree, checks the code and hands in `prguide concern verdict <id> --confirmed|--refuted --evidence "..."`. Refuted concerns stay in `review.json` with their evidence, hidden from drafting and the viewer.
