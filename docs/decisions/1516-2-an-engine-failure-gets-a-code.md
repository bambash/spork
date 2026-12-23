# D1516-2: The gateway adds a code to an engine failure

Date: 2026-12-23

## Decision

Changes D1064-2 in one point. That decision says: "The gateway passes each byte of a reply on
unchanged." An error object of an engine that has no `code` gets the code `engine_error` when
its status is 500 or more, or when it is an error event of a stream. Its `message` is the text
of the engine when that text is plain (D1516): at most 160 characters, with no slash, backslash,
quote, backquote, control character, or non-ASCII character. Otherwise the message is a fixed
text of Spork that says the engine failed during the request.

The status and the other values of the error object stay. The keys of the error object are
written in sorted order. Every reply that is no such error passes unchanged, as before.

## Why

A client needs a stable value to tell a failed engine from a wrong request. Basalt sends only a
text, and the text changes between versions. A stream has the status 200, so its status says
nothing.

The text of an engine can hold a path or a part of a request. The reply therefore uses the same
plain-text rule as the stored text of D1516, and writes its own words when the text fails it.

## Rejected

- An error written by Spork in place of the one of the engine: it hides what the engine said.
  The plain text of the engine stays in the reply.
- A code only when the fleet has noticed the failure: the client gets its answer first.
- A code for an error of the engine with a status below 500 that is sent after the head of a
  stream: that status is the status of a wrong request, so it gets no code.
