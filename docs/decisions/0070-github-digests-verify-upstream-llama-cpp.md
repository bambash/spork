# D70: GitHub digests verify upstream llama.cpp

Date: 2026-12-21

## Decision

An upstream llama.cpp release has no checksum file and no signature. Spork takes the SHA-256 digest that the GitHub release API states for each asset, and names it as a GitHub checksum. A release without that digest is `checksum_missing`. Both sources are unverified and need the acceptance of the repository.

## Why

A checksum from the forge proves that the download is complete. It does not prove who built the file, and the page says so.
