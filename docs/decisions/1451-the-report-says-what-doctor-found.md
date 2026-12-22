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
four numbers is withheld too. The kernel, the driver version and the engine version are the exception: Spork reads them from the system itself, and the report checks each against its own strict form and shows a value that has that form and holds no private word. The kernel form is three numbers, or three or four numbers followed by a suffix such as `-microsoft-standard-WSL2`. The driver form is two or three numbers. The engine version form is a letter and a number with optional dotted numbers, or two or three numbers. A value of one of these fields that does not have its form goes through the general rule, so it is withheld when it looks like a path or an address.

## Why

The title of a check states the good case, so a warning with its title reads as the opposite
of what Doctor found. A list of running programs says something about the person, and a
maintainer does not need it.

## Rejected

- The title with a clearer status: the sentence still states the good case.
- The evidence too: it holds folders, ports and names.
