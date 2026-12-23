# D1516-3: The engine failure notice stays until a person closes it

Date: 2026-12-23

## Decision

Adds to D1516. When the engine of a loaded model fails inside a request, Spork raises one
notification of the kind `engine_fault` for each load. Spork does not withdraw it when the
engine serves again. A person reads it or dismisses it. The notification holds the name of the
model and no other parameter.

## Why

- An engine can fail while no person watches the workbench. The notification is then the record
  that a person finds later.
- The notification holds no text of the engine. The text can hold a path or a part of a request,
  so it stays on the Models page, where it shows only when it is plain (D1516).

## Rejected

- Withdrawing the notification when the engine serves again. A person who was away would not
  learn that the engine failed.
