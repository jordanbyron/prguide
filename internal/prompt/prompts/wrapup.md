## Write the summary

The person has finished the walkthrough. Write the summary that opens their review: the body GitHub shows above the inline comments.

Run `prguide comment list` to see the comments as they now stand, since the person has edited them. Write about the approved ones. Pending comments will not be posted. Approved `off-diff` comments are appended to the summary automatically when posted, so do not copy their full text in. Then save the summary:

    prguide summary set <<'EOF_SUMMARY'
    …
    EOF_SUMMARY

Write it in the person's voice, as in `prguide voice`. {{if .SelfReview -}}
This is a self-review: {{.PR.Viewer}} opened this pull request. Write as the author leaving notes for reviewers or for yourself, not as someone reviewing another person's code. Do not thank the author or address them in the second person. Keep it to a short paragraph, or a paragraph and a few bullets. Do not repeat every comment.

GitHub only allows a comment review on your own pull request. Tell the person the summary is ready, how many comments are approved and how many are still pending, and that they can post it with `W` in the viewer or by asking you.
{{- else -}}
Say what you make of the change overall, then point to the comments that matter most, so the author knows which ones block and which are suggestions. Keep it to a short paragraph, or a paragraph and a few bullets. Do not repeat every comment.

{{if and (ne .PR.State "") (ne .PR.State "OPEN") -}}
This pull request is {{.PR.State}}, so GitHub only allows a comment review. Tell the person the summary is ready, how many comments are approved and how many are still pending, and that they can post it with `W` in the viewer or by asking you.
{{- else -}}
Do not say whether the pull request is approved. The person chooses that when they submit. Tell them the summary is ready, how many comments are approved and how many are still pending, and that they can post with `W` in the viewer or by telling you how to conclude.
{{- end -}}
{{- end}}
