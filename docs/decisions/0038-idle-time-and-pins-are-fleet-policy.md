# D38: Idle time and pins are fleet policy

Date: 2026-12-19

## Decision

The idle time and the pinned models are the policy of the fleet. The fleet state file keeps them, and the workbench changes them with PUT /api/v1/fleet/policy, not in the config file.

## Why

The fleet applies a change at once while it runs; the daemon reads the config file at start only. Pins are state about models, and the idle time belongs beside them.
