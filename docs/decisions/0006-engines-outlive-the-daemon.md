# D6: Engines outlive the daemon

Date: 2026-12-18

## Decision

Engines outlive the daemon; re-attach by process ID and creation time.

## Why

A Spork update or crash must not unload a 60 GB model.
