# Walkthrough

Run `prguide start <pr>` inside the repository. The pull request is a number, a URL or a branch name. prguide checks the head commit out into its own worktree and opens a tab that Hunk has to itself. The guide agent runs in a floating pane that starts out of sight. Press `A` in Hunk to bring it forward and ask about the diff, and `A` again to put it away. It comes up against the right edge of the tab, over the guide pane, so the diff stays readable beside it. The guide keeps working while hidden. The editor opens in the same spot.

If someone has already approved the pull request and GitHub would merge it as it stands, prguide says so first and asks whether to review it anyway. Return says yes. The guide pane keeps the approval in view for the whole review.

Before anything opens, prguide asks what the review should look for and how deep to go. Press Return twice to take your defaults.

```
Look for which of bugs, design, questions? [bugs,design,questions]:
How deep: quick, standard, deep? [standard]:
```

![The two questions prguide asks before a review opens](images/start.png)

A dependency bump wants `bugs` and `quick`. A teammate's new subsystem wants everything and `deep`. `--lens bugs,design` and `--depth deep` answer ahead of time, and the choice stays with the review until you `--restart` it. The agents look for what you chose and nothing else.

## A review, start to finish

1. **Overview.** The guide reads the diff and writes a plan. Hunk's guide pane shows the overview, the state of the pull request's CI checks and the list of steps while the full diff sits beside it. No concerns or comments show yet. Each one waits for its own step.
   ![The overview, with the checks and the list of steps](images/overview.png)

2. **Steps.** Each step bundles changes that belong together, such as one behavior and its tests. Every change in the diff is in a step. Whatever fits none of the guide's steps lands in a last one called "Everything else". `>` and `<` move between steps. Hunk narrows the diff to the files of that step, down to single hunks when a file is split across steps. The pane shows the step's description, its concerns and its drafted comments.

3. **Concerns.** A concern marks a line you should look hard at. It shows inline in the diff and never gets posted. There are three kinds. A bug, marked `!`, is something that could go wrong. A design concern, marked `~`, is about naming, where behavior lives, how small an interface is, or how well the change fits the domain model and the code around it. A question, marked `?`, is one only the author can answer. Minor ones, filed as `low`, are nits. They stay folded behind a count until you press `x`.
   ![A step with a design concern, a question and a pending comment inline](images/step.png)

4. **Comments.** Drafts sit inline on the lines they are about. Put the cursor on one and press `ctrl+e` to open it in your editor, which floats over Hunk. Save and close, and Hunk shows the new text. Empty the file to drop the comment, or quit with a non-zero status such as `:cq` in Vim to cancel without changing anything. On a line with no comment, `ctrl+e` starts a new one. On a concern, it starts a comment from the concern's text. Notes you write with Hunk's own `c` key become comments too.

   A comment the guide drafted is pending, and prguide posts only approved comments. Press `Y` on one to approve it, and `Y` again to hold it back. Press `-` to drop it outright. A comment you write, or open in your editor and close, is approved as it stands. If the guide rewrites a comment, it goes back to pending, because you have not seen the new text.
   ![The editor floating against the right edge, with the diff beside it](images/editor.png)

5. **Final review.** Press `W`. The guide writes a summary, and one screen shows it with the checks, the comments that will go out and the pending ones that will stay behind. `S` opens the summary in your editor. Press `W` again, choose comment only, approve or request changes, and confirm. The confirmation warns you when a check is failing or still running, and says how many pending comments it is leaving behind. That posts one GitHub review.

   ![The final review screen: checks, summary, comments to post, a pending comment and the decision](images/final.png)

   ![The last confirmation before anything is posted](images/confirm.png)

Hunk shows a few lines around each change. Press `z`, or click a row that says how many lines are unchanged, to see the rest of the file. Hunk only offers that when a file shows whole. When a step shows part of a file because the rest belongs to another step, press `Z` to show the step's files whole, and `Z` again to go back.

## Talking to the guide

Ask the guide anything along the way. It has the whole checkout.

You can also run the whole review by talking to it, without touching Hunk. "Soften c5", "drop the nit about naming", "approve everything in step 2", "next step", "wrap up", "request changes and post it". The guide makes each change and Hunk redraws. It cannot post on its own. When you tell it to post, a pane opens over Hunk with the summary, the approved comments and a yes or no question that only you can answer.

![The guide rewriting one comment and approving another, floating beside the diff](images/chat.png)

The pictures are captures of a review of a real pull request, with a real claude session as the guide. The chat and editor pictures are each two captures laid together, because Rex captures one pane at a time.

Close the tab whenever you like. `prguide start <pr>` again picks the review up where it stood. `prguide clean <pr>` deletes it.

## Keys in Hunk

| Key | Does |
| --- | --- |
| `>` `<` | Next and previous step |
| `}` `{` | Next and previous comment, built into Hunk |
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

These sit beside the keys Hunk already has, so one habit covers both. Hunk moves by hunk with `[` and `]`, by comment with `{` and `}`, and by file with `,` and `.`, so steps are the same keys shifted, `<` and `>`. Hunk's `e` opens the file in your editor and `ctrl+e` opens the comment. Hunk's `a` toggles agent notes and `A` calls the agent. Hunk's `c` writes a note, which becomes a comment, and `C` asks the guide to draft a comment on that line. `@` starts a question to the guide with the current `path:line` already typed. Hunk's `z` shows unchanged lines and `Z` shows whole files. `o` opens the pull request, as it does in agent-inbox. Once the review is posted, `o` opens the posted review instead and the guide pane offers only that and `q` to quit. Everything else is Hunk's own. `/` searches and `?` lists every key.

Rebind any of them in Hunk's own `[keybindings]` table under the names `prguide.next`, `prguide.previous`, `prguide.overview`, `prguide.editComment`, `prguide.approve`, `prguide.dropComment`, `prguide.chat`, `prguide.askHere`, `prguide.draftHere`, `prguide.openPR`, `prguide.wholeFiles`, `prguide.nits`, `prguide.editSummary`, `prguide.wrapUp` and `prguide.togglePane`.
