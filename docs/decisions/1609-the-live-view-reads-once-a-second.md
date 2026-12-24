# D1609: The live view reads once a second

Date: 2026-12-24

## Decision

`spork top` reads the vitals, the fleet and the policy once a second from their routes. It does not
read the event stream. A read that gets no answer keeps the last frame on the screen, and the first
line says that Spork is busy. When Spork stops, the command ends with 3.

With `--json`, the command prints one line of JSON for each frame, also when its output is a pipe. A
script reads such lines from a pipe, so the pipe gets the same stream as a terminal, without control
codes.

The code that redraws the screen does not know what a frame shows or what starts the next one. A
command that redraws at an event uses the same code.

## Why

The numbers on the screen are the ones that the routes give at that moment. The routes answer from
memory, and one connection serves every read. The stream holds no event that a reader missed, so a
reader of the stream needs the routes as well, and rules for a new connection.

## Rejected

- **The event stream.** It needs the reads of the routes at the start and after each lost event. A
  view that is renewed each second gains nothing from it.
- **An end at the first read without an answer.** A load can make the machine slow for many
  seconds, and that is when a person watches.
