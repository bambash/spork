# D1557: A load on demand keeps the loaded model from a known failure

Date: 2026-12-24

## Decision

Changes D1517-2. This decision replaces the words "refuses no load" of D1517-2 for the one case below,
and nothing else in it. It adds to D1508.

A load on demand that would unload another model is refused when the catalog holds a known failure of
the requested model for the kind of GPU memory of this machine. The loaded model stays, and it answers
requests all the time. The check comes after the pin, the architecture and the fit, and before the
gateway waits for replies. The swap checks again before it stops anything.

The refusal answers 503 `model_load_failed` with the class and the code `model_known_failure`, with no
`failed_at` and no `Retry-After`. The message says what fails, with which engine version it was
measured, and how to load the model anyway. The fleet does not remember it as a failed load.

These loads go on as before:

- A load that a person starts, with or without a recipe, also in place of a loaded model.
- A load on demand while no model is loaded.
- A load on demand of another recipe of the loaded model.
- Every load on a machine whose kind of GPU memory is another one, or is not known.

`GET /v1/models` keeps the model in the list and names the failure in `known_failures`.

## Why

A client named a pack with a known failure. Spork unloaded a model that worked, every request then
failed inside the stream, and the model that worked was gone. The label of the fit cannot show such a
failure, because the pack loads.

The client that names a model is often a program behind a proxy. It reads an error, and it reads no
notification. A person who loads the model has chosen it.

With no model loaded there is nothing to protect, and short prompts work.

The entry names a kind of GPU memory and no size, so the rule also holds on a larger GPU of that kind.
A person can load the model there, and a measurement can change the entry.

## Rejected

- **Load it, and say so in a notification and in the model list.** The model that worked is gone before
  a person reads it, and the client gets an error inside the stream.
- **A setting.** It asks every person a question about one entry of the catalog, and its default is the
  same decision.
- **Leave the model out of `GET /v1/models`.** The model still loads on demand while no model is loaded.
- **Refuse only with the engine version of the entry.** Nobody has measured the fault gone with a later
  version (D1517-2).
- **Refuse when no model is loaded too.** Short prompts work, and no other model is lost.
