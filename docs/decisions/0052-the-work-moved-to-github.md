# D52: The work moved to GitHub

Date: 2026-12-20

## Decision

The work moved to the public GitHub repository `bambash/spork`: issues, pull requests, CI and releases. GitHub Actions gates a merge with the `Required checks` job of the `PR` workflow and the `Private terms` scan. Varroa builds from the `Jenkinsfile` and gates no merge. release-please cuts the releases, and the rolling pre-release of every merge ends. Adds to D17: Go also builds and tests on a hosted Windows on Arm64 runner; the tests that need an RTX Spark still run with `tools/preflight.ps1` before a merge.

## Why

A contributor must see the checks that judge a change and read their logs. Varroa never builds a pull request from a fork, and its logs are not public. A tagged release with checksums and an attestation replaces a pre-release that changed with every merge.
