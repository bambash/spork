# D1381: A take-over without a proof needs the key

Date: 2026-12-22

## Decision

Adds to D91, D113 and D120. Changes D91 for one case: a proven identity and a process table that cannot name the program.

When the record does not prove the process, Spork takes an engine over only when the server on its port refuses a request without the key of the instance and takes the same request with it. This is the case of a Linux record without an equal boot ID. A Windows record has no boot ID, and its stamp proves the process. For it, a key question is asked only when the process table cannot name the program.

When the process table cannot name the program and the identity is proven, the same answer takes the place of the program name.

When the record does not prove the process and the process table cannot name the program, the process is left running. No key question is asked.

Without the answer, the process is left running. An engine whose program was not read is never stopped by a take-over.

## Why

The key was made for this one start, so a server that refuses a request without it started in this run of the system. A ready answer alone can come from any server on the port.

## What the check does not show

- It does not read which process holds the port.
- It sends no wrong key. A server that refuses a request with no key and takes any key passes.
- A server that answers 401 or 403 to a request with no key receives the engine key. The key goes only to the loopback address and the saved port.
- It does not show in which run of the system the process started. The boot ID does that, and the check does not replace it.

## Rejected

- Make `Ready` strict: it runs all through a load, and a busy engine would then look like a wrong one.
- A second try or a wait for the process table: `New` would block. With a proof, the name adds nothing that the key does not prove better.
- Read the owner of the port: it needs new system code on both systems. It ties the port to a process, which the key does not do. It does not show in which run of the system the process started, so it does not replace the boot ID.
