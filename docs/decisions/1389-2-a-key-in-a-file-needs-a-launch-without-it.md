# D1389-2: A key in a file needs a launch without it

Date: 2026-12-22

## Decision

Adds to D116. A tool can have its gateway key in its settings file only when `spork launch` starts it without that file. The integrations refuse to build with any other tool. Every refusal of the proof names that launch.

## Why

A refusal must name a remedy that works on that system. Spork follows no link, so a moved settings folder cannot be linked back to its place.

## Rejected

- A text about another drive or another account: no tool shows it, so no test and no person checks it.
