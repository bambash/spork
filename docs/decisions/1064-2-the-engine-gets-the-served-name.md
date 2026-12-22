# D1064-2: The engine gets the served name

Date: 2026-12-22

## Decision

When a request names a model by its short name, the gateway writes the served name of the
model into the `model` field of the request before it sends the request to the engine. A
request that names the served name or the model ID goes on unchanged, byte for byte. The
gateway does not rewrite the `model` field of a reply. The reply goes to the client as the
engine wrote it, so its `model` field is normally the served name.

## Why

- The engine knows only the served name. It takes that name from its own settings
  (`--served-model-name`, `--alias`). An engine that checks the name refuses a short name
  that it does not know.
- A request that names the served name or the ID goes on unchanged. So the requests that
  work today reach the engine with the same bytes.
- A reply that passes through unchanged is never rewritten in a stream. The gateway
  passes each byte of a reply on unchanged.

## Rejected

- **More than one name for the engine.** Only some engines take a second served name. Each
  new short name would need a reload of the engine. The name of a model is one fact, and
  one name for the engine keeps it that way.
- **A rewrite of the `model` field in replies.** The gateway would have to read and change
  every reply, including each stream. A client that reads the reply sees the name that the
  engine uses, and the documentation says so (`docs/api.md`).
