# D1573-5: Warn about the buffer of Basalt under WSL2

Date: 2026-12-23

## Decision

Adds to D1573-4. On an RTX Spark under WSL2, the memory check warns when Spork has no memory limit
and the buffer that Basalt locks is at least 8 GiB. That buffer is 45% of the RAM that Linux reports.
The warning names three ways to lower the RAM, in this order: the launch setting `resident-budget-gib`,
a lower `memory` value in `.wslconfig` on Windows, and `MemoryMax` on the systemd unit that runs Spork.
No other machine gets the warning.

## Why

In a trial on an RTX Spark, a load with an 8.77 GiB buffer was stopped with 4,079 MiB of RAM free on
Windows. A load with a 2.97 GiB buffer ran to the end (FN-93). The threshold lies between those two
sizes. Nothing between them is measured, so 8 GiB marks a line in that gap, not a measured limit.

## Rejected

- Warn at every buffer: a buffer of 2.84 GiB ran in the trial, so a warning there would fire on a
  machine that works.
- Set a limit for the person: Spork cannot see how much RAM Windows can spare, and a limit that Spork
  writes to `.wslconfig` or to a unit changes a setting of the system (D1573).
