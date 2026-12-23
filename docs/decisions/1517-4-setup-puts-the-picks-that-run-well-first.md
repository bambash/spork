# D1517-4: Setup puts the picks that run well first

Date: 2026-12-23

## Decision

Adds to D1517-2 and D1517-3. On a GPU with memory of its own, Setup sorts the picks into three
groups, in this order:

1. The picks with no mark that do not show "Will not fit". A pick with no label counts here.
2. The picks with a mark.
3. The picks that show "Will not fit".

The catalog order stays inside each group. A pick gets a mark when it has the reason
`weights_exceed_memory` (D1517-3), or when it has a known failure of the long prompt on that kind of
GPU memory (D1517-2). A pick shows one mark. The failure wins over the disk. The words are:

- "Slow: reads from the disk", for a pick that reads a part of its weights from the disk.
- "Fails on long prompts", for a pick with a known failure.

A pick that will not fit shows its label and no mark. No pick is hidden, and each keeps its download.
A pick whose download is held or started keeps the first place. The mark of a known failure stays
until a measurement of a later Basalt shows the fault gone. A newer installed engine alone does not
remove it. The mark "Slow: reads from the disk" comes from the fit reading of the moment. It goes when
the pack fits in the GPU memory and the available RAM.

The rows do not move after they have shown. While the fit read is pending on such a GPU, the
"Other models" rows do not show. The first answer sets their order, and a later answer changes the
labels and the marks, not the places.

The picks, with the primary Download button, show when the machine read has answered or failed, or the
daemon has no machine route. On a GPU with memory of its own they also wait for the first fit answer, or
its failure. Until then the step reads as it does while the catalog loads.

On shared or unknown memory, Setup keeps the order, the labels and the words of the catalog, and no
pick has a mark. The order of the cards on Discover does not change.

## Why

The catalog has one order, and it was made on a machine with shared memory. On a 16 GB GPU that order
puts a pack that does not load before packs that load. The label cannot sort the picks, because the
fast pack and the slow packs all read "Tight".

The first group is not "the file is smaller than the GPU memory". The first pick is a pack of 32.0 GiB
that keeps part of its experts in RAM. It runs at more than 200 tokens per second (FN-85).

A mark is short text. It tells a person what to expect before the download starts.

## Rejected

- **Hide the marked picks.** A person can have a reason to want the pick, and the page says what to
  expect.
- **Keep the catalog order.** The order puts a pack that does not load first on a 16 GB GPU.
- **A second order in the catalog.** It would need a list for each size of GPU memory.
- **An order by size.** The smallest pack is the one that does not load.
