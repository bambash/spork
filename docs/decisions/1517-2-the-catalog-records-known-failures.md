# D1517-2: The catalog records a known failure of a pack

Date: 2026-12-23

## Decision

A catalog variant can hold known failures. Each one has a code, the version of the engine that had
the fault, the kind of GPU memory that it was measured on, and a source. The code `long_prompt`
means that the model answers short prompts and fails on a long one.

A known failure hides no pack, changes no label and refuses no load. The entry is removed when a
person measures a later engine version on that kind of GPU memory without the fault. A newer
installed engine alone does not remove it.

## Why

Mistral 5 Nano loads on a 16 GB GPU and answers short prompts, and a prompt of 500 words ends with
a fault of Basalt 0.10.0 (FN-86). The fit of the memory cannot show this. A person who downloads
55 GiB must know it before the download. Nobody has measured the fault gone, so a newer engine is no
proof.

## Rejected

- **A field of a measurement.** Discover shows each measurement on every machine, and the fault
  belongs to one kind of GPU memory.
- **A rule in the workbench.** A fact about a model is data, not code.
- **The note of the variant.** Discover shows it on every machine.
