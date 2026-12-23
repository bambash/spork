# Contributing to Spork

Thank you for your interest in Spork. This page says how to build Spork, how to test a
change, and how a pull request is checked. [AGENTS.md](AGENTS.md) holds the full rules for
people and for coding agents. Read it, then [docs/design.md](docs/design.md), before you
change code. Section 7 of AGENTS.md describes lanes, the way the maintainer's coding agents
work. You do not need it to send a change.

## Before you start

- For a bug, open an issue with the bug form first.
- For a larger change, open an issue that describes it, and wait for an answer before you
  write the code.
- For a security problem, follow [SECURITY.md](SECURITY.md). Do not open a public issue.

## Build and test

You need Git, Go 1.26 and Node 24 or newer. On Windows, run the `bash` commands in Git Bash.

```
go build ./...
go vet ./...
go test ./...                                # add -race on Linux
GOOS=windows GOARCH=arm64 go vet ./...       # type-check the Windows files from Linux
cd web && npm ci && npm run check && npm test && npm run build
```

When you change a wire type in `internal/api/apitypes`, regenerate the TypeScript types:

```
go generate ./internal/api/...
```

Each check of CI runs on your machine with `bash tools/ci.sh <step>`.
[docs/releasing.md](docs/releasing.md#run-the-checks-on-your-machine) lists the steps.

On a laptop that has a model loaded, set `GOFLAGS=-p=2`, and run the web build and the Go
build one after the other. The build then leaves memory for the model.

## Rules for every change

### Tests

- A test needs no GPU, no network and no real engine. It uses the fake engine.
- A test uses a temporary home folder (`SPORK_HOME`), ports that the system chooses,
  `t.TempDir()` and `httptest`.
- A test never starts a real engine, and never changes a setting of the machine.
- A test that must read a real machine skips itself unless `SPORK_TEST_HARDWARE` is `1`.
  Only `tools/preflight.ps1` and `tools/preflight.sh` set it.
- A web component with logic has a Vitest test.

### Commits and pull-request titles

Commits follow [Conventional Commits](https://www.conventionalcommits.org/). The scope is
the package or the area:

```
feat(fleet): hold the load queue while a load runs
fix(doctor): read the driver version from the new NVIDIA tool
docs: add the device matrix
```

A pull request is squash-merged. Its title becomes the subject of the one commit on `main`,
so the title follows the same form. The changelog of a release is made from these subjects.
The body of a commit says why the change is needed.

### Nothing private

Spork is public. Code, tests, fixtures and docs hold nothing that belongs to one person or
one machine:

- No drive letter, user name, host name or personal folder as a default. Derive a path from
  the system, or ask the user.
- Fixtures use invented names and sizes.
- Never commit a token, a key or a password, and never put one on a command line.

### Code

- Go: the standard library first. A new dependency needs a reason in the pull request.
- Windows-only code goes in a `_windows.go` file, with a stub in an `_other.go` file, so
  every package compiles on Linux.
- Format Go with `gofmt`. `golangci-lint` must pass.
- Web: TypeScript, strict. Wire types come from `web/src/api/types.gen.ts`. Every string
  that a user sees comes from the string table.
- No network resource at run time: no CDN, no remote font, no analytics.

[AGENTS.md](AGENTS.md) section 5 has the rest.

### Decisions

When your change makes a design decision that a later contributor could question, add a file
to `docs/decisions/`. [docs/decisions/README.md](docs/decisions/README.md) says how to number
and write it.

### Prose

Comments, docs, commit messages, issues and pull requests use the Google developer
documentation style: short sentences, active voice and present tense. Address the reader as
"you". Use one idea per sentence. Text that the product shows follows
[docs/brand.md](docs/brand.md).

## How a pull request is checked

1. Open the pull request against `main`. A draft runs no CI. Mark the pull request ready for
   review when you want CI to run.
2. The first pull request of a new contributor waits until the maintainer approves its
   workflow run.
3. The `PR` workflow of GitHub Actions runs the jobs that the changed files need: Go on
   Linux, Go on Windows on Arm64, Web, Site, Workflow lint, Vulncheck and npm audit. The
   `Required checks` job collects their results. A pull request merges only when it passes.
4. The `Security` workflow runs CodeQL and the private-terms scan, `Private terms`. A pull
   request merges only when it passes too. The scan skips a pull request from a fork,
   because a fork gets no secret.
5. Varroa can also build the branches of this repository from the `Jenkinsfile`. Its result
   does not gate a merge, and it never builds a pull request from a fork.
6. A change to Windows-only code also passes `tools/preflight.ps1` on an RTX Spark before it
   merges. The maintainer runs it.
7. A change to a page of the README, the user documents or the site follows the rules in
   [docs/prose.md](docs/prose.md). The `docs` and `site` checks of CI run the prose checks.

Write the description of the pull request in these parts: `## What`, `## Why`,
`## How to verify` and `## Notes for the reviewer`. Say what you ran and what you did not
run.

## Device reports

[docs/devices.md](docs/devices.md) lists the devices that Spork is tested on. Every other
device is untested. [docs/field-notes.md](docs/field-notes.md) describes the reference
machine, an ASUS ProArt P16 (H7607BA).

If you have another device, a device report helps. Open an issue with the device report form.
Give the model of the device or the GPU, the memory, the driver version, what worked and what
did not. The
output of `spork doctor` is the most useful part. A report where everything works helps as
much as a report of a problem.

## Licence of contributions

Spork is under the MIT licence. When you open a pull request, you agree that your change is
under the same licence. Spork asks for no contributor licence agreement and no sign-off.

## Conduct

Be respectful and constructive in issues and reviews. Talk about the code, not the person.
