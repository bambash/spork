# D95: The state file keeps the engine process tree

Date: 2026-12-21

## Decision

Adds to D81 and D91. The state file keeps the identities of the processes that an engine started, 64 at most. A new daemon ends them when the first process of the engine ended while no daemon ran. A recorded process needs a matching process ID and creation time, and on Linux a known and equal boot ID. The program name proves nothing. A proven process that cannot be ended keeps the place taken.

## Why

A new daemon cannot reach the group of an engine whose first process has ended, and a worker can keep its GPU memory. A process that goes on is a smaller fault than the end of a process of another program.
