# D92: Every secret file uses the named write

Date: 2026-12-21

## Decision

Completes D82. Every secret file is written with `WriteSecretFile` or `WriteSecretJSON`. The guard test holds two lists: the functions that must use the named write, and the functions that write through `store` without it, each with its reason. The daemon removes the temporary files in the instance folders at its start, at any age.

## Why

A new write fails the build until somebody says whether it holds a secret. Only the fleet writes in an instance folder, and it does not run at that moment.
