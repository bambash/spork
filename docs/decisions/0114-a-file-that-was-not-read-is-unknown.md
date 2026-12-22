# D114: A file that was not read is unknown

Date: 2026-12-22

## Decision

Adds to D110. A file that was not read is unknown, and no store writes over it. The daemon starts without it: a store refuses a change, or keeps new entries in memory and joins them later. This decision adds no other file that stops a start; the state file of the fleet still does. Rejected: a refused start for every store, and a save under a new name.

## Why

A held file is a passing state. A usage file must not keep a person out of a model.
