# D71: Version folders named by a build tag

Date: 2026-12-21

## Decision

A version folder can be named by a build tag: `b<digits>` for upstream, and `b<digits>-mix-<commit>` for Unsloth. For upstream, Spork ignores the pre-release mark of a build release, because the project marks every build.

## Why

Otherwise no upstream build is ever the latest release or an update.
