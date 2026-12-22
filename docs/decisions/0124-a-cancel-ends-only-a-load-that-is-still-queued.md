# D124: A cancel ends only a load that is still queued

Date: 2026-12-22

## Decision

Adds to D104. A stop with `while=queued` cancels a queued load only while `replaces.unload` is `not_started`. After that it answers 200 with the instance, and the load goes on. A plain stop ends the load at any time. Rejected: a cancel that keeps the old model, and a cancel that is only reported.

## Why

The stop of an engine cannot be taken back, so a cancel after it left no model loaded. The fleet decides under the lock that marks the unload, so no request falls between the check and the mark.
