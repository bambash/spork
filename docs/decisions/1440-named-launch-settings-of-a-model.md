# D1440: Named launch settings of a model

Date: 2026-12-23

## Decision

Adds to D23, D41 and D56. A recipe is a named set of launch settings of one model. Spork keeps
it with the saved launch settings of the model. A name has 1 to 32 lower case letters, digits,
dots and dashes, and starts and ends with a letter or a digit. A model has 16 recipes at most,
and a recipe has at least one setting. A start with a recipe sends the recipe alone: nothing of
the saved settings and no proposal. A value that the engine no longer takes is left out and
reported. The full-context rule applies. A clear of the saved settings keeps the recipes. A
change of a recipe takes effect at the next load.

## Why

The saved settings and the recipes have the same readers, the same limits and the same rule for
a file that cannot be read. The name is part of a request, so it holds no character that a path,
a setting or the separator needs.

## Rejected

- One TOML file for each recipe: a name from a client would become a file name.
- A recipe that adds to the saved settings: a change of the saved settings would change every
  recipe with no sign of it.
- A recipe with no settings: a reader cannot tell whether it means the saved settings or the
  defaults.
