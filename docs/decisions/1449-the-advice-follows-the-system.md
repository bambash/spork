# D1449: The advice follows the system of the daemon

Date: 2026-12-22

## Decision

Adds to D73. The caller tells the advisor the system of the daemon. A rule can hold a second set of texts for Linux, with its own action and field note. The code of a cause is the same on both systems. The driver floor is R616 on Windows on Arm and R580 on Linux. An unknown system gets the Windows texts.

## Why

A cause such as a small page file does not exist on Linux, and an install of Basalt does not add cuBLAS there. The advisor reads no fact about the system by itself, so a test on any system can check both sets.

## Rejected

- A list of rules for each system: the patterns would be in two places.
- A Linux text about swap or the overcommit mode: the advisor has no reading of them.
