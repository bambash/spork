# D1575-2: A file that a program still writes is left out

Date: 2026-12-23

## Decision

The model list leaves out a Basalt pack or a GGUF model while a program has
one of its files open for writing. Spork asks the system. On Windows, Spork
opens the file and shares reading only. On Linux, Spork asks for a read lease.
When the system gives no answer, Spork lists the model.

A model file that cannot be read, or that is not complete, counts as still
being written while its time is less than 30 seconds from now. After that,
Spork reports it as damaged or incomplete. A complete file is never held back
by its time.

The rule does not apply to a checkpoint folder that looks complete.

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
