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
- An agent CLI. `claude` and `codex` are set up out of the box.

```sh
brew trust jordanbyron/tap
brew install jordanbyron/tap/prguide
```

Or from a checkout, `go install ./cmd/prguide`.

## A review, start to finish

Run `prguide start <pr>` inside the repository. The pull request is a number, a URL or a branch name. prguide checks the head commit out into its own worktree and opens a tab that Hunk has to itself. The guide agent runs in a floating pane that starts out of sight. Press `A` in Hunk to bring it forward and ask about the diff, and `A` again to put it away. It comes up against the right edge of the tab, over the guide pane, so the diff stays readable beside it. The editor opens in the same place. It keeps working either way.

If someone has already approved the pull request and GitHub would merge it as it stands, prguide says so first and asks whether to review it anyway. Return says yes. The guide pane keeps the approval in view for the whole review.

Before anything opens, prguide asks what the review should look for and how deep to go. Press Return twice to take your defaults.

```
Look for which of bugs, design, questions? [bugs,design,questions]:
How deep: quick, standard, deep? [standard]:
```

![The two questions prguide asks before a review opens](docs/images/start.png)

A dependency bump wants `bugs` and `quick`. A teammate's new subsystem wants everything and `deep`. `--lens bugs,design` and `--depth deep` answer ahead of time, and the choice stays with the review until you `--restart` it. The agents look for what you chose and nothing else.

1. **Overview.** The guide reads the diff and writes a plan. Hunk's guide pane shows the overview, the state of the pull request's CI checks and the list of steps while the full diff sits beside it. No concerns or comments show yet. Each one waits for its own step.
   ![The overview, with the checks and the list of steps](docs/images/overview.png)

2. **Steps.** Each step bundles changes that belong together, such as one behavior and its tests. Every change in the diff is in a step. Whatever fits none of the guide's steps lands in a last one called "Everything else". `>` and `<` move between steps. Hunk narrows the diff to the files of that step, down to single hunks when a file is split across steps. The pane shows the step's description, its concerns and its drafted comments.
3. **Concerns.** A concern marks a line you should look hard at. It shows inline in the diff and never gets posted. There are three kinds. A bug, marked `!`, is something that could go wrong. A design concern, marked `~`, is about naming, where behavior lives, how small an interface is, or how well the change fits the domain model and the code around it. A question, marked `?`, is one only the author can answer. Minor ones, filed as `low`, are nits. They stay folded behind a count until you press `x`.
   ![A step with a design concern, a question and a pending comment inline](docs/images/step.png)

4. **Comments.** Drafts sit inline on the lines they are about. Put the cursor on one and press `ctrl+e` to open it in your editor, which floats over Hunk. Save and close, and Hunk shows the new text. Empty the file to drop the comment, or quit with a non-zero status such as `:cq` in Vim to cancel without changing anything. On a line with no comment, `ctrl+e` starts a new one. On a concern, it starts a comment from the concern's text. Notes you write with Hunk's own `c` key become comments too.

   A comment the guide drafted is pending, and only approved comments are posted. Press `Y` on one to approve it, and `Y` again to hold it back. Press `-` to drop it outright. A comment you write, or open in your editor and close, is approved as it stands. If the guide rewrites a comment, it goes back to pending, because you have not seen the new text.
   ![The editor floating against the right edge, with the diff beside it](docs/images/editor.png)

5. **Final review.** Press `W`. The guide writes a summary, and one screen shows it with the checks, the comments that will go out and the pending ones that will stay behind. `S` opens the summary in your editor. Press `W` again, choose comment only, approve or request changes, and confirm. The confirmation warns you when a check is failing or still running, and says how many pending comments it is leaving behind. That posts one GitHub review.

   ![The final review screen: checks, summary, comments to post, a pending comment and the decision](docs/images/final.png)

   ![The last confirmation before anything is posted](docs/images/confirm.png)

Hunk shows a few lines around each change. Press `z`, or click a row that says how many lines are unchanged, to see the rest of the file. Hunk only offers that when a file shows whole. When a step shows part of a file because the rest belongs to another step, press `Z` to show the step's files whole, and `Z` again to go back.

Ask the guide anything along the way. It has the whole checkout.

