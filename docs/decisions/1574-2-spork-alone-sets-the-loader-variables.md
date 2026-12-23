# D1574-2: Spork alone sets the loader variables of an engine

Date: 2026-12-23

## Decision

A variable that makes a program load code never comes from the environment of Spork or from launch
settings into an engine. These are the variables that start with `LD_`, `DYLD_`, `PYTHON` or
`CUDA_INJECTION`. An adapter can set one itself, to a value that Spork made.

Basalt on Linux gets `LD_LIBRARY_PATH` in this way. The value is one folder, and it holds no part of
the value that the person has. The folder is either the folder of `engines.cublas_dir`, or the folder
`spork-cublas` of the copy. Spork puts the resolved path of the folder into the variable: the path with
every link followed. With the setting empty, Spork sets no value when the folder of the copy does not
hold both libraries. The loader then searches the system.

Spork checks both folders with the same rules, before any engine uses one. The loader takes every
library that the engine needs from the folder before it searches the system. So the check covers every
entry of the folder, and not only the two cuBLAS files:

- The folder is a full path without `..`, and its resolved path has no colon, semicolon or dollar sign.
- The folder is owned by the user of Spork or by root, and has no group or world write bit.
- Each regular file and each link in the folder is owned by the user of Spork or by root. A file also has
  no group or world write bit. A link has no mode of its own, so only its owner counts.
- A link leads to a file in the same folder. Every link of a chain is checked, so a chain that leaves the
  folder and comes back is refused. An entry that is neither a file, a link nor a subfolder is refused.
- The folder holds both cuBLAS libraries, and no entry named `glibc-hwcaps` or `tls`. A loader
  searches those before the folder itself.
- Each subfolder is owned by the user of Spork or by root, and has no group or world write bit. An older
  loader also searches the subfolders that are named for the processor and its features, and Spork cannot
  name them all. Spork does not look inside a subfolder.
- The folder holds at most 4096 entries, subfolders included. Spork refuses a folder with more.
- The folder itself also passes the access list of the system. That check reads the owner and the mode of
  the folder only, with the real user id of Spork.

A setting that names a folder that fails a rule refuses the start with `cublas_dir_refused`. A folder of
the copy that fails a rule refuses the start in the same way. Spork never skips such a folder. The
start, the check of the settings and the doctor of the engine get the same resolved path.

Only `spork config set engines.cublas_dir` and the config file on the machine set the folder. The
API cannot set it. On Windows the setting has no effect.

The limits that stay:

- Spork does not check the parent folders. A user who can write to a parent folder, without the sticky
  bit, can replace the whole folder between two starts. The check at each start then judges the new
  folder, and refuses it when it fails.
- Spork does not check the files inside a subfolder. On a system with an older loader, a library inside a
  subfolder that is named for the processor is loaded before the one in the folder.

## Why

Such a variable loads code into the process that holds the key of the engine. The person who started
Spork may have set it for another program, and launch settings can come from somebody else. No decision
stated this rule before.

A release of Basalt for Linux names no library folder in its program, so a library beside the program
is not found. `LD_LIBRARY_PATH` is the way without root that Basalt documents.

The loader takes a library from the folder even when it is not one of the two cuBLAS files. A CUDA
library folder holds other libraries too, such as the C++ runtime. So the check covers the whole folder.

The glibc loader searches `glibc-hwcaps` from version 2.33, and it searched `tls` until version 2.37. An
older loader also searches the subfolders named for the processor. These facts come from the NEWS file of
glibc, for versions 2.33 and 2.37.

## Rejected

- Pass on the `LD_LIBRARY_PATH` of the person: each folder in it could load code into the engine.
- Check only the two cuBLAS files: the loader would load any other library of the folder that the
  engine needs, and such a library could belong to another account.
- Change the library path inside the program: that changes a file whose archive is signed.
- `LD_PRELOAD`: it loads the libraries into each child process, Python too.
- Start the program through the loader with `--library-path`: the option does not reach the child
  process that opens the libraries.
- Set the folder through the API: a route that writes the folder could make an engine load code.
