# D94: The home-private fix of Doctor

Date: 2026-12-21

## Decision

Adds to D83 and D84. The Doctor fix `home-private` makes the home folder private after a confirmation, and an undo puts the old access rights back. The journal of Doctor writes to an open home; `Ensure` still refuses it.

## Why

An open home refuses every start, and the daemon does not start, so the command line is the only way to fix it. The old rights are recorded before the change, so the undo can put them back exactly. A failed change puts them back at once.
