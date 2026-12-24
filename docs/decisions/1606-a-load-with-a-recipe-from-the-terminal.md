# D1606: A load with a recipe from the terminal

Date: 2026-12-24

## Decision

Adds to D1440-2, D1440-3 and D1698. `spork load` and `spork run` take a recipe as `--recipe NAME` or
as `MODEL:NAME`, by the rule of D1440-3. Both at once is a wrong use, also with the same name. A load
with a recipe takes the loaded model only when it was loaded with that recipe. In every other case it
follows the rules of a load of another model: it refuses while a model is loaded, and `--replace`
swaps, also when both sides are the same model. A load without a recipe takes the model as it is
loaded. For `run`, `--recipe` counts before MODEL or directly after it. Every later word is the
prompt. A chat with a recipe names the model ID and the recipe in each request.

## Why

A person who names a recipe expects its settings. The word "already loaded" for other settings would
hide the difference. The rules that protect a loaded model must not depend on which model is loaded.
A chat that sends the plain name would go on with other settings after a swap by another client.

## Rejected

- An automatic swap of the same model: it would unload the model of another client without a flag.
- Flags at any place after MODEL in `run`: a prompt can hold a word that looks like a flag.
