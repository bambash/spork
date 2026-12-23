# D1440-3: A recipe in the model field

Date: 2026-12-23

## Decision

Adds to D1064 and D1064-2. The `model` field takes `model:recipe`. The whole text is resolved
first by D1064. Only when it names no model is it split at the last colon, and the first part is
resolved by the same rule. The text after the colon is a name of a recipe, and it is never
parsed further. A text that is no valid name of a recipe gets the same answer as a name that the
model does not have.

The order of the checks for a name with a recipe is: a draft; a loaded instance that the request
meets; load on demand off; the engine of the model not on demand; an unknown recipe; the scope of
the key; a failed load that is remembered; the load. The unknown-recipe check comes after the
checks that a model the list does not show already gets. So a model that the model list does not
show gets, for its plain name, a known recipe and an unknown recipe, the same status, code and
body. A model that the list shows gets 404 `recipe_not_found` for an unknown recipe. Nothing loads
or stops for it, and it has no `Retry-After`. A loaded model with load on demand off answers its
plain name and the recipe it was loaded with. Any other recipe gets the answer of a model that
cannot load in that state.

The gateway strips no provider prefix. The model list keeps one entry for each model. It names the
recipes of a model in `recipes`, and the recipe that a loaded model has in `recipe`. An entry of a
model that the list hides gets neither key, so a key never sees the recipes of such a model.

## Why

The `model` field is the one field that every client can set. A colon is in no served name and
in no short name. The whole text first keeps every request that works today. An answer with other
settings than the ones that the client named would hide an error of the client. An answer about a
recipe tells a key nothing that the model list does not show that key: a recipe name that the list
hides must not be guessable from the answer.

## Rejected

- A separate field or header: most clients cannot send one.
- A slash or an at sign: proxies use the slash for their own prefix, and an at sign helps nobody
  who knows the colon form.
- One list entry for each recipe: one model would become many rows in every client.
- The saved settings for an unknown recipe: a silent default.
- The unknown-recipe check before the load on demand checks: a key that the model list hides
  would learn the recipe names of that model.
