# D1435: An unconfirmed stop is a field of the instance

Date: 2026-12-22

## Decision

Changes D1431-2. Its decision says that the workbench says which model to unload when the
instance of a refusal is stopped with the code `stop_failed`. That state and code do not name
every such instance. A client can find an instance whose end Spork cannot confirm by its field
`stop_unconfirmed`. An instance that failed on its own keeps its own code, and it has the field
too.

The field does not depend on the failure code. It says whether a stop runs again now, and it
holds a message with the next step.

Through the control API, a start that an unconfirmed stop refuses at once answers 409 with the
code `busy`, and its detail `reason` is `stop_unconfirmed`. A queued replacement whose unload is
not confirmed fails later with the failure code `busy` and no detail. `replaces.instance` then
names the instance to read.

The way out is another unload. Spork ends only a process that it can prove is its own. The
message names the processes that may still run, when there are any, and it tells the person
how to end them.

## Why

A load can fail on its own, and the stop after it can fail too. The instance then keeps the
code of its own failure, because that code says why the load failed. Before this field, a
client could not see from a failed instance that its stop was not confirmed.

## Rejected

- The failure code `stop_failed` for such an instance. It hides why the load failed.
- A new error code for the refused load. Scripts and the command line read `busy`.
- A button that ends a process without a proof. The number can belong to another program.
