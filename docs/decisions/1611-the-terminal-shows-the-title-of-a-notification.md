# D1611: The terminal shows the title of a notification, and no text or parameter

Date: 2026-12-24

## Decision

Adds to D43 and D1607-2. `spork notifications` prints the ID, the time, the kind, and the title of
each notification. The command line holds its own copy of the titles, and a test compares each one
with the string table of the workbench. It prints neither the text under the title nor the
parameters, also not with `--json`.

The list marks nothing as read. `spork notifications dismiss` asks for no confirmation.

`spork status --json` has `unread_notifications`. It is `null` when Spork did not give the number.

## Why

A person must see the same title in the terminal and in the workbench. The daemon sends no words.

A parameter can hold the text of an installer, and that text can hold a path. The output of a list
goes into scripts and issue reports (D1604).

A script that lists the notifications must not change them. A dismiss deletes no file and no
setting, and the workbench asks nothing.

A number of 0 for a daemon that did not answer would be false.

## Rejected

- The words in the answer of the API: D43 keeps them out.
- The parameters in the JSON: one of them can hold a path.
- A read mark for each notification that the command lists: a script would hide it from the owner.
