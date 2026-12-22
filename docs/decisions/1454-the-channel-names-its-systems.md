# D1454: The channel of an engine names the systems that it covers

Date: 2026-12-22

## Decision

Adds to D1460. The release channel of an engine says for which systems the engine has releases.
Spork leaves out a channel that does not cover the system it runs on. The field `has_channel` of
the repository answer is the one place where a client reads this. To decide whether Spork installs
an engine, the workbench and the command line never compare the name of a system.

An install of an engine without a channel on the system is refused with the code
`engine_channel_not_found`, before any request leaves the machine.

## Why

The rule belongs to the knowledge of the releases: the same code picks the archive for a system.
Before, the workbench offered the install of llama.cpp and vLLM on Linux, and the refusal came
after a click.

## Rejected

- **A field on the engine list.** It is a second owner of a fact that the repository answer
  already has.
- **A list of engines for each system in the daemon.** It repeats what the picker of the archive
  knows, and the two can differ.
- **A new error code.** The present code already names the refusal to install an engine.
