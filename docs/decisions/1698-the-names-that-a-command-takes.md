# D1698: The names that a command takes

Date: 2026-12-24

## Decision

Adds to D1064 and D1440-3. `spork load`, `run`, `unload`, `logs` and `fit` find MODEL in this
order, and the first step that fits wins:

1. The model ID.
2. The served name or the short name, by the rule of `internal/modelname`. When several models
   fit, the one loaded model with that served name wins, unless another model has the text as its
   short name. Else the command refuses with `model_ambiguous`, lists the models, and loads and
   stops nothing.
3. The display name, without regard to case.
4. The start of the ID or of the display name, when one model fits.

A loaded model is one that `spork ps` lists without `--all`. In `MODEL:RECIPE`, the loaded model
does not own the name before the colon. A draft fits only by its ID, unless it has an instance.

`GET /api/v1/models` states the served name and the short name of each model. The command line
does the match.

## Why

- A person copies the name that Spork printed, and it works before and after a load.
- The command line and the gateway use one rule for the names of a request.
- `spork ps` shows the served name of the loaded model, so that name means that model.
- The display name and the start of a name are for people at a terminal. They come last, so they
  never take a name that a request can use.

## Rejected

- **A route that resolves a name.** Every command reads the model list already.
- **The served name cut out of the model ID.** The form of an ID is not a contract.
- **The names of the instances only.** A model that is not loaded would keep the error.
- **A refusal for each shared served name, also with one of the models loaded.** `spork unload`
  takes that name today, and the gateway answers it.
- **The refusal of a draft for its served name, as the gateway gives it.** A draft would then take a
  name from the display name of an ordinary model.
