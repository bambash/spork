# D1655-2: A field that can be left out is not null

Date: 2026-12-24

## Decision

Adds to D1602. The description gives a pointer field with `omitempty` as
optional and not nullable. A pointer field without `omitempty` is nullable. A
field whose `tstype` names null stays nullable, with or without `omitempty`. The
option `omitzero` counts as `omitempty`.

The rule is the same for a request. The server still reads null in such a
field as a field that is left out, and the description does not promise it.

## Why

Go leaves a nil pointer with `omitempty` out of the answer. A client that
reads the description would handle a null that never comes. The TypeScript
types say the same already: the field is optional and has no null.

The chat chunks come from an engine, and an engine can send null for the text
and for the usage. Their `tstype` says so.

## Rejected

- Null for each optional field of a request, because the server accepts it. A
  type can be in a request and in an answer, and one form is enough.
- A new tag for a field that is never null. `omitempty` says it already.
