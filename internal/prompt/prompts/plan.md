## Plan the walkthrough

Read the diff at {{.Diff}} and whatever surrounding code you need, then write a plan and save it:

    prguide plan set <<'JSON'
    {
      "overview": "…",
      "steps": [
        {
          "title": "…",
          "description": "…",
          "context": [
            {"label": "Called from", "text": "internal/cli/flow.go (plan set)"},
            {"label": "Tested by", "text": "internal/foo/foo_test.go"}
          ],
          "changes": [
            {"path": "internal/foo/foo.go"},
            {"path": "internal/bar/bar.go", "hunks": [1, 3]}
          ]
        }
      ]
    }
    JSON

The overview is what the person reads first. In a short paragraph or two, say what the pull request does, why, and how it goes about it. Mention anything that shapes how to read it: a refactor that comes before the behavior change, generated files, a migration.

A step is a bundle of changes that make sense together: one behavior and its tests, one refactor, one mechanical rename. Order the steps so each builds on the last, which is rarely file order. When `prguide context` lists commits, read them (oldest first) as a hint for how the author structured the change, though fixups, merges, and noisy history are not a plan on their own. Aim for steps a person can hold in their head; split a step that covers several ideas.

- `title` is a few words naming what the step does.
- `description` explains the changes in the step: what they do, why they are needed, and what to look at. Two to four sentences. Put lookup facts in `context` instead of padding prose.
- `context` is an optional list of `{label, text}` facts the diff alone does not show, such as `Called from`, `Tested by`, `Convention`, or `Prior discussion`. Include only facts you checked in the checkout or pull request description. Leave `context` out when there is nothing worth adding.
- `changes` lists the step's files. Leave `hunks` out to take a whole file. List hunk numbers, as `prguide context` prints them, to take part of a file when its hunks belong to different steps.

The person sees every changed hunk, whatever the plan says. prguide puts anything you leave out in a last step called "Everything else" and tells you what went there. Do not force a change into a step it has nothing to do with. Changes that need no thought (lockfiles, generated code, renames) read better in a last step of your own that says so.
