# D1699: A kept driver version is left out

Date: 2026-12-24

## Decision

Adds to D1560. When the machine profile has `devices_read_at`, a benchmark run records no driver
version, and the device report states none for this machine. The run and the report keep the name and
the memory share of the GPU.

A driver version is not part of the comparison of two machines, so a run without one still counts as
a run of its machine. A saved run is not changed. The Doctor part of the report still follows D1451.

## Why

A result is compared with other results for a long time, and the driver can explain a difference in
speed. The driver can be updated between the earlier read and the run, and the record does not say
how old its facts are. A missing version is honest, and an old one is wrong. The name and the memory
share of the GPU do not change with a driver update.

## Rejected

- **The time of the facts in the record.** Every reader of a run would have to judge the age.
- **An age limit.** A driver update can come at any time after the earlier read.
- **A second read before the run.** The tool can be late again, and the run would wait for it.
