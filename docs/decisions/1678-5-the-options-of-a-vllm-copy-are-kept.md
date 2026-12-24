# D1678-5: The options of a vLLM copy are kept across a restart

Date: 2026-12-24

## Decision

Spork keeps the options that it reads from the help text of a vLLM copy in
`cache\engine-options.json`. It uses them at the next start while the Spork program, the
version of the copy, its program, its package record and its pyvenv.cfg keep their size and
change time. A check of the copy drops its saved options. Spork still probes the copy before
each use, so a copy that cannot run is skipped.

## Why

The help text takes about half a minute and more than a gigabyte of memory on the reference
machine. Without the saved options, each start of Spork pays for it again.

## Rejected

- The version as the only key: an install of the same version can change the options.
- The record in `state\engines.json`: that file holds the choices of the user. It never holds
  what a start needs.
- The same for Basalt and llama.cpp: their help is quicker, and no measurement shows a
  problem with it.
