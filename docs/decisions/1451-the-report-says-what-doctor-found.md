# D1451: The device report says what Doctor found

Date: 2026-12-22

## Decision

Adds to D57. The Doctor part of the device report gives the summary of each finding that is
not ok, through the cleaner of the report. The summary of `env.ports` or `device.wifi` that lists
programs or adapters ends before the names. The explanation and the evidence stay out. The
report also withholds the short form of a dotted host name when it has a letter, the rest of a
dotted host name when that rest has a dot itself, the domain part of a Windows user name (the part
before the separator), a network address and a mail address. A network address is an IPv4 or IPv6
address, with or without a port, or four numbers with dots anywhere in a value. So a version of
four numbers is withheld too.

## Why

The title of a check states the good case, so a warning with its title reads as the opposite
of what Doctor found. A list of running programs says something about the person, and a
maintainer does not need it.

## Rejected

- The title with a clearer status: the sentence still states the good case.
- The evidence too: it holds folders, ports and names.
