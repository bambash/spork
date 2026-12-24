# D1294-2: The catalog holds the size that the engine loads

Date: 2026-12-24

## Decision

Adds to D1294. The memory facts of a catalog variant can hold `load_bytes`: the size of the weights
that Basalt loads, when it is smaller than the files. On Windows with a GPU that shares its memory,
the fit places that size. Everywhere else, and for the disk, it uses the size of the files.

A library model gets the number when it has the facts of the variant, as in D1459. The rules of
D1459 and D1517-3 keep the size of the files.

The number comes from the log of a load. Whoever moves the catalog to a newer Basalt reads it again.

## Why

Qwen3.8 Flash-Next has a file of 122.6 GiB, and Basalt reports a model of 67.8 GiB (FN-86). With the
size of the file, the fit says that a part streams from the disk on a 96 GiB share. Two loads on an RTX
Spark placed 68.4 and 70.7 GiB, and the catalog holds the higher number.

## Rejected

- **A share of the file size for every pack.** Mistral 5 Nano loads 52.0 of 55.1 GiB, and Qwen3.8
  loads 67.8 of 122.6.
- **The same rule on a GPU with memory of its own.** The labels there do not depend on it, and the
  reason of D1517-3 compares the files.
- **The section table of the pack.** The catalog must rate a pack before its download.
