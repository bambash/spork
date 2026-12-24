# D1643-2: A source check names the converter versions that it was read from

Date: 2026-12-23

## Decision

A recipe can hold a pinned rule: what the code of the converter needs from a checkpoint
beyond the names of its files. The rule lists the Basalt versions whose converter code was
read for it. Spork checks the rule only for those versions. A test compares the rule with
the converter pins and fails when a listed version or a pinned file changes, until a person
reads the converter code again.

The Qwen3.5 recipe is the only recipe with a pinned rule. A checkpoint whose `config.json`
has a `vision_config` object needs `preprocessor_config.json` in its top folder.

The new rule refuses nothing that Spork cannot judge. A folder that cannot be listed passes
the rule, and the converter reports the fault.

## Why

The converter reads `preprocessor_config.json` only after it wrote the largest section of the
pack, so a missing file costs the whole write. The rule belongs to the converter. A later
converter can need less. A rule for every version would then refuse a checkpoint that
converts, while a missing rule only gives a later message.

## Rejected

- The rule for every version: it refuses a checkpoint that a later converter takes.
- The same check for the Qwen4 MoE recipe: its converter checks the file before it writes.
