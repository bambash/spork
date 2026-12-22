# D109: Undo gives back only the rights that remain

Date: 2026-12-22

## Decision

Adds to D98. Undo gives only the rights that the file had before the setup and still has. A file that is owner only as Spork left it gets the first rights back. Undo gives owner-only rights to a file whose restored content has a value in the key field of the tool, or a gateway key anywhere, whatever the record says. A value that the person had in that field before the setup also keeps the file owner only.

## Why

A user or a tool can change the rights after the setup. Too closed is safe, too open is not.
