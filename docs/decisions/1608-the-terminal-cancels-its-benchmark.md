# D1608: The terminal cancels its benchmark

Date: 2026-12-24

## Decision

Adds to D1606 and D1604-2. `spork bench` loads the model by the rules of `spork load`, and then
starts the benchmark. The daemon still loads no model for a benchmark. Ctrl+C cancels the benchmark
and ends the command with 130. A second Ctrl+C ends the wait for the cancel. Ctrl+C during the load
has the effect that it has in `spork load`. While another benchmark runs, the command refuses before
it loads or unloads a model. The command has no flag for the cases, because the route takes none.

## Why

A load and a download stay useful after the command ends. A benchmark that nobody reads only holds
the model. A swap would end the benchmark of another client. One fixed set of cases keeps the
results of the terminal and of the workbench comparable.

## Rejected

- Ctrl+C ends the wait only, as for a download: the benchmark would hold the model for minutes.
- A load in the benchmark route: a benchmark measures what is loaded, and the load has its own rules.
- A flag for the cases in the command alone: a result would then differ from one of the workbench.
