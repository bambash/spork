# D1334: One popup for a model that did not load

Date: 2026-12-23

## Decision

A new popup of a failed load takes the place of an older popup of a failed load with the same
model name. The older notification stays unread in the list. While the focus is in the popups, the
older popup stays (D1431).

## Why

Two popups with the same title give one fact twice, and only the newest failure is on the row.
Two models can have the same name. Their popups have the same words, so one popup is enough.

## Rejected

- One notification for each model in the daemon: the list would lose the earlier failure.
