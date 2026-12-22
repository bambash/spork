# D113: An unproven process is left alone

Date: 2026-12-22

## Decision

Adds to D91 and D95. A recorded process that Spork cannot prove is left alone, and its instance ends with the code `left_running`. On Linux, every stop of a recorded process needs a known and equal boot ID. A take-over without one saves the boot ID of now.

## Why

A record of an earlier build has no boot ID, and a process that goes on is a smaller fault than the end of a process of another program.
