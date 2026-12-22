# D1389: Every failed proof is one refusal

Date: 2026-12-22

## Decision

Adds to D116. For a tool with a key in its settings file, every failure to make the folder, the copy or the empty stand-in counts as a missing proof. Apply answers `integration_cannot_apply`, creates no key and does not write the journal. The log lines of the proof hold the system error and no path.

## Why

A file system can report any error when it cannot make a file owner only. The person can do the same thing in each case: start the tool with `spork launch`.

## Rejected

- A list of errors that count as a refusal: an error that is not on the list has no stable code.
- A code for each cause: the remedy is the same.
