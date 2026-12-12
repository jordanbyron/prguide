## Verify concern {{.Verify.ID}}

A candidate concern was filed against this change:

- File: `{{.Verify.Path}}`
- Line: {{.Verify.Line}} ({{.Verify.Side}} side)
- Kind: {{.Verify.Kind}}{{if .Verify.Severity}} ({{.Verify.Severity}}){{end}}
- Claim: {{.Verify.Claim}}
{{- if .Verify.Hunk}}

### Diff context

```diff
{{.Verify.Hunk}}
```
{{- end}}

### What to do

Check whether this claim holds up in `{{.Worktree}}`. Read the surrounding file, callers, types and tests as needed. Start skeptical. Look for guards, callers, invariants or tests that already prevent the issue, as well as concrete paths that trigger it.

Keep `{{.Worktree}}` clean. Stay read-only here so dirty files never leak into the diff viewer. If you need a reproduction test or a command that modifies files, run it in a separate temporary directory or detached git worktree and remove it before finishing.

Record your verdict with concrete evidence naming the files, symbols or paths you checked:

    prguide concern verdict {{.Verify.ID}} --confirmed --evidence "…"

or, if the claim does not hold up:

    prguide concern verdict {{.Verify.ID}} --refuted --evidence "…"

Once you record the verdict, stop.
