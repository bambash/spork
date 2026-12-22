# D64: Three kinds of launch settings

Date: 2026-12-21

## Decision

A launch setting has one of three kinds. A JSON object (`speculative-config`, `hf-overrides`, `kernel-config`, `compilation-config`, `default-chat-template-kwargs`, `engram-config`) has its allowed keys, or a key pattern with denied keys, and bounds on its size, depth and key count. A path (`hf-config-path`, and the `model` key of `speculative-config`) is the folder of a model that the library lists. A plain value (`load-format`, `block-size`, `distributed-executor-backend`, `tensor-parallel-size`) is a choice or a number within bounds. Spork writes each object again in canonical JSON into the config file of the start; the text that the user typed never reaches the engine. `load-format` and `distributed-executor-backend` take only values that read no network, load no pickle and join no cluster; `tensor-parallel-size` takes only 1.

## Why

A working start needs these settings, and each object can load code, read a file or reach the network through one inner key. An allow-list inside the value keeps D34 true one level down.
