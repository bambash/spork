# D1560: A late read keeps the GPU

Date: 2026-12-24

## Decision

The reader of the machine profile keeps the last list of devices that the NVIDIA tool gave, in
memory. When the tool does not answer in time, the profile takes the GPU, the other GPUs, the NPU
and the other devices from that list. The field `devices_read_at` holds the time of the list.

Only a read that ran out of time uses the list. A tool that is missing, ends with an error, does not
start, prints something else or lists no GPU drops it. The list has no age limit, and it is not
written to disk. The first read of a daemon that the tool does not answer in time still says unknown.

## Why

The tool can take longer than its limit on a machine with a model loaded and little free RAM. The
GPU does not change between two such reads. Without the list, one late read removed the verdict and
the proposed launch settings, and the labels were worked out without them.

A driver update makes the tool fail or answer, and both end the old list. The time in the profile
shows how old the facts are when neither has happened.

The reading of D1517 stays separate. It holds the live numbers from before one load and ends with
that load.

## Rejected

- **An age limit.** The machine would become unknown again while nothing had changed.
- **The list in a file.** A device can change while Spork does not run.
- **The list for every failure.** Doctor would then hide a driver that does not work.
- **The GPU share of the D1517 reading.** It has no name and no driver version, and it exists only
  while a model is loaded.
