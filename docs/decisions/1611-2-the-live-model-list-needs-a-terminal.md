# D1611-2: The live model list needs a terminal

Date: 2026-12-24

## Decision

`spork ps --watch` reads the event stream. At each event of the fleet it reads the list again from
the routes that `spork ps` uses. It refuses to run in a pipe or with `--json`, as a wrong use.
Ctrl+C ends it with 130, and it prints nothing then. A terminal that cannot redraw a screen gets
the list once, and one line on standard error says why.

After the first list, a stream that ends, or a machine that is busy, does not end the view. The
view ends when Spork has stopped. Before the first list, an error ends the command as it does for
`spork ps`.

## Why

An event can be lost, and the list has an order and a filter of its own. A read of the list gives
the same rows as `spork ps`.

A script that asks for a live list and gets one list with exit 0 would take it for the end of the
work. `spork ps --json` gives a script the same data.

The load of a model can make the machine busy for many seconds. That is when a person watches.

## Rejected

- A list built from the data of the events: a second copy of the state, which a lost event breaks.
- A read of the list at a fixed interval: it asks the daemon when nothing changed.
- One list and exit 0 in a pipe: see above.
