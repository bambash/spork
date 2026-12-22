# D1431-2: A refused load keeps the code busy

Date: 2026-12-22

## Decision

A load that an unconfirmed unload refuses keeps the code `busy`. The workbench reads the
state of the instance that the refusal names. When that instance is stopped with the failure
`stop_failed`, the workbench says which model to unload.

## Why

The refusal names an instance in its detail, and the state of that instance in the list tells
this case from a load of another model. The code is what scripts and the command line read, so
a change of the code would change their answer.

## Rejected

- A new code `unload_not_confirmed`. It changes the answer for scripts, the command line and
  the gateway, and an older workbench does not know it.
