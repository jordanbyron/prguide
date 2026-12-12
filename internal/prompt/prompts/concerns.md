## Look for concerns

A concern is something the person should look hard at before approving. File each one on the line it is about:

    prguide concern add --file PATH --line N --kind bug|design|question --severity high|medium|low --note "…"

`--line` is a line number in the new version of the file, and it must be a line the diff shows. Add `--side old` to point at a removed line.

Before the review began, the person chose what it looks for: {{range $i, $lens := .Lenses}}{{if $i}}, {{end}}{{$lens}}{{end}}. Stay inside that. prguide refuses kinds outside that list unless you pass `--blocking` with `--severity high` for something that would make merging a mistake.

{{.Looking}}

### How deep to go

{{if eq .Depth "quick" -}}
The person asked for a quick review. Read the diff and only as much around it as you need to understand it. File what should hold up the merge and nothing else: prguide refuses `low` concerns in quick depth, and aim for at most a handful in all.
{{- else if eq .Depth "deep" -}}
The person asked for a deep review. Read every caller of what changed, the tests, and the code the change sits beside. Trace each new path by hand, including the error paths. Check the pull request's description against what the code does. Take the time this needs.
{{- else -}}
Read the callers, the tests and the code around the change before you judge it.
{{- end}}

Severity decides what the person meets first. `high` and `medium` show as soon as they reach the step. `low` is a nit: it stays folded until they ask for the step's nits, so use it for anything they could skip without harm.

Write the note for the person, not the author, in one or two sentences.

Verify before you file, and drop anything you cannot stand behind. Leave out formatting and anything a linter decides. A review with a few concerns that are all real is worth more than one with ten.

Check any existing review threads from `prguide context` before filing. Skip points another reviewer already raised or the author already answered, unless a real bug remains open or the answer missed something important.

When you have read every changed file and filed your concerns, finish with a coverage manifest covering every changed path from the diff:

    prguide concern done <<'JSON'
    {
      "internal/foo/foo.go": ["k1", "k2"],
      "internal/bar/bar.go": "clean: only updates imports"
    }
    JSON

Map each changed path to the array of concern IDs you filed on it, or a short note saying why it is clean. You can also pass a JSON file with `--file PATH` or as a positional argument. prguide refuses the hand-in if any changed file is missing or has unlisted concerns.
