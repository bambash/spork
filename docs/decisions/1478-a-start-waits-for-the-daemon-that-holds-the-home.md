# D1478: A start waits for the daemon that holds the home

Date: 2026-12-23

## Decision

When the daemon of `spork start` ends with `already_running`, the command goes on looking for the
daemon that holds the home, until the 20 seconds of a start are over. Then it reports the error of
its own daemon. Every other end of the daemon is reported at once.

## Why

Two starts at the same moment start two daemons. The one that loses waits 2 seconds for the run file
of the other. A busy machine can need longer than that between the lock and the run file. The
command then reported an error although Spork was starting.

The command reads the code in the start log, which it already prints in its error.

## Rejected

- **A longer wait for the lock in the daemon.** `spork serve` in a terminal would then wait as long
  before it says that Spork runs.
- **An exit code of its own for `already_running`.** The start log already carries the code.
- **A try of the lock by the command.** The command would hold the lock for a moment, and a daemon
  that starts in that moment could lose it.
