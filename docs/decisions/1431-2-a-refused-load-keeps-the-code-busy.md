# D1431-2: A refused load keeps the code busy

Date: 2026-12-22

## Decision

A load that an unconfirmed unload refuses keeps the code `busy`. The workbench reads the
state of the instance that the refusal names, and says which model to unload.

## Why

The detail of the refusal already tells the two cases apart: it names the instance. The
code is what scripts and the command line read, so a change of the code would change their
answer. The text of the workbench comes from the state of the named instance.

## Rejected

- A new code `unload_not_confirmed`. It changes the answer for scripts, the command line and
  the gateway. An older workbench does not know the code, so it would show a generic text.
