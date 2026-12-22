# D54: Demo mode uses a temporary home

Date: 2026-12-20

## Decision

Demo mode runs in the foreground only (`spork serve --demo`), in a new temporary home folder that it removes when it stops, on ports that the system chooses unless a flag names them. A demo daemon restores no fleet state and stops its own engines when it stops. `spork start` and `spork restart` have no `--demo`. A client command reaches a demo daemon only with `SPORK_HOME` set to its home folder.

## Why

A demo must be safe beside a real daemon: it may not read or change the real home folder, end a real engine, or take the default ports.
