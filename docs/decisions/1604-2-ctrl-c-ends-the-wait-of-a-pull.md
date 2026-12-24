# D1604-2: Ctrl+C ends the wait of a pull, and not the download

Date: 2026-12-23

## Decision

`spork pull` asks the daemon for a download and waits for it. Ctrl+C ends the wait with 130, and the
download goes on. A second `spork pull` of the same download joins it. `spork downloads cancel` ends it.

A download that fails, is paused or is canceled ends the wait with 7, the code of a load that fails.

A name without a slash is a name of the catalog, and it must match in full. A name with a slash is a
repository of the Hub. A family of the catalog means its first variant with a download source. A
repository with several choices needs `--choice`.

The daemon alone decides whether the disk has enough space.

## Why

The daemon runs the download, as it runs a load, and `spork load` has the same rule. A download can
take hours, and a closed terminal must not end it.

A download is large. A part of a name could fetch the wrong model.

## Rejected

- Ctrl+C cancels the download: a person who closes the terminal would lose the work.
- A new exit code for a failed download: 7 already means that the work of the command failed, and the
  code in brackets says what failed.
- A search of the Hub for a name without a slash: a stranger's repository could answer to it.
- A check of the free space in the command: it would be a second copy of the margin.
