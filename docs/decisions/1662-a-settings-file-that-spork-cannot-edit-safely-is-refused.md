# D1662: A settings file that Spork cannot edit safely is refused

Date: 2026-12-23

## Decision

Adds to D1651. The editors of the integrations find a key in each way to write it that the format
allows and that they can replace in place: for TOML, a key without quotes, in single quotes, or in
double quotes with escapes, also after a byte-order mark.

Spork refuses a file when an added line would define a setting a second time, or when it cannot read
the file in full. These forms are refused:

- TOML: a setting that Spork writes and that is there twice, a setting that Spork writes or its table
  in dotted, inline, or array form, a string over more than one line anywhere in the file, and a
  header or a key with more than 32 parts.
- YAML: a key in quotes, with a tag, or with an anchor, at the top level or in the block that Spork
  edits.
- JSON: a byte-order mark.

The preview and the apply answer with `integration_cannot_apply`. The text names the line where Spork
knows it, and holds no text of the file. The list gives the same text as the reason of the preview.

A JSON key that is there twice is not refused. Spork reads and replaces the last one.

## Why

A TOML file that defines a key twice is invalid, and the program that owns it can refuse to start. The
person can still copy the settings by hand.

The programs that Spork sets up read JSON with JavaScript, which uses the last of two equal keys.

## Rejected

- A TOML or YAML parser as a dependency. The editors change text in place, so they need the position of
  a value, and the file keeps its comments and its order.
- Edit the dotted and the inline forms. Each needs its own way to add a setting, for files that are rare.
- Show the line that Spork cannot read. It can hold a secret.
