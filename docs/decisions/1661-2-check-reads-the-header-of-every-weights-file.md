# D1661-2: Check reads the header of every weights file of a Qwen3.5 checkpoint

Date: 2026-12-24

## Decision

Adds to D1661 and D1643-2. For the Qwen3.5 recipe, Spork reads the header of every weights file
and checks the names and the types of the vision tensors, and the shape of the patch tensor. It
reads no tensor data. The checks of one folder share a limit of 64 MiB of header text, with at
most 16 MiB for a file.

When one header cannot be judged, no vision tensor is judged, and the checkpoint passes.

## Why

The converter reads the vision tensors after it wrote the largest section of the pack. The names
and the types are in the headers, which are small. One file that Spork cannot read can hold the
tensor that seems to be missing, so a refusal could be wrong.

## Rejected

- The index file of the checkpoint: the converter does not read it, and it holds no types.
- A check of the byte count of each tensor: only a damaged file fails it.
