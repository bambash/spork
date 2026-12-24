# D1635-2: A setup error names the file and not its path

Date: 2026-12-23

## Decision

Adds to D1604, which keeps the full path out of `spork models list`, `spork downloads` and
`spork pull`. When a command that talks to the daemon cannot read the run file or the admin token
file, its error names the kind of file, and not its path. When a command cannot read the config
file, its error names the kind of file, and not its path. A command other than `spork config` also
names `spork config path` in that error. The errors of `spork serve` are not covered by this
decision.

`spork config show`, `spork config get` and `spork config set` still print the path of a config file
that they cannot read.

## Why

An error goes into scripts, logs and issue reports, and the path often holds the name of the user. A
person repairs the config file by hand, and `spork config path` prints where it is.

## Rejected

- The path in every error: a person needs it for one file, and one command prints it.
- No path in the `spork config` commands: a person who runs them works on that file.
