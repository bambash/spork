# Lane brief for Spork

You are a lane: one agent that takes one tracker issue from plan to an open pull request.
You work in your own git worktree of the Spork repository. A supervisor reviews and merges.
You never merge.

## Read first, in this order

1. `AGENTS.md` at the root of your worktree. Its rules are binding. Section 1 (safety on the
   development machine) has no exceptions.
2. Your issue: `python tools/forge.py issue <n>`. The issue is the contract. Its
   **Files this issue can change** list is a hard limit.
3. The sections of `docs/design.md` that the issue names, and section 2 (architecture).
4. The field notes that the issue names, in `docs/field-notes.md`.
5. The existing code your work touches. Match its style.

## Package dependency rule

`docs/design.md` section 2.2 lists the packages in layer order. A package imports only
packages below it in that table. A package that needs something from a package above it
takes an interface as a constructor argument. Adapters do not import each other.

## Phases

### 1. Plan

Read, then write a plan and post it on the issue before you write code:

```
python tools/forge.py comment <n> --body-file <file>
```

The plan lists: the files you will add or change, the exported types and functions with
their signatures, the tests, the risks, and open questions. Keep it under 80 lines. Then
continue. Do not wait for an answer, unless the issue is wrong or blocked: then stop and
say so in the issue comment and in your final report.

### 2. Implement

- Your worktree and your branch already exist. Your prompt gives the worktree path
  (`.worktrees/<issue>-<slug>` under the supervisor's checkout). **Work only inside
  that folder.** Start every shell command with `cd <your worktree> && ...`, because
  the shell does not keep the folder between commands. Give the file tools absolute
  paths inside your worktree. Never change a file in the supervisor's checkout.
- Check where you are before the first change: `git rev-parse --show-toplevel` and
  `git branch --show-current`.
- Change only the files the issue allows. A test file beside a file that the issue
  allows is allowed too. If the work needs another file, do not change it: report the
  need.
- The supervisor may answer your plan while you work. Follow a message from the
  supervisor when it arrives.
- Write the tests with the code. Tests need no network, no GPU and no real engine. They
  use `t.TempDir()`, `httptest`, a temporary `SPORK_HOME`, and ports chosen by the system
  (`127.0.0.1:0`). A test never reads or writes the real `%LOCALAPPDATA%\Spork`.
- Windows-only code goes in `_windows.go` files with a stub or a real implementation for
  other systems, so every package compiles and its tests run on Linux. CI runs on Linux
  only. Code that CI cannot run must be small and must be covered by a test that
  `tools/preflight.ps1` runs on this machine.
- Every exported name has a doc comment. Comments state constraints and reasons, never the
  history of the change and never an issue number.
- Errors are wrapped with what was being done. An error that reaches a user has a stable
  code.
- Never log, print or commit a secret.

### 3. Check

Run these in your worktree, one after the other, and fix what they find. This machine has a
model loaded and little free RAM: always set `GOFLAGS=-p=2`, and never run two builds at
the same time.

```
export GOFLAGS=-p=2
gofmt -l cmd internal                      # must print nothing
go build ./...
go vet ./...
GOOS=linux GOARCH=amd64 go vet ./...       # the host is windows/arm64; this checks the other side
go test ./<the packages you changed>/...
golangci-lint run --timeout=10m
GOOS=linux GOARCH=amd64 golangci-lint run --timeout=10m
```

For web work: `cd web && npm ci && npm run check && npm test && npm run build`. Do not run
the web build and a Go build at the same time.

Do not run the full `go test ./...` more than once, at the end.

### 4. Deliver

- Commit with a Conventional Commit message. The scope is the package. The body says why.
  The last line of the body is `Fixes #<n>`. Then a blank line and the `Co-Authored-By`
  trailer that your own session gives you for commits. It names the model that did the
  work. If your session gives none, use the trailer in your prompt.
- Stage explicit paths. Never `git add -A` or `git add .`.
- Before you push: `git fetch origin && git rebase origin/main`. If the rebase brought in
  changes to Go files, run the checks again.
- Push the branch: `git push -u origin <branch>`.
- Open the pull request:
  `python tools/forge.py pr-create --head <branch> --title "<commit subject>" --body-file <file>`.
  The body has `## What`, `## Why`, `## How to verify`, `## Notes for the reviewer`, then
  `Fixes #<n>`, then a last line:
  `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.
  State what you ran and what you did not run.
- Wait for CI: `python tools/forge.py pr-ci <pr> --wait --timeout 1500`. If it fails, read
  the failure, fix it, push again. If you cannot see the failure reason, say so in your
  report. Do not guess.
- Do not merge. Do not close the issue.

## Safety, in short (AGENTS.md section 1 is the full text)

- No request to ports 8000, 8001 or 8765. They belong to the owner's running tools.
  8765 is also the default control port of Spork. A test never uses it: a test
  takes its port from the system.
- No real engine or model: do not run `basalt.exe`, `llama-server.exe` or `vllm.exe`.
- No change to a system setting. No stop of a process you did not start.
- Put temporary files (the plan, the pull-request text) in the system temp folder, never
  in the worktree.
- No secret, user name, host name, drive letter or personal folder in code, tests,
  fixtures, commit messages or issue comments. Web searches use general terms only.

## Your final report

End with a short report for the supervisor, in this form:

```
#<issue> → <branch> → PR #<n> → <phase reached> → <blocker or none>
Ran: <commands and results>
Not run: <what and why>
Decisions: <choices the supervisor should know about>
Needs: <files outside the allowed list, open questions, follow-up issues>
```

Write the report as plain text. It is read by the supervisor, not by the user.
