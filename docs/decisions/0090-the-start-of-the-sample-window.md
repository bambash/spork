# D90: The start of the sample window

Date: 2026-12-21

## Decision

Adds to D75 and D85. The window of samples starts 6 seconds after the last instance ended, or 60 seconds back when that is later. A start that finds no usable sample within 16 seconds of that end keeps the reading from before the load of the ended instance. Without such a reading, as after a daemon restart, it keeps none, and the labels say `no_idle_reading`. With no instance, the kept reading is dropped 16 seconds after the last end. The commit charge of a Basalt load stays a soft term.

## Why

The memory of a pack of 55 GiB was free within 3 s of the stop (FN-21). The 6 s assume that the time grows with the size, up to a share of 96 GiB. A start does not wait for a sample, because a label must not hold up a load. A hard commit charge would refuse a pack larger than the share that loaded with a cap of 8 GiB (FN-46): with the 35.2 GiB charge of the idle machine, its sum passes the commit limit of 126.5 GiB.
