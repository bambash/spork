# D1312: The memory of a loaded model comes from its processes

Date: 2026-12-23

## Decision

While an instance is ready, Spork reads what the processes of its engine hold: the dedicated GPU
memory that Windows counts for each process. The instance carries that number as `gpu_memory_bytes`.
It is null when there is no reading, and also when it is larger than the GPU memory in use on the
whole machine. The field `ram_bytes` stays on the wire, and it is null on every system for now: on
Windows Spork shows no RAM of a model, because the working set of the processes is not an honest
number of it. Spork never adds the two, never estimates one, and does not write them to the state
file. The workbench shows the GPU number with the model.

## Why

The GPU of an RTX Spark has a fixed share of the memory, and Windows sees only the rest (FN-06). So
dedicated GPU memory and working sets count different memory. A daemon that takes an engine over can
read the GPU number again, because the process and its tree are in the state file (D95).

The working set was measured on an RTX Spark, and it is not honest. On one engine that had run for
21 hours, the working set of its process tree fell to 0.08 GiB, while Shared Usage stayed at 2.31 GiB
and the available RAM rose by 2.5 GiB after the unload. So the working set can fall to almost nothing
while the engine still holds RAM. The read of the working set stays in the code for later use.

## Rejected

- **The difference between a reading before the load and one after it.** Other programs change the
  use in between, and a later change of the engine is not seen. The kept fit reading (D75, D90, D1517)
  holds the worst values of a window, and no GPU use.
- **The commit charge of the processes.** Windows charges GPU memory to it (FN-07), so it counts the
  same memory again.
- **The shared GPU memory of the processes.** It is normal RAM, and it can be in the working set too.
- **`nvidia-smi` for each process.** On Windows the tool has no number for a process.
- **One sum.** Page-locked RAM can be missing from a working set, so a sum would claim too much.
- **The working set as the RAM of a model.** It is measured as above, and it is not honest on an RTX
  Spark. It is not shown until a measurement shows that it is.
