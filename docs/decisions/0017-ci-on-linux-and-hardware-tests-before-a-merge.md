# D17: CI on Linux and hardware tests before a merge

Date: 2026-12-18

## Decision

CI runs on Linux; Windows-only code is cross-vetted in CI and tested on hardware before merge.

## Why

The CI system has no Windows Arm64 agent.
