# D1678-2: A scan of the model folders outlives its request

Date: 2026-12-24

## Decision

Adds to D1575. Spork scans the model folders once in the background when it
starts. A scan runs under the life of the daemon, not under the context of the
request that asked for it. A client that leaves ends its own wait, and the
scan goes on. Each request still gets a scan that began after the request
started, so a list right after a download never shows an old result.

## Why

A scan that ended with its client kept nothing. The next request started from
nothing, so a folder that takes longer than the client waits could never be
listed.

## Rejected

- One shared answer for all waiting clients: a list right after a download
  could miss the new model.
- Keeping the part that a canceled scan read: every client would have to come
  back until the scan is whole.
- A longer limit in the CLI: the workbench and other clients have the same
  problem.
