# D20: Loads run one at a time

Date: 2026-12-18

## Decision

Loads run one at a time, and wait in a queue.

## Why

Two loads at once overcommit memory. A queue is kinder than a refusal.
