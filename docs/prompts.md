# Prompts and voice

## Prompts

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

A lens is a prompt whose name starts with `lens-`. Add your own by writing one. `~/.config/prguide/prompts/lens-rails.md` makes `rails` a choice at the start of every review, and `.prguide/prompts/lens-migrations.md` does the same for one repository.

Templates can use `{{.PR.Number}}`, `{{.PR.Title}}`, `{{.PR.Author}}`, `{{.PR.URL}}`, `{{.PR.State}}`, `{{.PR.IsDraft}}`, `{{.PR.Viewer}}`, `{{.SelfReview}}`, `{{.Reviewer}}`, `{{.Worktree}}`, `{{.Diff}}`, `{{.Step}}`, `{{.Lenses}}`, `{{.Depth}}` and `{{.Looking}}`, the text of the chosen lenses.

## Your voice

`prguide voice` prints what the guide reads before drafting. It has two parts. The first is `~/.config/prguide/voice.md`, where you describe how you write reviews in your own words. The second is a sample of comments you posted on other people's pull requests, fetched once with `gh` and kept in `.prguide/voice.md`. Run `prguide voice --refresh` to fetch it again.
