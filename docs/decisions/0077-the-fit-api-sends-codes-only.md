# D77: The fit API sends codes only

Date: 2026-12-21

## Decision

The Go side sends codes only. The workbench writes every word of the fit page from the codes, so an answer holds no sentence for a person.

## Why

One place holds the words of the page, and the codes stay testable in Go.
