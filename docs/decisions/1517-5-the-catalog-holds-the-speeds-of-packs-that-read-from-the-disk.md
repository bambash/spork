# D1517-5: The catalog holds the speeds of packs that read from the disk

Date: 2026-12-23

## Decision

The catalog holds the measured conversation speed of Qwen3.8 Flash-Next NVFP4-DQ6_K and of
Mistral 5 Nano MXFP4 on a GPU with 16 GB of memory of its own, from FN-86. Discover lists these
measurements on every machine, with the name of the device. Setup shows the measurement of the
kind of memory of the machine first.

## Why

A person with such a card sees what speed to expect before a download of 59 GB or 132 GB. The device
report and the catalog are how Spork shows what was measured on RTX Blackwell devices other than the
RTX Spark.

The limits of these measurements:

- The speed of Mistral 5 Nano is the range of two run medians. Single runs ranged from 23 to 86
  tokens per second.
- The engine fails on a long prompt. The entry `known_failures` records the fault (D1517-2).
- The catalog holds no speed of these two packs on an RTX Spark yet. Setup on an RTX Spark shows the
  measurement of the other kind of memory, with the name of its device.

## Rejected

- **Keep the numbers in the field note only.** The workbench then says in words only that the pack
  is slower.
- **Add only the stable number.** The owner wants both devices and both packs in the reported data.
