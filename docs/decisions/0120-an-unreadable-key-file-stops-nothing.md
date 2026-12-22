# D120: An unreadable key file stops nothing

Date: 2026-12-22

## Decision

Adds to D39, D110 and D113. A key file of a ready engine that exists and cannot be read stops nothing and removes nothing. The instance waits in the state `starting`, the state file keeps it as `ready`, and Spork tries the file every 2 seconds with no limit. When the file reads, the take-over runs again from its first check. A missing key file is still a lost engine. The key check of a gateway request makes one try and does not wait. Rejected: a refused start, and the code `left_running`.

## Why

A held file is a passing state, and a model load is expensive. The fleet knows this engine, so one file must not keep the workbench closed. A wait under the lock of the key check delays every request.
