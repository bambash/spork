# D1451-2: The device report marks a run of another machine

Date: 2026-12-22

## Decision

Adds to D57. The report compares each picked run with the machine of today, by the rule of the
Bench page. When Spork cannot read this machine, the first run stands in for it. When a run
differs, the table gets the column **Machine**, which names the difference. A fact that a run
does not hold is not a difference. The rule is written in Go and in the workbench, and the tests
of both read `internal/bench/testdata/machine_comparison.json`.

## Why

The facts of the report are those of today. Without a mark, a run of another machine reads as a
run of this one. A report where every run matches has no extra column.

## Rejected

- A refusal of such a run: the result is valid, and the person could not post it.
- A table for each machine: it repeats the head, and the link to the form gets too long.
