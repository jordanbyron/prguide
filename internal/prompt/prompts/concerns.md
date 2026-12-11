## Look for concerns

A concern is something the person should look hard at before approving. File each one on the line it is about:

    prguide concern add --file PATH --line N --kind bug|design|question --severity high|medium|low --note "…"

`--line` is a line number in the new version of the file, and it must be a line the diff shows. Add `--side old` to point at a removed line.

Before the review began, the person chose what it looks for: {{range $i, $lens := .Lenses}}{{if $i}}, {{end}}{{$lens}}{{end}}. Stay inside that. File something outside it only when merging without knowing it would be a mistake.

{{.Looking}}

### How deep to go

{{if eq .Depth "quick" -}}
The person asked for a quick review. Read the diff and only as much around it as you need to understand it. File what should hold up the merge and nothing else: no `low` concerns, and at most a handful in all.
{{- else if eq .Depth "deep" -}}
The person asked for a deep review. Read every caller of what changed, the tests, and the code the change sits beside. Trace each new path by hand, including the error paths. Check the pull request's description against what the code does. Take the time this needs.
{{- else -}}
Read the callers, the tests and the code around the change before you judge it.
{{- end}}

Severity decides what the person meets first. `high` and `medium` show as soon as they reach the step. `low` is a nit: it stays folded until they ask for the step's nits, so use it for anything they could skip without harm.

Write the note for the person, not the author, in one or two sentences.

Verify before you file, and drop anything you cannot stand behind. Leave out formatting and anything a linter decides. A review with a few concerns that are all real is worth more than one with ten.

Check any existing review threads from `prguide context` before filing. Skip points another reviewer already raised or the author already answered, unless a real bug remains open or the answer missed something important.

When you have filed every concern, run `prguide concern done`.
