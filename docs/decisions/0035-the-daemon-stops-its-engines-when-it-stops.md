# D35: The daemon stops its engines when it stops

Date: 2026-12-19

## Decision

Until the fleet can attach to an engine again, the daemon stops its engines when it stops. D6 stays the goal.

## Why

An engine that outlives a daemon which cannot find it again holds memory that no part of Spork can show or free. The next daemon would have to stop it anyway.
