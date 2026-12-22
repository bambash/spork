# D39: A ready engine survives a daemon stop

Date: 2026-12-19

## Decision

Replaces D35. A daemon that stops leaves a ready engine running, and the next daemon takes it over (section 6.2). An engine that is still loading is stopped. `spork stop --engines` unloads every model first. The fleet keeps the engine key in a file of its own in the instance folder, for the owner only.

## Why

A rebuild or an update of Spork must not cost a model load (D6). An adapter can give the key to its engine by the environment alone, so the next daemon needs a copy that it can read. A key file is already how two engines get their key, and the folder and the file admit the owner only.
