# D1544: The first token of a stream is its first content

Date: 2026-12-24

## Decision

Adds to D106. The gateway takes the first-token time of a stream from the first event that holds
a text, a reasoning text or a tool call. The rule is the same for chat completions, text
completions, the Messages API and the Responses API.

An opening event with no text, a report of the prompt, an error and an end marker do not count.
The start of a tool call counts, because the model wrote the name of the tool. A stream with no
content has no first-token time and no reply speed.

The gateway decodes the events of a stream only until the first content. The usage history that
is on disk does not change.

## Why

An engine can open a stream before it reads the prompt. The time of the prompt then counted as
time of the reply, so the first token was too early and the speed was too low for a long prompt.

## Rejected

- The first byte for a stream with no content: the number would look like a first token.
- A search for the keys of a text without a decode: an opening event has the same keys with an
  empty text.
- A decode of every event: the rest of the stream gives nothing that the record needs.
- A mark or a correction for older history: the files hold sums for each hour, and the time of
  the prompt is not in them.
