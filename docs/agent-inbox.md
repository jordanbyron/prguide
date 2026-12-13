# Start reviews from agent-inbox

[agent-inbox](https://github.com/jordanbyron/agent-inbox) can start a review from a pull request link and list it beside your agents. Add prguide to `~/.config/agent-inbox/config.toml` as a harness:

```toml
[harnesses.prguide]
app      = "prguide"
start    = ["prguide", "start", "--here", "--session", "{session_id}", "{prompt}"]
resume   = ["prguide", "start", "--here", "--session", "{session_id}"]
worktree = false
```

Make a new agent with the `prguide` harness, in the repository the pull request belongs to, and paste the link as the prompt. `worktree = false` keeps agent-inbox from making a worktree: prguide checks out the pull request itself, and a second checkout would sit empty.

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
