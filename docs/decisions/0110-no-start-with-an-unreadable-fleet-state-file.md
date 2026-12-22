# D110: No start with an unreadable fleet state file

Date: 2026-12-22

## Decision

The daemon refuses to start with `state_unreadable` when the state file of the fleet exists and cannot be read. It moves, removes and saves nothing. A damaged file is moved aside, and that start removes no instance folder.

## Why

A held file can name an engine that runs. An empty fleet would forget that engine, start a second one beside it, and overwrite the record. A closed fleet would need an unknown state in every service that asks what is loaded.
