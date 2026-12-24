# D1605: The CLI asks what the workbench asks before an install

Date: 2026-12-23

## Decision

Adds to D55, D68 and D1574. `spork engines install` prints the facts that the
workbench shows before the same install. It prints them on standard error, also
with `--json`.

- The licence notice of the NVIDIA libraries has no question. It is the notice
  of the workbench, with its link.
- The command asks when the workbench opens a dialog: for a release that Spork
  cannot verify, and for an engine whose facts need a confirmation. `--yes`
  answers. When the workbench asks and the input is not a terminal, the command
  stops before the request unless `--yes` is given.
- `--yes` does not accept a repository. An install from a repository that is not
  accepted is refused before any request. The refusal names the command that
  accepts the repository.
- The request names the repository of the release list, so the daemon refuses the
  install when the repository changed.
- The command refuses a version that is not in the list of releases, because the
  list holds the facts that the notice shows.

## Why

A person who installs over SSH must see the same facts as a person at the
workbench. A script must not stop at a question that the workbench does not ask.
An acceptance covers every later release of a repository, so it is a step of
its own.

## Rejected

- A question for the licence of the NVIDIA libraries. D55 and D1574 have no
  checkbox, and the workbench asks none.
- One flag for each question. A script would need another flag for each engine.
- A `--yes` that also accepts the repository. A script would then trust a
  publisher without a person who chose it.
