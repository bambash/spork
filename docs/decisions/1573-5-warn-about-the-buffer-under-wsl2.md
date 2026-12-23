# D1573-5: Warn about the buffer of Basalt under WSL2

Date: 2026-12-23

## Decision

Adds to D1573-4. On an RTX Spark under WSL2, the memory check warns when Spork has no memory limit
and 45% of the RAM that Linux reports is at least 8 GiB. Basalt locks at most that part in one buffer
when no `resident-budget-gib` is set. The check compares that most, not the buffer that a load takes.
The warning names three ways to lower the RAM, in this order: the launch setting `resident-budget-gib`,
a lower `memory` value in `.wslconfig` on Windows, and `MemoryMax` on the systemd unit that runs Spork.
The warning stays after `resident-budget-gib` is set, because the check does not read the launch
settings. No other machine gets the warning.

## Why

The trial (FN-88) gives two points for the compared value. At a memory value of 12 GB, 45% of the
11.65 GiB that Linux reports is 5.24 GiB (arithmetic from the trial's total), and a load that took a
2.97 GiB buffer ran to the end. At 20 GB, 45% is 8.77 GiB, and a trial stopped a load with that buffer
while the free RAM of Windows fell. The threshold of 8 GiB lies between 5.24 GiB and 8.77 GiB. Nothing
between those two values is measured, so 8 GiB marks a line in that gap, not a measured limit.

## Rejected

- Warn at every buffer: a load at 12 GB ran with 2.97 GiB taken, so a warning at 5.24 GiB or below
  would fire on a machine that works.
- Set a limit for the person: Spork cannot see how much RAM Windows can spare, and a limit that Spork
  writes to `.wslconfig` or to a unit changes a setting of the system (D1573).
