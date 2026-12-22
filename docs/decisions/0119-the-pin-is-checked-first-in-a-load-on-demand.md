# D119: The pin is checked first in a load on demand

Date: 2026-12-22

## Decision

Adds to D115. The pin of the loaded model is checked first in the preparation of a load on demand, before the search for an engine copy and before the gateway waits for replies. The swap checks it again. A model that drains is loaded, so a key of the scope `inference` gets `model_busy` for it, not `key_scope`.

## Why

Each request for another model held new requests back from a pinned model for up to 30 seconds, and then failed. The pin needs no search, and no engine copy changes its answer.
