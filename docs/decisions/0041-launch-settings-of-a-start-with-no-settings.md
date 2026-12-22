# D41: Launch settings of a start with no settings

Date: 2026-12-19

## Decision

A start with no settings uses the saved settings of the model. On an engine whose cache grows with the conversation, a start whose settings hold no context length gets the full context of the model. A start with settings uses those alone.

## Why

A model that states a context of a million tokens started with the engine default of 8,192 tokens and refused a prompt of 40,000. On such an engine the full context costs no memory at the start, so the default takes nothing from the owner. An engine that may hold memory for the whole context keeps its own default until the owner decides.
