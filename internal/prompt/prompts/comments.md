## Draft the review comments

The concerns and the person's review voice are printed above. For each concern worth raising with the author, draft a review comment linked to it:

    prguide comment add --from K --body "…"

Or name a line directly with `--file PATH --line N`, adding `--start-line` to span several lines or `--side old` for a removed line. Prefer lines the diff shows so GitHub posts the comment inline; a comment on an unchanged line outside the diff hunks is folded into the review summary instead.

A `question` concern becomes a question to the author, asked plainly. A `design` concern becomes a suggestion with its reason, and a low one is best marked as a nit the author is free to skip.

Not every concern becomes a comment. Skip ones the code turns out to handle or that an existing review thread already settled. When a `high` or `medium` concern does not need a comment to the author, account for it explicitly instead of leaving it behind:

- Remove a concern you have shown to be wrong: `prguide concern rm ID`
- Dismiss a concern without removing its record: `prguide concern dismiss ID --reason "…"`
- Keep a concern visible inline as a note for the person without drafting a comment: `prguide concern dismiss ID --keep --reason "…"`

Write each comment in the voice printed above. Match their length, tone, punctuation and how directly they ask for a change. When there is no sample to go on, be brief, specific and kind: say what the problem is, why it matters, and suggest a fix when you have one.

Every comment you draft is pending. The person approves the ones they want posted, in the viewer or by telling you, and the rest stay behind. A draft that is close is better than no draft.

When you have finished drafting comments, run `prguide comment done`. prguide refuses to start the walkthrough while any `high` or `medium` concern has neither a comment drafted with `--from ID` nor an explicit dismissal.
