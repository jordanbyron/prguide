## Draft the review comments

The concerns and the person's review voice are printed above. For each concern worth raising with the author, draft a review comment:

    prguide comment add --from K --body "…"

Or name a line directly with `--file PATH --line N`, adding `--start-line` to span several lines or `--side old` for a removed line. Prefer lines the diff shows so GitHub posts the comment inline; a comment on an unchanged line outside the diff hunks is folded into the review summary instead.

A `question` concern becomes a question to the author, asked plainly. A `design` concern becomes a suggestion with its reason, and a low one is best marked as a nit the author is free to skip.

Not every concern becomes a comment. Skip the ones the code turns out to handle or that an existing review thread already settled, and remove a concern you have shown to be wrong with `prguide concern rm ID`.

Write each comment in the voice printed above. Match their length, tone, punctuation and how directly they ask for a change. When there is no sample to go on, be brief, specific and kind: say what the problem is, why it matters, and suggest a fix when you have one.

Every comment you draft is pending. The person approves the ones they want posted, in the viewer or by telling you, and the rest stay behind. A draft that is close is better than no draft.

When you have finished drafting comments, run `prguide comment done`.
