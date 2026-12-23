# D1440-3: A recipe in the model field

Date: 2026-12-23

## Decision

Adds to D1064 and D1064-2. From version 0.7.0, the `model` field takes `model:recipe`. The whole
text is resolved first by D1064. Only when it names no model is it split at the last colon. The
first part resolves by items 2 to 5 of D1064: the model ID of the library, the served name or the
short name of one ordinary model, the same name of two or more ordinary models, and the served name
of one draft. The served name of a loaded instance does not count for the first part. So with two
models that share the served name `same`, and one of them loaded, `same` answers and `same:long` gets
409 `model_ambiguous`. The text after the colon is a name of a recipe, and it is never parsed
further.

A loaded model answers a name without a recipe, whatever its recipe. It answers a name with a recipe
when it was loaded with that recipe.

A request can reach a model when the model is loaded, when a load of it runs while load on demand is
on, or when load on demand can load it: load on demand is on, the engine of the model loads on
demand, and the engine copy can load the model (the model is not unsupported). For a model that a
request can reach, a recipe that the model does not have gets 404 `recipe_not_found`. Nothing loads
or stops, and there is no `Retry-After`. For any other model, a name with a recipe gets the same
status, code and body as the plain name. The request then takes no recipe, so no load starts with it.

The order of the checks is: a draft; a loaded instance that the request meets; for a model that a
request can reach, the unknown recipe; load on demand off; the engine of the model not on demand; the
scope of the key; a failed load that is remembered; the load. A loaded model with load on demand off
answers its own recipe and the plain name. Another recipe of it gets 404 `recipe_not_found` when the
recipe is unknown, and 404 `model_not_found` when the recipe exists.

A key of the scope `inference` can find out by requests whether a recipe name exists for a loaded
model, as it can for a model name. A recipe name is a label, not a secret. No value of a setting
appears in an answer.

The gateway strips no provider prefix. The model list keeps one entry for each model. It names the
recipes of a model in `recipes`, and the recipe that a loaded model has in `recipe`. A model that the
list hides gets neither key.

## Why

The `model` field is the one field that every client can set. A colon is in no served name and in no
short name. The whole text first keeps every request that works today. An answer with other settings
than the ones that the client named would hide an error of the client. A request for a model that it
cannot reach gets the answer of the plain name, so it learns no recipe of that model. A request for a
model that it can reach may learn whether a recipe name exists for that model, as it may learn whether
a model name exists.

## Rejected

- A separate field or header: most clients cannot send one.
- A slash or an at sign: proxies use the slash for their own prefix, and an at sign helps nobody who
  knows the colon form.
- One list entry for each recipe: one model would become many rows in every client.
- The saved settings for an unknown recipe: a silent default.
- The unknown-recipe answer for a model that a request cannot reach: a key would learn which recipes
  such a model has.
