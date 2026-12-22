# D27: The launch plan holds the stop rule and the readiness timeout

Date: 2026-12-19

## Decision

The stop rule and the readiness timeout are data in the launch plan. Adapters are held in a registry that the daemon builds.

## Why

The fleet can save a plan's stop rule and use it after a restart. An adapter stays a set of pure answers that a contract test can check. Supersedes the `Stop` method of the first draft.
