# D91: The boot ID proves a Linux process

Date: 2026-12-21

## Decision

Adds to D39. The state file keeps the boot ID of Linux with each instance. With an equal boot ID, the process ID and the start time prove the first process of an engine, whatever program it runs. With another boot ID, the process has ended, and Spork asks and stops nothing. With no boot ID, the program name must match as before.

## Why

`basalt serve` on Linux replaces itself with Python, so the program name changes while the process stays (FN-49). A start time on Linux counts from the start of the system, so it needs the boot ID to name one process.
