# D21: The sleep guard holds while a model is loaded

Date: 2026-12-18

## Decision

The sleep guard is held while a model is loaded, not only while it generates.

## Why

The crash happens with a model resident, idle or not.
