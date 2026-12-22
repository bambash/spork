# D89: The daemon keeps the Chat conversations

Date: 2026-12-21

## Decision

The daemon keeps the conversations of the workbench Chat, one JSON file each, and a full store refuses. The browser keeps none.

## Why

Several browsers share one daemon. A browser store shows another list in each. Deleting an old conversation without a question loses text that the owner wrote.
