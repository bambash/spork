# D1435-3: The demo ends the process before it reports a failed stop

Date: 2026-12-22

## Decision

Adds to D1435. The setting `fail` of the fake engine has the values `stop` and `load-stop`.
With them, the demo reports the first two stops of the engine as failed. The demo ends the
real process before it reports a failed stop. Only `spork serve --demo` builds this code
path.

When no process that Spork recorded for an instance runs, the messages about the failed stop
name no process number and tell no person to end a process. The rule is the fleet's. It holds
in every daemon, and it covers the failure message and the field `stop_unconfirmed`. Both take
the same words. While a recorded process may still run, the failure message names the process
as before.

The text that Spork writes names no process number when no process runs. The text of a system
error that Spork passes on can name one. The demo reports a fixed text, so the demo names none.

## Why

An unconfirmed stop is rare on a real machine. A person needs a demo to see the pages for it,
and the checks in a browser need the same state each time. A demo must leave no process
behind. It must not tell a person to end a number that can belong to another program.

## Rejected

- An engine that ignores the stop. Spork ends such a process by force, so the state never
  appears.
- A worker process that outlives the engine. The demo would leave a real process behind.
- A message that the demo alone changes. A real daemon can reach the same state, and its
  message must be as true as the demo's.
