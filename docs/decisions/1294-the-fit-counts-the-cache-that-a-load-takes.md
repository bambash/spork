# D1294: The fit counts the cache that a load takes

Date: 2026-12-23

## Decision

Changes D85 and D87 for one kind of machine. On Windows, with a GPU that shares its memory (D1450),
the cache of a Basalt load whose pool grows with the conversations counts as at most 3 GiB. The term
stays soft. The weights leave room for it.

The rule does not run with an engine plan, with `kv-resident`, with another value of `kv-pool`, on
Linux, on a GPU with memory of its own, or when the kind of memory is not known. The fit then counts
the cache of the whole context, as before.

The context of the step `shorter_context` still counts the whole cache.

A Basalt pack that streams from the disk on Windows shows the step `smaller_model` when its commit
limit binds and no shorter context applies. A page file below the GPU share keeps the step it had
before this change.

## Why

The label says whether a load can fail. A pack of 55.1 GiB with a full-context cache of 126 GiB
loaded three times on a 96 GiB share, and its pool held under 3 GiB after the load (FN-47). Its label
was "tight". Before this change the fit counted the whole cache, so a pack with a long context read
"tight" when its full cache did not fit beside the weights.

The change makes no label worse, so a load on demand refuses nothing new (D1508).

## Rejected

- **A hard term.** The 3 GiB is an upper bound from one pack. It must not refuse a load.
- **The same rule on a GPU with memory of its own.** No load there was measured for it, and one pack
  fails on a long prompt (FN-86).
- **A shorter context by default.** The pool costs no memory until a conversation needs it.
- **"Will not fit" for a pack above some size.** No official pack has failed on an RTX Spark because
  of its size.
- **"Will not fit" for a pack with no cap at the 96 GB split.** Two packs failed that way (FN-46), but
  a smaller pack was not measured, and the label would refuse a load on demand.
