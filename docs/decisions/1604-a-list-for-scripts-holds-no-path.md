# D1604: A list for scripts holds no path

Date: 2026-12-23

## Decision

`spork models list`, `spork downloads` and `spork pull` print no full path of a file or a folder, also
not with `--json`.

The fields of a model in the JSON of `spork models list` keep the names and the values of the control
API. The list leaves out the path, `general_type`, `architecture` and `unsupported`. It adds `loaded`,
`state` and `fit`. The state of a model with no instance is `not_loaded`.

`spork models rm` still prints each path that it deletes.

## Why

The output of a list goes into scripts, logs and issue reports. A full path of a model folder often
holds the name of the user. The ID is enough for every other command.

A person must see the paths before a delete, because a delete is final.

## Rejected

- The types of the API as they are: they hold the path and the folder.
- An empty path in the same types: an empty path means a demo model there.
