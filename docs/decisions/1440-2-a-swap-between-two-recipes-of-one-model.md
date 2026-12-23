# D1440-2: A swap between two recipes of one model

Date: 2026-12-23

## Decision

Adds to D42, D119 and D1508. A load on demand names a model and, when the request has one, a
recipe. The loaded model answers when it was loaded with that recipe, or when the request names
no recipe. In every other case the load is a swap by the rules that exist, also when both sides
are the same model: the pin refuses it, the fit is checked with the settings of the recipe, the
replies in flight end first, and a failed load brings back the old instance with its settings
and the name of its recipe. An instance that an earlier daemon started and that shows no settings
comes back with the saved settings and no name. The fleet remembers a failed load for the pair of model and recipe.

## Why

Two sets of settings are two loads for the engine. The rules that protect the loaded model must
not depend on which model asks. One mark for each model would be removed by a request for the
plain name, and the next request for the recipe would unload the model again.

## Rejected

- An answer from the loaded settings: the client gets another context than it asked for, with
  no sign of it.
- A match by values: the values of an instance after a restart of the daemon show only what
  differs from the defaults.
- A reload when a recipe changes: a save in the workbench would cut the service of every client.
