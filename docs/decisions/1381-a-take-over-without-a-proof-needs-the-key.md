# D1381: A take-over without a proof needs the key

Date: 2026-12-22

## Decision

Adds to D91, D113 and D120. Changes D91 for a process table that cannot be read. Without an equal boot ID, Spork takes an engine over only when the server on its port refuses a request without the key of the instance and takes the same request with it. The same answer takes the place of the program name when the process table cannot be read and the identity is proven. Without that answer the process is left running.

## Why

The key was made for this one start, so a server that needs it started in this run of the system. A ready answer alone can come from any server on the port.

## Rejected

- Make `Ready` strict: it runs all through a load, and a busy engine would then look like a wrong one.
- A second try or a wait for the process table: `New` would block. With a proof, the name adds nothing that the key does not prove better.
- Read the owner of the port: it needs new system code on both systems and proves less than the key.
