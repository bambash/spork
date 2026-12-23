# D1575-3: Doctor warns about a model folder on a Windows drive under WSL2

Date: 2026-12-23

## Decision

Adds to D1450-2. Under WSL2, Spork reads one more file of Linux: the table of the mounts,
`/proc/self/mountinfo`, with a limit of 1 MiB. It takes one fact from the table: whether a model
folder is on a Windows drive.

A model folder is on a Windows drive when the mount that holds it has the file system type `9p`
and the super option `aname=drvfs`. The mount that holds a folder is the one whose mount point is
the folder or a folder above it, by path elements, with the longest mount point. Spork does not
count another mount type, such as `virtiofs`. Spork resolves a model folder that is a link to find
its place. It reads nothing inside the folder.

`GET /api/v1/library/notes` names these folders in `slow_folders`. On Linux, `spork doctor` and the
daemon's doctor give `storage.wsl2` a warning for them. Spork moves no model and blocks no load from
such a folder. Off WSL2, Spork finds no folder and reads no mount table.

When the system is WSL2 and Spork cannot read the mount table, because it is missing or over its
limit, `storage.wsl2` gives information: Spork cannot tell. The route keeps an empty `slow_folders`
then, and the unknown answer is not on the route.

## Why

Under WSL2 on an RTX Spark, Linux reads a Windows drive through 9p. Qwen4 35B-A3B NVFP4 loaded in
200.1 s and 220.7 s from a Windows drive, and in 29.1 s to 31.1 s from the Linux disk
([FN-87](../field-notes.md), [Loads and speeds](../guide/install.md#loads-and-speeds)). The person
can act on the warning by keeping the model folder on the Linux disk.

One machine was measured: an RTX Spark under WSL2. No other mount type was measured, so Spork does
not count one as slow. WSL2 is found from the kernel release, as D1450-2 states. On a WSL2 system
whose kernel was renamed, Spork finds no WSL2, reads no mount table, and `storage.wsl2` gives `ok`
with the text that no model folder is on a Windows drive under WSL2. That text is then not known to
be true.

## Rejected

- The path `/mnt/<letter>`: a person can change the drive letter or the mount point.
- The number of the file system from `statfs`: it does not tell a Windows drive from another 9p
  mount.
- An information finding instead of a warning: a load that takes about seven times as long is something a person should act on, and Doctor shows a warning for that.
- A `virtiofs` mount: it was not measured.
