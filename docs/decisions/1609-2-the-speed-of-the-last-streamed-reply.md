# D1609-2: The view shows the speed of the newest reply that has one

Date: 2026-12-24

## Decision

`spork top` shows the decode speed of the newest reply of the loaded model that has a speed, from
the request log. The column is named `LAST SPEED`. A reply that is not a stream, a reply whose first
token is a tool call (D1544), and a reply with fewer than two output tokens have no speed, and the
view skips them. Without a reply that has a speed since the model was ready, it shows `-`.

## Why

The gateway knows the speed of a reply at its end, from the token count of the engine. No route
gives a speed for a reply that still runs. A reply without a speed says nothing about the speed of
the model, so the view shows the newest one that has a speed.

## Rejected

- **A rate from the change of the usage totals.** The totals change at the end of a reply, so the
  rate would be zero during a reply and too high after it.
- **A new field for a live rate.** The command calls only routes that the daemon has.
