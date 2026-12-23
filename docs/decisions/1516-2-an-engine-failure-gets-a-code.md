# D1516-2: The gateway adds a code to an engine failure

Date: 2026-12-23

## Decision

Changes D1064-2 in one point. That decision says: "The gateway passes each byte of a reply on
unchanged." The gateway adds the code `engine_error` to an error of the engine that has no
`code`, when all of these hold:

- The error is a reply with a status of 500 or more, or an error event of a stream whose status
  is not 400 to 499.
- The error has the type `server_error` or `api_error`.
- The message does not start with a text that refuses the request. The list of those texts is
  in `internal/engine/refusal.go`.
- A reply with the status 503 has no `Retry-After` header.

The message is the text of the engine when that text is plain (D1516): at most 160 characters,
with no slash, backslash, quote, backquote, control character, or non-ASCII character.
Otherwise the message is a fixed text of Spork that says the engine failed during the request.

An error that gets the code is written again as a whole. Its keys are sorted, and its spacing
changes. The values keep their meaning. Every other error and every other reply passes
unchanged, byte for byte, with its headers.

## Why

A client needs a stable value to tell a failed engine from a wrong request. Basalt sends only a
text, and the text changes between versions. A stream has the status 200, so its status says
nothing.

Basalt sends a refusal of the request with the type `server_error` after a stream has started,
so the type alone does not tell a failure from a refusal. A 503 with `Retry-After` is an engine
that starts or pauses, not one that failed.

The text of an engine can hold a path or a part of a request. The reply therefore uses the same
plain-text rule as the stored text of D1516, and writes its own words when the text fails it.

## Rejected

- An error written by Spork in place of the one of the engine: it hides what the engine said.
  The plain text of the engine stays in the reply.
- A code for every error of a stream: a refusal of the request that arrives after the head
  would get a code it does not have.
- A code only when the fleet has noticed the failure: the client gets its answer first.
