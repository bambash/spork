# D107: Doctor on Linux

Date: 2026-12-21

## Decision

Adds to D88 and D102. On Linux, Doctor leaves out the checks of Windows facts. It warns about the commit limit only when the overcommit mode was read and is 2.

## Why

A check that can only say that the system is not Windows helps no one. With the default mode, a charge above the limit is normal.
