# D1645-2: An interrupted conversion raises a warning at the next start

Date: 2026-12-23

## Decision

Adds to D1645. When Spork settles a conversion that was still running, it sends the last event of
that job. Spork settles it at its start, or at the first read of the state that succeeds after a
read that failed. The job raises `prep_interrupted`, a warning with the name of the source. A job
whose pack is complete raises `prep_finished`. Jobs that ended before send nothing.

An orderly stop of Spork cancels the conversion, and it raises nothing.

## Why

- A conversion does not resume, so its work is lost. A download goes on after a restart and needs no
  notification.
- A crash or a power loss often happens while nobody watches.
- The person who stops Spork knows that it stops.

## Rejected

- Silence, as for an engine install that did not end: a conversion can run for hours, and the person
  would wait for a pack that never comes.
- A failure: nothing is wrong with the model or the converter.
