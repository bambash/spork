# D1645: A conversion raises one notification when it ends

Date: 2026-12-23

## Decision

Adds to D43 and D1643. A conversion that ends well while Spork runs raises `prep_finished` with the
name of the pack. A conversion that fails while Spork runs raises `prep_failed` with the name of the
source, the code, and the reason. A cancelled conversion raises nothing.

Every kind uses the same key for a job, so a job raises one notification. Nothing withdraws it.

The reason is the message of the job, cut to 200 bytes at the end of a character, with `...` at
the end. A failed check of the pack sends no message, because that message can quote a name from
the pack. The name of the source is its title. A blank title, or a title with a slash or a
backslash, is replaced by the name of the pack.

The notification of a finished conversion leads to the library.

## Why

- A conversion runs for a long time, so the person is often on another page when it ends.
- A person who cancels knows that the conversion ended. Downloads and installs are silent then too.
- The title of a GGUF model comes from the file, so it can hold a path.
- The library is where a person loads the new pack.

## Rejected

- One key for each kind: a job whose end was not saved could raise a second notification after a
  restart.
- The hook `OnEnd`: the event of the job already reaches the notifications, as it does for a download.
- Withdrawing a failure when a later conversion works: a person who was away would not learn of it.
