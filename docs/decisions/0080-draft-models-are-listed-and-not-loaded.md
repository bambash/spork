# D80: Draft models are listed and not loaded

Date: 2026-12-21

## Decision

A model file is a draft when its architecture is in a closed list taken from engine source. Spork lists a draft with the kind `draft`, offers no load, leaves it out of `/v1/models`, and refuses a start or a swap with 409 `model_is_draft` before it reserves the place. No name, size, or setting makes a file a draft.

## Why

A real model hidden by a guess is lost to the person. A draft offered as a model stops the running model and then fails.
