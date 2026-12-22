# D103: Chat turns thinking off with reasoning_effort

Date: 2026-12-21

## Decision

Chat turns thinking off with `reasoning_effort: "none"`. After a load, the adapter compares the prompts that the engine renders with and without the field. The instance carries the result as `thinking_switch`.

## Why

A list of model names goes stale. An engine's list of levels names `none` for models that still think, so a list cannot show the switch.
