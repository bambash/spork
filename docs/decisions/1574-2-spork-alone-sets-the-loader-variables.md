# D1574-2: Spork alone sets the loader variables of an engine

Date: 2026-12-23

## Decision

A variable that makes a program load code never comes from the environment of Spork or from launch
settings into an engine. These are the variables that start with `LD_`, `DYLD_`, `PYTHON` or
`CUDA_INJECTION`. An adapter can set one itself, to a value that Spork made.

Basalt on Linux gets `LD_LIBRARY_PATH` in this way. The value is one folder: the folder of
`engines.cublas_dir`, or the folder `spork-cublas` of the copy. It holds no part of the value that the
person has. When neither folder is there, Spork sets no value, and the loader searches the system.

Spork refuses the folder of `engines.cublas_dir` when a library is missing, or when another account
can change the folder. The folder and both library files must be owned by the user of Spork or by
root, and have no group or world write bit. A library that is a link must point into the same folder.
The start, the check of the settings and the doctor of the engine get the same value.

## Why

Such a variable loads code into the process that holds the key of the engine. The person who started
Spork may have set it for another program, and launch settings can come from somebody else. No decision
stated this rule before.

A release of Basalt for Linux names no library folder in its program, so a library beside the program
is not found. `LD_LIBRARY_PATH` is the way without root that Basalt documents.

## Rejected

- Pass on the `LD_LIBRARY_PATH` of the person: each folder in it could load code into the engine.
- Change the library path inside the program: that changes a file whose archive is signed.
- `LD_PRELOAD`: it loads the libraries into each child process, Python too.
- Start the program through the loader with `--library-path`: the option does not reach the child
  process that opens the libraries.
