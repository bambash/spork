# D1575-2: A file that a program still writes is left out

Date: 2026-12-23

## Decision

The model list leaves out a Basalt pack or a GGUF model while a program has
one of its files open for writing. Spork asks the system only when it reads
the model again. It reads a model again when the model is new, when its size
or its time changed, or when the last scan found it changing. A listed model
that a program opens for writing later, with no change of size or time, stays
listed.

On Windows, Spork opens the file for reading, shares reading and deleting, and
closes the file at once. A sharing violation means that a program writes it.
On Linux, Spork asks for a read lease and gives it back at once. The answer
counts only on a local file system: ext4, XFS, btrfs, tmpfs, f2fs, ZFS and
overlay. On NFS, SMB, 9p and any other file system, the answer is unknown.

When the answer is unknown, or Spork cannot ask, Spork lists the model. A model
file that cannot be read, or that is not complete, counts as still being
written while its time is less than 30 seconds from now. After that, Spork
reports it as damaged or incomplete. A complete file is never held back by its
time. The rule does not apply to a checkpoint folder.

A scan waits at most 200 ms in all to confirm a writer with a second ask. After
that, the first answer stands.

Limits:

- A program that keeps a file open for writing for a long time, such as a
  torrent client or a sync tool, hides a complete model for as long as it
  keeps the file open. Spork writes a debug log line for it and nothing else.
  A later change names such a model on the Models page.
- On Windows, a program that opens the file for writing, or opens it for
  reading without sharing reads, during the probe gets a sharing violation.
  The window is the length of one open and one close.

## Why

Some copy tools set the full size of a file before they write its contents.
The size and the header then look right, but the weights are still zeros. The
model then loads as an error or answers with noise. The time of a file does not
show this: Windows can write the time late, while a program still holds the
file.

## Rejected

- A hash of the sections of a pack: a pack can hold tens of gigabytes, and a
  scan reads every model.
- A wait of some seconds for each new file: a model that Spork has just
  downloaded could not load at once.
- A comparison of the size between two scans: the size does not change in such
  a copy.
- Counting `EAGAIN` as a writer on every file system: NFS and SMB clients also
  return it when they hold no delegation or lease, so a model with no writer
  would leave the list.
