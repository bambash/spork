# D1451: The device report says what Doctor found

Date: 2026-12-22

## Decision

Adds to D57. The Doctor part of the device report gives the summary of each finding that is
not ok, through the cleaner of the report. The summaries of `env.ports` and `device.wifi` end
before the names of programs and adapters. The explanation and the evidence stay out. The
report also withholds the short form of a host name, the rest of a host name that has a dot, a
network address and a mail address.

## Why

The title of a check states the good case, so a warning with its title reads as the opposite
of what Doctor found. A list of running programs says something about the person, and a
maintainer does not need it.

## Rejected

- The title with a clearer status: the sentence still states the good case.
- The evidence too: it holds folders, ports and names.
