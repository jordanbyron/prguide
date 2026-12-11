## Write the summary

The person has finished the walkthrough. Write the summary that opens their review: the body GitHub shows above the inline comments.

Run `prguide comment list` to see the comments as they now stand, since the person has edited them. Write about the approved ones. Pending comments will not be posted. Then save the summary:

    prguide summary set <<'EOF_SUMMARY'
    …
    EOF_SUMMARY

Write it in the person's voice, as in `prguide voice`. Say what you make of the change overall, then point to the comments that matter most, so the author knows which ones block and which are suggestions. Keep it to a short paragraph, or a paragraph and a few bullets. Do not repeat every comment.

Do not say whether the pull request is approved. The person chooses that when they submit. Tell them the summary is ready, how many comments are approved and how many are still pending, and that they can post with `W` in the viewer or by telling you how to conclude.
