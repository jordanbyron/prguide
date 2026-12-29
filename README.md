# prguide

Hand `prguide` a pull request and it opens a guided review in a new Rex tab. Hunk shows the diff. An agent beside it plans the review as a series of steps, flags what deserves a hard look, and drafts comments in your voice. You read, edit and approve the ones you want, in Hunk or by telling the agent. Nothing reaches GitHub until you confirm.

```sh
prguide start 1234
```

![A review from the overview to the confirm dialog](docs/images/walkthrough.gif)

## Install

You need:

- [Rex](https://www.superlogical.com/rex/), since the review runs in Rex panes
- [Hunk](https://hunk.dev) 0.25 or newer, `brew install hunk`
- `gh`, signed in
- An agent CLI. `claude` and `codex` work out of the box.

```sh
brew trust jordanbyron/tap
brew install jordanbyron/tap/prguide
```

Or from a checkout, `go install ./cmd/prguide`.

## Starting a review

Run `prguide start <pr>` inside the repository. The pull request can be a number, a URL or a branch name. prguide checks the head commit out into its own worktree, asks what to look for and how deep to go, and opens Hunk in a new Rex tab.

The agent groups every change in the diff into steps and puts a plan in Hunk's side pane. Move through steps with `>` and `<`. Each step narrows the diff to its own hunks and shows inline concerns next to drafted comments. Press `ctrl+e` to edit or write a comment, `Y` to approve it, and `-` to drop it. Only comments you approve go to GitHub.

Press `A` at any point to pull up the guide pane. Ask questions about the code, or tell it what to change, like "soften c5" or "approve step 2 and wrap up". When you are ready, press `W` to write a summary, pick a decision and post.

You can split the reading across two agents so one looks for problems while the other walks you through:

```sh
prguide start 1234 --guide claude --reviewer codex
```

Close the tab whenever you like. Running `prguide start <pr>` again picks up where you left off. `prguide clean <pr>` deletes the review.

## Reviewing on iPhone

In Rex on iOS, run `prguide start 1234 --mobile`. Set a comfortable **Font Size** in Rex under **Settings → Terminal**. The diff wraps in a single column with line numbers and side panes hidden. The guide chat, editor and posting prompt use the full width of the tab.

Press `P` to read the overview, current step or final summary in a scrollable snapshot (requires `less` on the host). Press `q` to return to the diff, then `>` or `<` to change steps. Press `A` for chat. Tap the exposed diff and press `A` again to hide chat.

Use `--mobile` each time you start or resume on the phone, including with `--here`. Omit it on desktop to return to your configured layout.

## Docs

- [Walkthrough and keys](docs/walkthrough.md) walks through a real review with screenshots, plus every Hunk keybinding and how to rebind them.
- [Configuration](docs/configuration.md) is the `config.toml` reference for harnesses, layouts, two-agent setups, and concern verification.
- [Prompts and voice](docs/prompts.md) covers editing the Markdown prompts, adding custom lenses, and matching your writing voice.
- [agent-inbox](docs/agent-inbox.md) has the harness config to launch and track reviews from agent-inbox.
- [How it fits together](docs/architecture.md) lays out `.prguide/` on disk and how the Go CLI, agents, and Hunk extension split the work.
