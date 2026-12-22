# D1064-2: The engine gets the served name

Date: 2026-12-22

## Decision

When a request names a model by its short name, the gateway writes the served name of the
model into the `model` field of the request before it sends the request to the engine. A
request that names the served name or the model ID goes on unchanged, byte for byte. The
gateway does not rewrite the `model` field of a reply. The reply goes to the client as the
engine wrote it, so its `model` field is normally the served name.

## Why

- The engine takes its name from its own settings, and those settings hold the served name.
- A request that names the served name or the ID goes on unchanged, so it reaches the
  engine with the same bytes as before.
- The gateway passes each byte of a reply on unchanged.

## Rejected

- **More than one name for the engine.** A second name would have to be set when the engine
  starts, so a new short name would need a reload of the engine. The name of a model stays
  one fact.
- **A rewrite of the `model` field in replies.** The gateway would have to read and change
  every reply, including each stream. A client that reads the reply sees the name that the
  engine uses, and the documentation says so (`docs/api.md`).
