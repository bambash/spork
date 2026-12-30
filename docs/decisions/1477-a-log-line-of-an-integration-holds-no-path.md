# D1477: A log line of an integration holds no path

Date: 2026-12-30

## Decision

Adds to D1389. A log line of `internal/integrations` has a fixed message and only the attributes `integration`, `error`, `key` and `count`. Each error that such a line logs goes through `causeOf`, which gives the system error or an error of the package with a fixed text. A test reads the code of the package and fails when a line has another form.

When Spork cannot remove its copy of a settings file, the log gets a line without the path, and the answer names the copy. After an undo, the answer has a note. After an apply that failed, the answer has a code and the sentence, also when the failure had no code of its own.

## Why

The path of a settings folder holds the name of the person's account, and a log can leave the machine in a bug report. The error of the system repeats the full path, so a line without a path attribute can still hold one. The answer goes to the person who owns the folder, so it can name the copy, and the copy can hold a key.

## Rejected

- A test over each run of Apply and Undo alone: a line on a failure that no test reaches could still hold a path.
