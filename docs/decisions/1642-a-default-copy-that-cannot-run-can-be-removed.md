# D1642: A default copy that cannot run can be removed

Date: 2026-12-23

## Decision

Adds to D46. Spork refuses the removal of a copy that it installed only while that copy is the
default and can run. A default copy that cannot run can be removed, also when it is the only copy of
the engine. When it was the only copy, the engine then has no default copy.

The daemon holds the rule. The workbench and `spork engines rm` read the health and the default mark
of the engine list to say it earlier. When the list is old, the answer of the daemon counts.

## Why

The default mark names the copy that a start tries first. When no copy can run, that is the first
copy, so the mark can stand on a copy that no start can use. A copy that cannot run cannot become the
default either, so a rule on the mark alone leaves a broken only copy with no way out.

## Rejected

- No removal of a default copy at all: a broken only copy can then never leave Spork.
- Removal of any default copy after a second question: a start would lose the copy that works.
- A new field of the engine list that says whether a copy can be removed: the health and the mark say
  it already.
