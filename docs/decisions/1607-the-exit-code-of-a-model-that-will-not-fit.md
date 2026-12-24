# D1607: The exit code of a model that will not fit

Date: 2026-12-23

## Decision

`spork fit MODEL` ends with 8 when the label is "will not fit". It ends with 0 for "fits",
"streams from disk" and "tight". It ends with 1 when Spork has no verdict. `spork fit --all` ends
with 0 when it has the list, whatever the labels say. No flag changes this.

## Why

A script asks the question before a load, so the exit code is the answer. A swap refuses only the
label "will not fit" (D1508), and the command draws the line at the same place. A missing verdict
is not a fit, so it does not end with 0. The code 6 means that Spork refused the request, and here
Spork answered it.

## Rejected

- Exit 0 for every verdict, with a flag that changes it: a script that forgets the flag reads a
  refusal as a fit. In `spork doctor`, `--check` takes the ID of a check, so the same name would
  mean two things.
- Exit 0 as for a failed finding of `spork doctor`: a report has many findings, and this command
  answers one question.
- A failure for "tight": such a load often works.
- A failure of `--all` when one model does not fit: a library often holds one.
