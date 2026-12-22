# D1459: The catalog says which weights must be in the GPU memory

Date: 2026-12-22

## Decision

Adds to D85. The catalog holds, for an official pack where it is known, the least size of the
weights that Basalt always keeps in the GPU memory. A pack without the number keeps its label.

The label is "will not fit" when that size is larger than the whole GPU memory. The rule runs only
when all of these hold:

- The engine is Basalt.
- The machine profile says that the GPU has memory of its own (D1450).
- The number is known, and it is not larger than the size of the files.
- The GPU memory is known.
- No engine plan is used for the load.
- No setting turns the drafter off or picks another one.

In every other case the label is the one that Spork gives today. A pack that gets the label stays
in the list with its download. A load that a person asks to replace the loaded model with it is refused with `model_wont_fit`, and the loaded model stays. A load on demand does not check the fit: it unloads the loaded model, the load fails, and Spork starts that model again.

A library model gets the number when its format, quantization, size, context length and cache shape
are those of the catalog variant.

The number comes from the tensor table of the pack and from the Basalt source at v0.10.0. Whoever
moves the catalog to a newer Basalt checks that Basalt still keeps these weights in the GPU memory.

## Why

On a machine with 16 GB of GPU memory, a pack of 32.0 GiB (34,384,266,513 bytes) loads, and a pack
of 18.0 GiB (19,307,681,408 bytes) does not. Basalt keeps the experts of the first in RAM. It keeps
all text weights of the second in the GPU memory. The size of a file cannot show this.

A wrong "will not fit" keeps a person from a model that works, and it stops a swap. So the rule
uses a lower bound, the whole GPU memory and no estimate.

## Rejected

- **The file size.** It counts an image encoder that stays in RAM, and it calls the 32.0 GiB pack
  too large.
- **The name, or the presence of experts in the pack.** Basalt lists a mixture of experts that
  keeps no experts in RAM.
- **The plan of the engine.** Basalt opens the GPU to make it, and it needs the file.
