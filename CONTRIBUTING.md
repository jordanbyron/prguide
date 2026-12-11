# Contributing

## Setup

```sh
asdf install                                  # the Go in .tool-versions
gh extension install basecamp/gh-signoff
```

The linters are Go programs pinned in `tools/go.mod`. The first `bin/ci`
builds them, which takes a minute; after that they come from Go's build cache.

## Running from a checkout

```sh
go run ./cmd/prguide version
go build -o /tmp/prguide ./cmd/prguide
```

The Hunk extension in `internal/hunk/extension` has no automated test. After
changing it, start a review with `prguide start <pr> --guide none` and inspect
the pane with `rex capture`. A tab nobody is looking at is 80 columns wide and
Hunk hides side panes at that width, so widen it first with
`rex block call -b BLOCK resize '{"columns":170,"rows":48}'`.

## Local CI and signoff

There is no hosted CI. `bin/ci` runs on your machine and reports back with
[gh-signoff](https://github.com/basecamp/gh-signoff).

1. Push your branch and open the PR, its title a conventional commit
   (`feat: ...`, `fix: ...`) like every commit on it.
2. Run `bin/ci`. It checks formatting, lints, checks `go.mod` is tidy, audits
   dependencies with `govulncheck`, runs the tests with the race detector and
   builds the binary.
3. If every step passes and HEAD is on the remote, it runs `gh signoff`,
   which sets a green `signoff` status on the PR.
4. Squash-merge. The squashed commit takes the PR's title, or a lone
   commit's own subject.

With HEAD not pushed yet, `bin/ci` skips the signoff and says so, so it is
fine to run mid-work. `gh-signoff` also refuses a dirty working tree, since it
cannot vouch for commits that do not match what you tested.

While iterating:

```sh
go test ./...
go test ./internal/cli -run TestVersion
go tool -modfile=tools/go.mod golangci-lint fmt        # fix formatting
go tool -modfile=tools/go.mod golangci-lint run --fix  # lint, fixing what it can
gh signoff status                                      # is HEAD signed off?
```

## Cutting a release

Releases are git tags; there is no version file. Go stamps the tag into the
binary, so `prguide version` prints it for a build of a tagged, clean checkout,
or for `go install ...@vX.Y.Z`. Run `bin/release` on `main` with a clean tree
that matches `origin/main`:

```sh
bin/release --dry-run          # show what would be released, change nothing
bin/release                    # tag, create the GitHub release, update the tap
```

The commit it tags must have passed `bin/ci` and carry its own green `signoff`
status. A squash merge makes a new commit, so the PR's signoff does not carry
over. When there is something to release and `main`'s HEAD has no signoff,
`bin/release` runs `bin/ci` on that commit in a scratch worktree and signs it
off. If `bin/ci` fails, there is no release until a fix lands on `main`.

The version comes from the conventional-commit prefixes since the last `v*`
tag: `feat` is a minor bump, `fix` a patch, and `!` or a `BREAKING CHANGE:`
footer a major bump (a minor one while on 0.x). With no `feat` or `fix`, there
is nothing to release. The first release is `v0.1.0`.

GitHub generates the release notes and groups them by label, as
`.github/release.yml` lays out. Before tagging, `bin/release` gives every PR
merged since the last tag the label its title's prefix calls for. Then it
pushes the tag, runs `gh release create --generate-notes`, and updates
`Formula/prguide.rb` in
[jordanbyron/homebrew-tap](https://github.com/jordanbyron/homebrew-tap) to the
new tag's source tarball (creating the formula if it does not exist yet). A
tarball has no git metadata, so the formula sets the version with
`-ldflags -X github.com/jordanbyron/prguide/internal/cli.stampedVersion=vX.Y.Z`.

If the tap step fails after the release is out, finish it with:

```sh
bin/release --formula vX.Y.Z
```
