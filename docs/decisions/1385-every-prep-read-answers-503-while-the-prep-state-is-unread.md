# D1385: Every prep read answers 503 while the prep state is unread

Date: 2026-12-22

## Decision

Adds to D114. While the prep state file cannot be read, each prep route answers 503 with the code `state_unreadable`: the overview, the job list, the plan and the cancel. A model load does not wait for the prep state. A converter that only a damaged state names is written to the log, and Spork never stops it.

## Why

An empty list says that nothing ran. A held file is rare and short, and it must not keep a person out of a model. A damaged file proves no process, so a stop on its word could end a process that Spork does not own.

## Rejected

- An overview with a flag for the unread file: the page would need a new wire type and a new state, and the page already shows an error with the reason and a second try.
- A refused model load while the state is unread: a held file would keep a person out of a model. After the file can be read, Spork stops a converter that the state proves, or refuses loads while it runs. A load before that runs beside it.
