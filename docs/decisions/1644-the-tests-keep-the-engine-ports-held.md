# D1644: The tests keep the engine ports held

Date: 2026-12-23

## Decision

A test of the daemon takes its ports from the system and holds them. On Linux it holds a
port with a socket that is bound and does not listen. When the engines may use the port,
the test sets `SO_REUSEADDR` on that socket and keeps it open until the test ends. On other
systems the test closes its listener at that point.

## Why

`go test ./...` runs the test programs of several packages at the same time. An engine is
another process and binds its port seconds after the test chose it. On Linux, the system
gave such a port to another test program in that time, and the engine could not listen.

Linux gives a bound port to no listener on port 0 and to no outgoing connection. A listener
that asks for the port by its number can still have it when both sockets have
`SO_REUSEADDR`. Go sets that option on every TCP listener on Linux.

Windows gives the ports of port 0 in rising order, so a released port does not come back
soon. A Windows listener of Go does not set the option.

## Rejected

- A fixed range outside the ports that the system gives: a test takes its ports from the
  system, so that it never meets a program of the person who runs it.
- A second try of the test or of the load: it hides a real failure of a replacement.
- A wider range: the fleet takes the first free port, so more ports do not close the gap
  between the check and the bind.
- A listener that the engine inherits: the real engines take a port number, so the test
  would no longer run the start that Spork uses.
