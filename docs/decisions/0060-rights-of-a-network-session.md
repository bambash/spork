# D60: Rights of a network session

Date: 2026-12-20

## Decision

A session of the network manages Spork, not the machine: it may manage models, downloads, launch settings, benchmarks, usage, the update check, the model folders and stop. Only the admin token and a session of this machine may change what Spork runs (engine folders, engine installs and removals, engine repositories), who can connect (gateway keys, the gateway address, the workbench address and the password), or other programs (the setup of a coding agent, and Doctor fixes).

## Why

The sign-in is one password over plain HTTP, so a session from the network must not decide what Spork runs, who can connect, or what another program reads.
