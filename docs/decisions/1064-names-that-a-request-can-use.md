# D1064: Names that a request can use

Date: 2026-12-22

## Decision

Adds to D47. Keeps D80.

A request names a model by one of these texts, in this order. The first step that
matches wins:

1. The model ID or the served name of a loaded instance. Unless another listed model has
   the text as its short name. Then the request gets `model_ambiguous`. While a swap drains
   that instance, the request is answered as before. It waits and loads the model again. It
   gets 503 `model_busy` with `Retry-After` instead when the key has the scope `inference`,
   when Spork does not load the model on demand, or when the text is a served name that two
   models share.
2. The model ID of a model in the library.
3. The served name or the short name of exactly one ordinary model.
4. The served name or the short name of two or more ordinary models. The gateway refuses
   the request with `model_ambiguous` (409). It loads and stops nothing.
5. The served name of exactly one draft, and of no ordinary model. The draft keeps its
   refusal (D80).
6. Nothing. The gateway answers `model_not_found`, or `no_model_running` when nothing is
   loaded. While the file with the short names cannot be read, it answers `state_unreadable`
   (503) instead.

A short name is a fact of the model that the owner sets. It is kept in the model facts file
(D47). A model has one short name. It has 1 to 64 bytes of lower case letters, digits, dots
and dashes. It starts and ends with a letter or a digit. Spork refuses to save a short name that
another listed model has as its ID, served name or short name. A draft takes no short name.

`GET /v1/models` lists each model once. The `id` of a model is its short name when the
owner set one, no other ordinary model has that name as its served name or short name, and
no other model has that name as its ID. Otherwise it is its served name under the same
test, and its model ID in the other cases. A draft gets its model ID.

## Why

- A short name lets an owner name a model in a request. The served name can be shared by
  two models.
- The order keeps every request that gets a reply today on the same model. A served name
  of a loaded model still goes to that model, because Chat and the bench send it.
- A name that fits two models, and no loaded model that it belongs to, is refused, not
  picked. A silent pick sends a prompt to a model that the client did not choose.
- The short name is the `id` of the model in the list, so a client can send the name that
  the list shows. The served name and the model ID still resolve, and a request that sends
  either one gets the same model as before.
- The rule lives in one package, so the list, the request path and the workbench cannot
  disagree (design 2.2).

## Rejected

- **The short name in `config.toml`.** It is a fact of one model. The config has no table
  for each model, and the facts file already has the form, the limits and the rule for an
  unread file.
- **A short name that wins over a served name that arrives later.** A new model file would
  change where a name goes with no sign of it. The later model makes the name ambiguous,
  and the gateway refuses it.
- **Both names as two entries in `GET /v1/models`.** One model would become two rows in
  every client.
