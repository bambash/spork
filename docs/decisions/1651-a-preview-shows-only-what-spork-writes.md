# D1651: A preview shows only what Spork writes

Date: 2026-12-23

## Decision

The preview of an integration holds only the settings that Spork writes. It is a diff of two small
documents that Spork builds, and not of the settings file.

A value of the file that the apply replaces shows as `********`, whatever it is. A value that is
already the text that Spork writes shows. No other text of the file is in the answer: no other key,
no comment, and no line beside the change.

The apply still changes only its own keys. The token of the preview still covers the whole file.

## Why

A settings file of another program can hold a key in any place. A line that Spork adds to can hold
one too, such as a JSON file on one line. A preview that copies no text of the file cannot show it.

The user loses the old value of a setting in the preview. The file still holds it before the apply,
and the copy beside the file holds it after.

## Rejected

- Mask the values whose key looks like a secret, or that start with a known prefix. The rule misses
  a name or a prefix that it does not know, a password in an address, and a comment.
- Mask every value in each line of the file. It needs a reader of lines for each format, and a
  comment or a text over more lines can still pass.
- Show fewer lines around a change. The changed line itself can hold another secret.
- Show an old value that is not a key, such as an address. An address can hold a password.
