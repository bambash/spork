# D1677: A pinned rule lists every Basalt version that it was read for

Date: 2026-12-24

## Decision

Adds to D1643-2. A pinned rule that is the same in several Basalt versions stays one rule and
lists each of them. When a version needs something else, the recipe gets one entry for each form of
the rule, and a version is in one entry only.

A person reads the converter files of a rule before a version is added to it, also when the files
did not change. The versions of a rule are written out. They do not follow the versions of the
recipe.

A new Basalt version does not make a recipe wider. The converter of 0.11.0 also takes an
unquantized checkpoint for the recipe `checkpoint-museglimmer`, and writes an 8-bit pack. The
recipe stays for the NVFP4 checkpoint, and Check refuses the other one.

## Why

A copy of a rule for each version repeats the same text, and a change can then miss one copy. A
list that follows the recipe would extend a rule that nobody read, and refuse a checkpoint that the
converter takes.

An unquantized checkpoint gives a pack of another format, and without the vision part. That is
another recipe, with its own size and its own test.

## Rejected

- One rule for each version: the text repeats while the converter does not change.
- A rule from a version on, without an end: a later converter can need less.
