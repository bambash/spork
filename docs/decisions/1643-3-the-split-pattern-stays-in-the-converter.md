# D1643-3: The split pattern of the tokenizer stays in the converter

Date: 2026-12-23

## Decision

Spork does not check the split pattern of `tokenizer.json`. The converter checks the pattern in
seconds, and the job shows the line of the converter (D1643).

## Why

The pattern is a long regular expression that belongs to one converter. A copy in Spork can
differ from it after a change, and then refuse a checkpoint that converts. The check of the
converter costs seconds, so an earlier check saves little.

## Rejected

- A copy of the pattern with the pinned rule (D1643-2): one more text to compare for each
  converter, for a fault that the converter already names.
