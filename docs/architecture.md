# How it fits together

The Go program owns the state and every rule. It puts any change the guide left out of its plan into a last step, "Everything else", so the walkthrough shows every line of the diff even when the agent skipped some. When a comment sits on an unchanged line outside GitHub's diff hunks, prguide folds it into the review summary instead of letting the post fail. On your own or closed pull requests, it allows comment reviews only.

`prguide submit` posts only the comments you approved, and only after you say yes in Hunk, at your own terminal or in the pane it opens when an agent runs it. An agent can record the decision you told it. prguide marks every agent pane it opens, so `submit` from there always asks you, even when the harness gives its commands a terminal. That guards against an agent's mistake. It is not a sandbox, since an agent with a shell could call `gh` itself.

Agents do the judgment and talk to the program through the CLI. `prguide context` tells an agent where to start, and every command ends by saying what comes next, so any agent that can run shell commands can play either role.

Hunk is the first viewer and the only one so far. Its part is small. A bundled extension, `internal/hunk/extension`, reads `review.json`, draws the guide pane, narrows the diff to the current step and turns key presses into `prguide` commands. The Go side mirrors comments into Hunk as notes. A different viewer would implement the six-method `Viewer` interface in `internal/cli` and a launch command.

## Where things live

Everything about a review is in `.prguide/` at the root of the repository. The folder ignores itself, so it never shows in `git status` and your `.gitignore` stays as it is.

```
.prguide/
  config.toml           settings for this repository
  prompts/              prompt overrides for this repository
  voice.md              a sample of review comments you have posted
  reviews/1234/
    review.json         the plan, concerns, comments and summary
    pr.diff             the diff they are checked against
    worktree/           the pull request's head commit
    drafts/             files your editor opens
```
