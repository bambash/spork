# D1440-3: A recipe in the model field

Date: 2026-12-23

## Decision

Adds to D1064 and D1064-2. The `model` field takes `model:recipe`. The whole text is resolved
first by D1064. Only when it names no model is it split at the last colon, and the first part is
resolved by the same rule. The text after the colon is a name of a recipe, and it is never parsed
further.

A name with a recipe is answered by the reachability of its model:

- A model that a request can reach is loaded, or loads on demand. For it, a recipe that the model
  does not have gets 404 `recipe_not_found`. Nothing loads or stops, and there is no `Retry-After`.
  A loaded model answers its recipe, or a name without one, when it has that recipe.
- A model that a request cannot reach is not loaded, and it does not load on demand. For it, a name
  with a recipe gets the same status, code and body as the plain name.

The order of the checks is: a draft; a loaded instance that the request meets; for a reachable model,
the unknown recipe; load on demand off; the engine of the model not on demand; the scope of the key;
a failed load that is remembered; the load. A loaded model with load on demand off answers its own
recipe and the plain name. Another recipe of it gets 404 `recipe_not_found` when the recipe is
unknown, and the answer of a model that cannot load when the recipe exists.

A key of the scope `inference` can find out by requests whether a recipe name exists for a loaded
model, as it can for a model name. A recipe name is a label, not a secret. No value of a setting
appears in an answer.

The gateway strips no provider prefix. The model list keeps one entry for each model. It names the
recipes of a model in `recipes`, and the recipe that a loaded model has in `recipe`. A model that the
list hides gets neither key.

## Why

The `model` field is the one field that every client can set. A colon is in no served name and in no
short name. The whole text first keeps every request that works today. An answer with other settings
than the ones that the client named would hide an error of the client. A model that a request cannot
reach answers a recipe name as it answers any name that the model does not have, so a request learns
nothing about its recipes that a request for that model would not already show.

## Rejected

- A separate field or header: most clients cannot send one.
- A slash or an at sign: proxies use the slash for their own prefix, and an at sign helps nobody who
  knows the colon form.
- One list entry for each recipe: one model would become many rows in every client.
- The saved settings for an unknown recipe: a silent default.
- The unknown-recipe answer for a model that a request cannot reach: a key would learn which recipes
  such a model has.
