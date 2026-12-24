# D1560-3: The limit of the NVIDIA tool

Date: 2026-12-24

## Decision

The NVIDIA tool gets 5 seconds to answer a read of the machine profile. This limit and the limit of
the disks together stay below the time limit of one Doctor check, which is 10 seconds. A test fails
when the two limits together reach the limit of one Doctor check.

## Why

On an RTX Spark, the slowest of 170 runs, with and without a model at work, took 0.35 s. No run took
more than 5 s, and no exit code other than 0 came (FN-98). The 5-second limit keeps a wide margin over that
measurement.

A start of a Basalt model with no saved settings waits for this read, so the limit should be no
longer than it must be. A read that is late keeps the facts of the last answer (D1560), so only the
first read of a daemon depends on the limit.

Not measured: a machine with less free RAM than 6.3 GiB, and a load with a cold file cache.

## Rejected

- **A limit of 8 seconds or more.** The tool and the disks would then take all of the 10 seconds of
  one Doctor check, and the check would end before the read.
- **No limit.** A tool that hangs would hold a load.
