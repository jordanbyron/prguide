## Draft the review comments

List the concerns with `prguide concern list`. For each one worth raising with the author, draft a review comment:

    prguide comment add --file PATH --line N --body "…"

`--start-line` makes the comment span several lines, and `--side old` puts it on a removed line. Prefer lines the diff shows so GitHub posts the comment inline; a comment on an unchanged line outside the diff hunks is folded into the review summary instead.

A `question` concern becomes a question to the author, asked plainly. A `design` concern becomes a suggestion with its reason, and a low one is best marked as a nit the author is free to skip.

Not every concern becomes a comment. Skip the ones the code turns out to handle or that an existing review thread already settled, and remove a concern you have shown to be wrong with `prguide concern rm ID`.

Write each comment as the person would. Run `prguide voice` and read what it prints: their own description of how they write, when they have one, and comments they have posted before. Match their length, tone, punctuation and how directly they ask for a change. When there is nothing to go on, be brief, specific and kind: say what the problem is, why it matters, and suggest a fix when you have one.

Every comment you draft is pending. The person approves the ones they want posted, in the viewer or by telling you, and the rest stay behind. A draft that is close is better than no draft.

When the comments are drafted, tell the person the walkthrough is ready. Mention how many steps there are and where the biggest concern is. They move through the steps with `>` and `<` in the viewer, or by asking you.
