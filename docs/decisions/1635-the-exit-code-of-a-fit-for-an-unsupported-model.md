# D1635: The exit code of a fit for an unsupported model

Date: 2026-12-23

## Decision

Changes D1607 for one case. `spork fit MODEL` ends with 6 and `[model_not_supported]` when the engine does not
support the model, whatever the label says. The label does not change. With `--json`, `unsupported`
is `true`, and the document is still printed.

`spork fit --all` still ends with 0. It names each such model below the table.

## Why

D1607 ends "fits" with 0, and a script then starts a load that Spork refuses. `spork load` ends with
6 and the same code for this model, so both commands give one answer. `spork fit` already ends with 6
for a draft model. Here the 6 stands for the refusal of the load that the fit answers for.

The label speaks about memory only, and that part of the answer is right.

## Rejected

- Exit 8: it means that the memory is too small. Here an update of the engine helps.
- Exit 1: it means that Spork has no verdict.
- A new label: the workbench and the API share the labels.
