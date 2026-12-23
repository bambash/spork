# D1515: The device report withholds keys and shell variables

Date: 2026-12-23

## Decision

Adds to D1451. The cleaner of the device report also withholds a value that holds a variable of a
shell, such as `$HOME`, or a text that looks like a key. A text looks like a key when a known key
prefix starts it and at least 16 letters and digits follow in a row. It also does when a run of 24
or more letters and digits holds small letters, big letters, and three groups of digits, and no
word. The value of a launch setting is withheld from 16 letters and digits in a row, when it holds
both. The cleaner also knows the exact form of a gateway key of Spork: the prefix and 43 characters,
which its runs of letters and digits may split.

The strict forms of the kernel, the driver version and the engine version do not change. A
checksum, a commit ID and a model name still show.

A report that withholds a value says in one line what the mark means. A host name that is a common
word still withholds that word everywhere.

## Why

No known source puts a key into these fields. A person can still paste one into a launch setting or
into the name of a model, and the report goes to a public page.

A key of letters of one case has the form of a checksum, so it passes outside the launch settings. A
key of fewer than 16 characters has the form of a name, so it passes.

## Rejected

- A limit on the length alone. It withholds checksums and long model names.
- A list of common words that a host name does not withhold. Spork cannot tell a common word from a
  private one.
