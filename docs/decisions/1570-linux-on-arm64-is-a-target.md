# D1570: Linux on Arm64 is a target

Date: 2026-12-23

## Decision

Changes D1460 and adds to D88. D1460 says "Linux on Arm64 is not a target." and "Nothing is
measured on Linux on Arm64, so no text may suggest it." This decision replaces these two
sentences. The two targets of D1460 and their order stay. A third target comes after them: Linux
on Arm64 under WSL2 on an RTX Spark.

For this target, Spork does these things:

- A release is to hold a program for Linux on Arm64, and CI is to build and start it. On
  2026-12-23, no release held one. CI built the packages and ran the Go tests on Linux on Arm64.
- Spork is to install and run Basalt, and to refuse an install of llama.cpp and vLLM (D1454).
  On 2026-12-23, the trial build installed Basalt and loaded models (see Why). No build without
  its two changes had loaded a model on this system.

On 2026-12-23, these things did not work there:

- Spork did not recognize the RTX Spark. Doctor skipped the checks that need it, the check of the
  system libraries of Basalt among them.
- Spork proposed no launch settings.
- Spork downloaded no cuBLAS and did not pass `LD_LIBRARY_PATH` to Basalt. The libraries must be in
  the `ldconfig` cache, and a change of that cache needs root.
- A model on a Windows drive loaded slowly.

A text that calls this system supported names these limits or links to them. A text that lists
every system names this target last. The home page and the other short texts can leave it out. They
still name Linux x86-64, as D1460 says.

Linux on Arm64 without WSL2 is wanted later. On 2026-12-23 nobody had tried it, so Spork makes no
promise there until a machine is measured.

## Why

In a trial on an RTX Spark with Ubuntu 26.04 under WSL2, a trial build of Spork installed Basalt
v0.10.0, loaded two official packs on the GPU, answered requests, and swapped the models on demand.
That build had a pin of uv for the system, which Spork now has. It also passed `LD_LIBRARY_PATH` to
the engine and followed links to model files. Spork does neither. No build without these two changes
has loaded a model on this system, and cuBLAS from the `ldconfig` cache was not tried there.

## Rejected

- Wait until every limit is gone: the parts worked in the trial, and a test on each pull request
  guards the code.
- Every Linux machine on Arm64 as a target today: the archive of Basalt is for a GPU of the kind
  `sm_121`, and no machine without WSL2 was tried.
