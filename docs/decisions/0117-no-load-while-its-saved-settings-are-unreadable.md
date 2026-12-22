# D117: No load while its saved settings are unreadable

Date: 2026-12-22

## Decision

Adds to D114. A load is refused while the saved launch settings of its model cannot be read, before anything stops. Rejected: a load with the defaults and a warning in the log.

## Why

A load with other settings than the saved ones changes what a person configured, and nothing on the screen says so.
