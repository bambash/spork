# D1749: The catalog holds the measured size of a conversation cache

Date: 2026-12-24

## Decision

Adds to D1294. The memory facts of a catalog variant can hold measured sizes of the conversation
cache: the length of the conversation, the slots of the load, and the rise of the GPU memory of the
engine. The search for the conversation that fits, and the context of the step `shorter_context`, use
a measured size for a conversation that is not longer than the measured one. The smaller of the
measured size and the estimate from the cache shape counts.

A conversation longer than every measured one keeps the estimate from the cache shape. The rule runs
only on Windows with a GPU that shares its memory, with a pool that grows, and with no engine plan, no
`kv-resident`, no `kv` setting and no drafter setting that changes the drafter. A load with more slots
than a measurement does not use it, because no such load was measured.

No label reads the measured sizes, so no load is refused or allowed because of them (D1508).

A library model gets the sizes when it has the facts of the variant, as in D1459. Whoever moves the
catalog to a newer Basalt measures them again.

## Why

The estimate for Mistral 5 Nano is 63 GiB for the full context. It counts 72 layers in fp16. In Basalt
v0.11.0, 8 of the 72 layers and the drafter hold a cache that grows, and the default type is fp8. The
engine held 3.37 GiB more at 199,883 tokens and 5.79 GiB more at 364,761 tokens (FN-103).

The source gives 6,544 bytes for each token, which is 2.22 GiB at 364,761 tokens. The engine held more
than that, so the size from the source is not safe either.

## Rejected

- **8 cache layers in the catalog.** The estimate is then 2.44 GiB at 364,761 tokens, under the
  measured size.
- **Another default cache type for Basalt.** Other packs use fp16 by default.
- **A rate for each token.** It says something about lengths that nobody measured, and it is too low
  for a short conversation.
