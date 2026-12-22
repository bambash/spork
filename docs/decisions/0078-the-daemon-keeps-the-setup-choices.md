# D78: The daemon keeps the setup choices

Date: 2026-12-21

## Decision

Adds to D67. The daemon keeps the person's setup choices (dismissed, finished, a first reply in setup, the skipped steps) in `state\setup.json` through `GET` and `PUT /api/v1/setup`. What is done still comes from the state that the daemon reports. A file that cannot be read counts as no choice.

## Why

A second device must agree with the first, and a skip must survive a restart. A stored fact could disagree with the machine, and a choice cannot.
