# D28: The config file holds only changed settings

Date: 2026-12-19

## Decision

The config file holds only the settings that differ from the defaults. Spork writes the file itself and does not keep comments.

## Why

A new default reaches every user who did not choose otherwise. A file that Spork can always write back exactly is worth more than hand comments in it.
