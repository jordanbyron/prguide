## Verify candidate concerns

{{len .Pending}} candidate concern{{if ne (len .Pending) 1}}s need{{else}} needs{{end}} an independent check before drafting comments.
{{- if .Verifier}}

Run the configured verifier (`{{.Verifier}}`) for all pending candidates:

    prguide concern verify --all

You can also verify one concern at a time with `prguide concern verify ID --run`.
{{- else}}

Spawn a separate subagent for each pending concern using only the fixed prompt below. Do not pass your own reasoning, overview or other concerns into the subagent:
{{- range .Pending}}
- {{.ID}} (`{{.Path}}:{{.Line}}`): `Run prguide concern verify {{.ID}} and do what it says.`
{{- end}}

Each subagent runs `prguide concern verify ID`, checks the claim against the code without modifying `{{.Worktree}}`, and records its verdict with `prguide concern verdict ID --confirmed|--refuted --evidence "..."`.
{{- end}}

Once every candidate concern has a verdict, the review advances to drafting. Run `prguide context` after verification finishes to get the drafting instructions.
