# D7: Files instead of a database

Date: 2026-12-18

## Decision

Files, not a database: TOML config, JSON state, JSON-lines history.

## Why

Small data, simple backup, nothing to migrate, smaller binary. Revisit if queries need it.
