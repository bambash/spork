# D69: Two install sources for llama.cpp

Date: 2026-12-21

## Decision

llama.cpp has two install sources, `upstream` (`ggml-org/llama.cpp`) and `unsloth` (`unslothai/llama.cpp`). The repository that the engine follows chooses the source: the owner `unslothai` means Unsloth, and any other repository means upstream. The default repository stays `ggml-org/llama.cpp`.

## Why

The repository setting and its guard already exist, and two settings could disagree.
