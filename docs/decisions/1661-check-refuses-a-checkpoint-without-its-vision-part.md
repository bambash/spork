# D1661: Check refuses a Qwen3.5 checkpoint without its vision part

Date: 2026-12-24

## Decision

Adds to D1643-2. The pinned rule of the Qwen3.5 recipe needs a `vision_config` object in
`config.json`. Spork refuses a checkpoint without one, before a start.

The rule also checks the keys of `vision_config` and of `preprocessor_config.json` that the
converter reads. A value passes when Python takes it as the converter reads it. Spork does not
judge a string where the converter wants a number. It also does not judge a
`preprocessor_config.json` that it cannot read or that is above 4 MiB. Such a checkpoint passes.

## Why

The converter builds the vision part for every checkpoint of the recipe, after it wrote the
largest section of the pack. It accepts `--no-vision` for this family and does not read it. A
text-only checkpoint therefore never converts, and it costs the whole write.

## Rejected

- `--no-vision` in the arguments of the recipe: the converter ignores it here.
- A notice that does not stop the start: no such conversion can end well.
- A strict check of the kinds of the values: it refuses a value that the converter takes.
