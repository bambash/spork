# D127: Addresses of engines and Hugging Face repos

Date: 2026-12-22

## Decision

Adds to D112. An engine and a Hugging Face repo have an address in the query: `/models/engines?engine=<id>&version=<v>` and `/models/discover?repo=<owner>/<name>`. An address of a repo asks the Hub when it opens. An arrow key on the tab row replaces the history entry.

## Why

The daemon answers 404 for a path with a dot, so a query carries the name. An address holds only an engine ID, a version or a public repo name, never a search, a path or a key.
