# D1609-2: The view shows the speed of the last streamed reply

Date: 2026-12-24

## Decision

`spork top` shows the decode speed of the last streamed reply of the loaded model, from the request
log. The column is named `LAST SPEED`. Without such a reply since the load, it shows `-`.

## Why

The gateway knows the speed of a reply at its end, from the token count of the engine. No route
gives a speed for a reply that still runs. The name of the column says what the number is.

## Rejected

- **A rate from the change of the usage totals.** The totals change at the end of a reply, so the
  rate would be zero during a reply and too high after it.
- **A new field for a live rate.** The command calls only routes that the daemon has.
