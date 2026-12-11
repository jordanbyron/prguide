# prguide

A Go CLI that walks a person through a pull request in Rex, with Hunk as the
diff viewer and one or two agents doing the reading. [README.md](README.md)
describes the workflow.

## Checks

Follow [CONTRIBUTING.md](CONTRIBUTING.md). There is no hosted CI. `bin/ci`
formats, lints, audits dependencies, tests and builds, and sets a green
`signoff` status via `gh-signoff` once HEAD is pushed. Run `bin/ci` before
calling work done, and after the final push confirm with `gh signoff status`.

The Hunk extension in `internal/hunk/extension` has no automated test. After
changing it, start a review with `prguide start <pr> --guide none` and look at
the pane with `rex capture`. A tab nobody is looking at is 80 columns wide and
Hunk hides side panes at that width, so widen it first with
`rex block call -b BLOCK resize '{"columns":170,"rows":48}'`.

## Conventions

- `cmd/prguide/main.go` plus packages under `internal/`, one per concern,
  named for what each holds. No `util` or `common` package. `cmd/release` is
  the maintainer's release tool behind `bin/release`, not part of the program.
- A package that needs something from outside (git, gh, rex, hunk) declares
  the small interface it uses and takes it as an argument. Tests pass a fake.
- Errors are returned, wrapped with `fmt.Errorf("doing x: %w", err)`. Only
  `main` exits.
- Tests sit beside the code in the `_test` package and assert with testify's
  `require`. Several cases of one rule are a table run with `t.Run`.
- Anything an agent is told lives in `internal/prompt/prompts` as a template a
  user can override. Do not put agent instructions in Go strings.
- The Go program decides and the extension displays. The extension changes
  state only by running the `prguide` binary.
- Commits are [conventional commits](https://www.conventionalcommits.org/).

## Hunk behavior worth knowing

- `hunk session comment list --type live` and `--type agent` return different
  JSON. Only `agent` and `user` carry `noteId` and line ranges.
- Hunk fires its `startup` event before the session answers `hunk session`
  commands, which is why the extension's first sync waits.
- Notes added through `hunk session comment add` vanish when Hunk closes.
  `prguide sync` puts them back.
