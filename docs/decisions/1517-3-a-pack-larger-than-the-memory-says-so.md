# D1517-3: A pack that is larger than the memory says so

Date: 2026-12-23

## Decision

Adds to D9 and D1459. A verdict holds the reason `weights_exceed_memory` when the file of a pack is
larger than the whole GPU memory and the available RAM together. The rule runs only when all of these hold:

- The engine is Basalt.
- The machine profile says that the GPU has memory of its own (D1450).
- The size, the GPU memory and the available RAM are known.
- No engine plan is used for the load.
- The rule of D1459 does not apply.

The reason changes no label, no limit and no sum. No load is refused for it. The two list routes
send the reason beside the label when the model may still load.

## Why

On a 16 GB GPU, a pack of 32.0 GiB runs at more than 200 tokens per second, and a pack of 122.6 GiB
at 9 to 12 (FN-85, FN-86). Both have the label "tight", so a person cannot tell them apart before a
download. The label stays, because it says whether the load can fail.

The available RAM decides and not the whole RAM: a pack of 55.1 GiB left 18.8 GiB on the disk of a
machine whose GPU memory and whole RAM are larger than the pack.

## Rejected

- **The label "streams from disk".** It says that the load works, and Spork does not know that.
- **The streamed bytes of the verdict.** Basalt sizes its RAM tier itself, so the number is above 0
  for the fast pack too.
- **The same rule on a machine that shares its memory.** The labels there are measured, and they do
  not change.
- **A refused load.** The pack works, slowly.
- **A cap that a person set as less RAM.** The page would then say that the model is larger than the
  GPU memory and the free RAM, which is false for a pack that fits in them. A load with a cap can get
  words of its own in a later issue.
