# D1334: One popup for a model that did not load

Date: 2026-12-23

## Decision

A new popup of a failed load takes the place of an older popup of a failed load of the same
model. The older notification stays unread in the list. While the focus is in the popups, the
older popup stays (D1431).

## Why

Two popups with the same title give one fact twice, and only the newest failure is on the row.

## Rejected

- One notification for each model in the daemon: the list would lose the earlier failure.
