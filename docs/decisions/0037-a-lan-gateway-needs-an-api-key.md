# D37: A LAN gateway needs an API key

Date: 2026-12-19

## Decision

Replaces D36. The gateway binds an address that other machines reach only while at least one API key exists. A save of such an address without a key is refused; a start with one falls back to `127.0.0.1` and reports it; the last key cannot be revoked while the address is such an address.

## Why

Keys exist now, so the open LAN of D36 is no longer needed. A start must not fail for a setting that the user can fix in the workbench, so it falls back to loopback rather than to no gateway.
