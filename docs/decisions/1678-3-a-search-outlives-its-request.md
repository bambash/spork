# D1678-3: A search for an engine copy outlives its request

Date: 2026-12-24

## Decision

A search for the copy of an engine runs under the life of the daemon, one for each engine. A
client that leaves ends its own wait and not the search. A call that was already waiting when
the folders changed can still get the answer of the search it waited for. A copy that is kept
is given without a wait for a search of another engine. The limits of the adapters for each
program stay.

## Why

The help text of vLLM takes about as long as a client waits. A search that ended with its client
could never succeed.

## Rejected

- A time limit with the copy of the last check as the answer: the record of a copy holds no
  options, so the launch settings of the model would be empty.
- A read of every help text at the start: the one of vLLM takes more than a gigabyte of RAM,
  which a loaded model may need.
