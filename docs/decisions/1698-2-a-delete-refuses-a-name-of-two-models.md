# D1698-2: A delete refuses a name of two models

Date: 2026-12-24

## Decision

Adds to D1698. `spork models rm` takes the model ID first. Else it takes the served name, the
short name and the display name as one set of names. When a text fits two models in any of these
ways, the command deletes nothing and lists them. It takes no start of a name, and a loaded model
does not win.

## Why

A delete is final. With an order between the names, a text that named one model by its display name
could name another model by its served name after a new file arrives.

## Rejected

- **The order of `spork load`.** `--yes` deletes without a question, so a wrong pick loses files.
