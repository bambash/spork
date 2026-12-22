# D26: A console break event stops an engine

Date: 2026-12-19

## Decision

Spork asks an engine to stop with a console break event to the process group of its first process, sent by a hidden helper command (`spork proc-signal`), and ends the process tree after the grace time.

## Why

Windows has no signal for another process. The helper attaches to the engine's own hidden console, so the daemon keeps its console, and no window message or remote thread is needed.
