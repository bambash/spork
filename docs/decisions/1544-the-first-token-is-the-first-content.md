# D1544: The first token of a stream is its first content

Date: 2026-12-24

## Decision

Adds to D106. The gateway takes the first-token time of a stream from the first event that holds
a text, a reasoning text or a tool call. The rule is the same for chat completions, text
completions, the Messages API and the Responses API.

An opening event with no text, a report of the prompt, an error and an end marker do not count.
The start of a tool call counts, because the model wrote the name of the tool. A stream with no
content has no first-token time and no reply speed.

A stream whose first token is a tool call, with no text and no reasoning text in the same event,
has a first-token time and no reply speed. An engine that streams the arguments of a tool call
piece by piece loses the speed of such a reply as well. No number is better than a wrong one.

The gateway decodes the events of a stream only until the first content. The usage history that
is on disk does not change.

## Why

An engine can open a stream before it reads the prompt. The time of the prompt then counted as
time of the reply, so the first token was too early and the speed was too low for a long prompt.

A measured engine sends a tool call whole at the end of the stream, in two events at the same
moment. The time after the first content does not hold the tokens of such a call, so a speed
from it would be far too high.

## Rejected

- The first byte for a stream with no content: the number would look like a first token.
- A search for the keys of a text without a decode: an opening event has the same keys with an
  empty text.
- A decode of every event: the rest of the stream gives nothing that the record needs.
- A mark or a correction for older history: the files hold sums for each hour, and the time of
  the prompt is not in them.
- No speed for a stream whose content came in one event. A measured engine sends the call in
  two events at the same moment.
