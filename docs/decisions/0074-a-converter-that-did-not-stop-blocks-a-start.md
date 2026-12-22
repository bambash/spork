# D74: A converter that did not stop blocks a start

Date: 2026-12-21

## Decision

A converter that did not stop counts as a running conversion while the system reports its process alive, so the fleet starts no engine beside it. A swap reserves the start of the new model before it stops the old one; a conversion that reserved first refuses the swap, and the old model keeps serving. This supersedes the swap clause of D63. The gateway answers a load that a conversion refuses with `Retry-After: 60`.

## Why

A conversion and a model never run together, also after a failed stop. The owner keeps a model while a conversion holds the machine. Spork does not know when a conversion ends, and a retry each minute costs one answer from memory.
