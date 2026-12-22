# D32: Exclusive bind of the listeners

Date: 2026-12-19

## Decision

The control listener and the gateway bind with exclusive use of the address and port. A bind that finds the address in use tries again for up to 1 second.

## Why

With exclusive use, a second bind of the same address and port is always refused. Without it, the answer depends on the Windows version, the accounts and the socket options. Microsoft documents that such an address can stay taken for a time after its listener closed. The reference machine freed it at once in every case that was measured, so the retry is a short guard for the documented case and not a need that was seen.
