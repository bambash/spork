# D1485: A clear that cannot list the folder names no file

Date: 2026-12-30

## Decision

Adds to D1409. When a clear of the usage cannot list the folder of the history, it answers 503 with the code `usage_not_cleared` and an empty `detail.files`. The message says that the request log is empty and that no day was deleted. The text of the error of a clear, which the request log writes, names the first file that stays and one cause.

## Why

The clear empties the request log before it lists the folder, so the answer must say what is gone. A client that knows `usage_not_cleared` already shows the message and offers the clear again, and that is the right next step here too. Each file that stays has a cause of its own, and they are often the same, so one line with every cause repeats itself.

## Rejected

- A code of its own for the folder: a client would need a second case for the same next step.
- A list of the folder before the request log is emptied: the person asked for a clear, and the request log holds what they wanted gone.
