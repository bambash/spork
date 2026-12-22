# D44: Load on demand is limited by engine

Date: 2026-12-19

## Decision

The gateway loads a model on demand only when its engine is in `gateway.on_demand_engines`, Basalt alone by default. A request for a model of another engine that is not loaded gets `model_not_on_demand` at once and changes nothing; the owner loads that model from the workbench. Which model a load on demand unloads does not change.

## Why

Basalt is the fastest engine on the machine and its loads take seconds. A load of another engine can take minutes, or fail for reasons that Spork cannot see before the start, and a client that names such a model by mistake must not unload the model that works.
