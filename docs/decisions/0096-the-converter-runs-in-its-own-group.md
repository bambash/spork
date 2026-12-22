# D96: The converter runs in its own group

Date: 2026-12-21

## Decision

Adds to D74 and D81. The converter of a prep job runs in a group of its own. Prep ends the group before it verifies a pack. A group that is not proven empty fails the job and keeps its work folder. A known member that still runs counts as a running conversion. A group that no stop can reach counts as ended. Prep saves no member.

## Why

A process that goes on can write in a pack after its hash check, and it holds memory. After a daemon restart, a saved member would need a proof of its own.
