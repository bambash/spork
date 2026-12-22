# D73: The advice texts live in Go

Date: 2026-12-21

## Decision

The advice texts for a failed load live in Go, in `internal/advisor`. The workbench shows the words that the daemon sends and holds only the labels around them.

## Why

One set of texts serves the page, the CLI and the API. A rule is tested beside the log excerpt that it matches. The advice holds no log text.
