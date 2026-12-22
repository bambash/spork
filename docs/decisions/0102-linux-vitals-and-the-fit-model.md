# D102: Linux vitals and the fit model

Date: 2026-12-21

## Decision

Adds to D9 and D88. A vitals sample names Linux as its system. On Linux the fit model leaves out the commit limit when the system does not enforce it, never runs the page-file rule, and leaves the locked-RAM limit unknown. A verdict lists only the limits that apply. The panel shows the free RAM step, not the page file step, for a binding commit limit on Linux.

## Why

Linux hands out memory past `CommitLimit` by default. A separate GPU has its own memory. The page-lock ratio and the page-file rule are measured with the Windows driver, so they can prove neither a pass nor a failure on Linux.
