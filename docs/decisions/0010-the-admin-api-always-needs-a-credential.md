# D10: The admin API always needs a credential

Date: 2026-12-18

## Decision

The admin API needs a token or a workbench session, even on loopback. D30 says how the workbench holds its session.

## Why

Loopback is open to every user and every browser tab on the machine.
