# D1381-2: A left process does not keep its files

Date: 2026-12-22

## Decision

Adds to D113. A process that Spork left running does not count as a use of its model or engine copy.

## Why

Spork sends a left process no signal, and a stop of the instance does nothing for it. Counting the process as a use would block the delete of a model or an engine copy because of a process that Spork does not manage.

## Rejected

- Count a left process as a use. The person then cannot delete a model because of a process that may belong to another program.