You can also run the whole review by talking to it, without touching Hunk. "Soften c5", "drop the nit about naming", "approve everything in step 2", "next step", "wrap up", "request changes and post it". The guide makes each change and Hunk redraws. It cannot post on its own. When you tell it to post, a pane opens over Hunk with the summary, the approved comments and a yes or no question that only you can answer.

![The guide rewriting one comment and approving another, floating beside the diff](docs/images/chat.png)

The pictures are captures of a review of a real pull request, with a real claude session as the guide. The chat and editor pictures are each two captures laid together, because Rex captures one pane at a time.

Close the tab whenever you like. `prguide start <pr>` again picks the review up where it stood. `prguide clean <pr>` deletes it.

### Keys in Hunk

| Key | Does |
| --- | --- |
| `>` `<` | Next and previous step |
| `}` `{` | Next and previous comment (Hunk's own) |
| `O` | Back to the overview |
| `ctrl+e` | Edit the comment under the cursor, or write a new one |
| `Y` | Approve the comment under the cursor, or hold it back |
| `-` | Drop the comment under the cursor |
| `A` | Summon or dismiss the guide, or focus it in a split layout |
| `@` | Focus the guide with the current `path:line` typed, to ask about it |
| `C` | Focus the guide with `Draft a comment on path:line:` typed |
| `o` | Open the pull request on GitHub, or the review once it is posted |
| `Z` | Show the step's files whole, or go back to the step's changes |
| `x` | Show or fold the step's nits |
| `S` | Edit the summary, once you have wrapped up |
| `W` | Wrap up, then post |
| `P` | Show or hide the guide pane |

These sit beside the keys Hunk already has, so one habit covers both. Hunk moves by hunk with `[` and `]`, by comment with `{` and `}`, and by file with `,` and `.`, so steps are the same keys shifted, `<` and `>`. Hunk's `e` opens the file in your editor and `ctrl+e` opens the comment. Hunk's `a` toggles agent notes and `A` calls the agent. Hunk's `c` writes a note, which becomes a comment, and `C` asks the guide to draft a comment on that line. `@` starts a question to the guide with the current `path:line` already typed. Hunk's `z` shows unchanged lines and `Z` shows whole files. `o` opens the pull request, as it does in agent-inbox. Once the review is posted, `o` opens the posted review instead and the guide pane offers only that and `q` to quit. Everything else is Hunk's own: `/` searches and `?` lists every key.

Rebind any of them in Hunk's own `[keybindings]` table under the names `prguide.next`, `prguide.previous`, `prguide.overview`, `prguide.editComment`, `prguide.approve`, `prguide.dropComment`, `prguide.chat`, `prguide.askHere`, `prguide.draftHere`, `prguide.openPR`, `prguide.wholeFiles`, `prguide.nits`, `prguide.editSummary`, `prguide.wrapUp` and `prguide.togglePane`.

## Two agents

One agent can do everything. You can also split the work so a second agent reads the code for problems while the first one guides you:

```sh
prguide start 1234 --guide claude --reviewer codex
```

The reviewer opens in a third pane, files its concerns with `prguide concern add`, and its pane closes when it is done. That leaves Hunk and the guide, which is the one you talk to. The guide plans the steps straight away, waits for the reviewer, then drafts comments from what it found. Set the pair once in config to make it the default.

## Concern verification

At `deep` depth (or whenever `verify = "always"` under `[review]`), candidate `high` and `medium` bug concerns enter a `verifying` phase before comments are drafted. Each candidate gets an isolated prompt from `prguide concern verify <id>` containing only the file, line, diff hunk and claim, without the reviewer's reasoning. A separate subagent, or a non-interactive harness configured under `[roles] verifier` and run via `prguide concern verify --all` in a temporary detached worktree, checks the code and hands in `prguide concern verdict <id> --confirmed|--refuted --evidence "..."`. Refuted concerns stay in `review.json` with their evidence and are hidden from drafting and the viewer.

## Start reviews from agent-inbox

[agent-inbox](https://github.com/jordanbyron/agent-inbox) can start a review from a pull request link and list it beside your agents. Add prguide to `~/.config/agent-inbox/config.toml` as a harness:

```toml
[harnesses.review]
app    = "prguide"
start  = ["prguide", "start", "--here", "--session", "{session_id}", "{prompt}"]
resume = ["prguide", "start", "--here", "--session", "{session_id}"]
```

Make a new agent with the `review` harness, in the repository the pull request belongs to, and paste the link as the prompt. Turn the worktree off in the form. prguide makes its own, and a second one would sit empty.

`--here` runs Hunk in the pane agent-inbox opened, where `prguide start` alone opens a new tab. The command stays until you quit Hunk and reports the review's status to Rex over OSC 7501:

| Status | When |
| --- | --- |
| working | The guide is planning the steps, looking for concerns, verifying concerns, drafting comments or writing the summary |
| blocked | prguide is asking what to look for, the walkthrough is ready, or the review is ready to submit |
| done | The review is posted |
| idle | You quit Hunk before posting |
| error | The review could not start |

Quitting Hunk closes the guide's pane too. `--session` saves agent-inbox's id with the review, so resuming the agent finds the same pull request and opens a new guide on the saved review.

The link has to be for the repository you start in. prguide checks it against the remote and stops if they differ.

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

## Make it yours

### Config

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

A harness is any command that takes a prompt. `{prompt}` is replaced with the role's brief.

### Prompts

Every instruction an agent gets is a Markdown template. To change how reviews run, change the prompt.

```sh
prguide prompts list          # each prompt and where it comes from
prguide prompts eject plan    # copy the default to ~/.config/prguide/prompts
prguide prompts eject plan --repo
```

| Prompt | Says |
| --- | --- |
| `guide` | The guide's brief: its role and how to handle your requests |
| `reviewer` | The reviewer's brief |
| `plan` | How to group changes into steps and write the overview |
| `concerns` | How to file a concern, and how far each depth goes |
| `verifying` | How the guide runs independent checks on candidate concerns |
| `verify` | The isolated prompt handed to a verifier for one concern |
| `lens-bugs`, `lens-design`, `lens-questions` | What each lens looks for |
| `comments` | How to draft comments in your voice |
| `walkthrough` | How to hand off the walkthrough once prep is done |
| `wrapup` | How to write the summary |
| `nudge-wrapup` | What prguide types to the guide when you press `W` |
| `nudge-step` | The same for a step change. Empty by default, so stepping costs no agent turn |

A lens is a prompt whose name starts with `lens-`. Add your own by writing one: `~/.config/prguide/prompts/lens-rails.md` makes `rails` a choice at the start of every review, and `.prguide/prompts/lens-migrations.md` does the same for one repository.

Templates can use `{{.PR.Number}}`, `{{.PR.Title}}`, `{{.PR.Author}}`, `{{.PR.URL}}`, `{{.PR.State}}`, `{{.PR.IsDraft}}`, `{{.PR.Viewer}}`, `{{.SelfReview}}`, `{{.Reviewer}}`, `{{.Worktree}}`, `{{.Diff}}`, `{{.Step}}`, `{{.Lenses}}`, `{{.Depth}}` and `{{.Looking}}`, the text of the chosen lenses.

### Your voice

`prguide voice` prints what the guide reads before drafting. It has two parts. The first is `~/.config/prguide/voice.md`, where you describe how you write reviews in your own words. The second is a sample of comments you posted on other people's pull requests, fetched once with `gh` and kept in `.prguide/voice.md`. Run `prguide voice --refresh` to fetch it again.

## How it fits together

The Go program owns the state and every rule. It puts any change the guide left out of its plan into a last step, "Everything else", so the walkthrough shows every line of the diff even when the agent skipped some. Comments on unchanged lines outside GitHub's diff hunks are kept and folded into the submitted review summary instead of failing at post time, and on your own or closed pull requests only comment reviews are allowed. `prguide submit` posts only the comments you approved, and only after you say yes in Hunk, at your own terminal or in the pane it opens when an agent runs it. An agent can record the decision you told it. A pane prguide opens for an agent is marked, so `submit` from there always asks you, even when the harness gives its commands a terminal. That guards against an agent's mistake. It is not a sandbox, since an agent with a shell could call `gh` itself.

Agents do the judgment and talk to the program through the CLI. `prguide context` tells an agent where to start, and every command ends by saying what comes next, so any agent that can run shell commands can play either role.

Hunk is the first viewer and the only one so far. Its part is small. A bundled extension, `internal/hunk/extension`, reads `review.json`, draws the guide pane, narrows the diff to the current step and turns key presses into `prguide` commands. The Go side mirrors comments into Hunk as notes. A different viewer would implement the six-method `Viewer` interface in `internal/cli` and a launch command.
