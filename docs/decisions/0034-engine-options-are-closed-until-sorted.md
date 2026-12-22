# D34: Engine options are closed until sorted

Date: 2026-12-19

## Decision

An option of an engine build is closed until its adapter has sorted it. The adapter reads the options of a build and offers only the ones that its own table names as open.

## Why

An engine gains options with every release, and a new option can open a listener, load a script or read a file. A list of refused options cannot name an option that does not exist yet. An allow-list fails closed.
