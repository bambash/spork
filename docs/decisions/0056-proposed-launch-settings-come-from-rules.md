# D56: Proposed launch settings come from rules

Date: 2026-12-20

## Decision

Spork proposes launch settings from rules in package `recipe`. A rule sets one setting of one engine, names its field note and says whether it was measured on the reference machine. It proposes only on an RTX Spark, only a value that the build takes, and never the context length. Two rules may set one setting in disjoint bands. A start that names no settings, for a model with no saved settings, sends the proposed values unless the owner ignored them. A proposal never fills a gap in the settings of a request or in the saved settings. The full-context rule of D41 stays as it is and applies after the proposal. The choice to ignore is kept with the saved settings of the model. The first rules cap the experts that Basalt keeps in RAM at the two splits where the cap was measured (FN-46), and every other split gets no proposal.

## Why

A new owner should load a model with settings that suit the laptop without reading the documentation of the engine. A value is proposed only where it was measured: the cap that loads depends on the RAM that Windows sees, and two splits give two values, not a formula. A merge key by key would put values into a start that the owner did not choose, beside the ones the owner chose, so the owner's settings stay whole, as the saved settings already do. The choice to ignore must outlast the form, or the next load would bring the proposal back. The full context applies on every machine, also one that is not an RTX Spark, so it is not a rule of the proposal.
