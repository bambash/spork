# D1478: A start waits for the daemon that holds the home

Date: 2026-12-23

## Decision

When the daemon of `spork start` ends and the start log holds `already_running` from this start, the
command goes on looking for the daemon that holds the home, until the 20 seconds of a start are over.
Then it reports what the start log holds since the start. Every other end of the daemon is reported at
once.

Two starts at the same moment share the start log. When it holds `already_running`, a command whose
own daemon ended for another reason also waits, and then reports what the log holds, which can be
both messages.

A start during the last moment of an old daemon can take the 20 seconds to report this error.

## Why

Two starts at the same moment start two daemons. The one that loses waits 2 seconds for the lock of
the other, then ends with `already_running`. A busy machine can need longer than that between the lock
and the run file of the winner. The command then reported an error although Spork was starting.

The command reads the code in the start log, which it already prints in its error.

## Rejected

- **A longer wait for the lock in the daemon.** `spork serve` in a terminal would then wait as long
  before it says that Spork runs.
- **An exit code of its own for `already_running`.** The start log already carries the code.
- **A try of the lock by the command.** The command would hold the lock for a moment, and a daemon
  that starts in that moment could lose it.
