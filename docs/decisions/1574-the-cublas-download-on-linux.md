# D1574: The cuBLAS download on Linux

Date: 2026-12-23

## Decision

Changes D55, D1449 and D1570. D55 says "Only Windows on Arm is pinned." Linux on x86-64 and Linux
on Arm64 are pinned too. D1449 and D1570 say that an install adds no cuBLAS on Linux. It now does.

An install of Basalt on Linux takes the cuBLAS libraries from the first of these that has them:

1. The folder of the setting `engines.cublas_dir`.
2. The system, when its loader cache lists both libraries.
3. Another copy of Basalt that Spork installed, when each file has the pinned SHA-256.
4. The package `nvidia-cublas` that NVIDIA publishes on PyPI, pinned by its address, size and SHA-256.

Only the two libraries and NVIDIA's licence file leave the package, each checked by its own size and
SHA-256. They go into the folder `spork-cublas` of the copy, and D1574-2 says how Basalt finds them.
The notice is the one of D55, in the same place, with no checkbox. Spork downloads only in an install
that a person starts.

The pin is for CUDA 13. For a release that names another major version, Spork downloads nothing, and
the doctor of the engine checks the system.

## Why

The system package and its loader cache need root. The machine downloads the files from NVIDIA's own
publication, so Spork does not redistribute them. The pinned version is newer than the CUDA release
that the Linux archives name, 13.0.2. It is the version of one trial on an RTX Spark, with Ubuntu on Arm64
under WSL2. In that trial, Basalt v0.10.0 found these libraries through `LD_LIBRARY_PATH`, its doctor reported
cuBLAS 13.11.0 with the status `ok`, and a trial build of Spork loaded two models (FN-91, issue 570). No release
of Spork was tried, and nothing was tried on x86-64 with this package.

## Rejected

- The CUDA redistributables, as on Windows: their Linux archives are `.tar.xz` files of 0.8 and 1.0 GB,
  which the standard library of Go cannot read.
- An install with `uv`: it adds a resolver and a package index to what Spork trusts, and it installs a
  second package that Basalt does not need.
- One shared folder for every copy: it needs its own record and its own removal. Hard links save the
  same space.
- Always download, also with a system package: up to 520 MB for a file that is there.
