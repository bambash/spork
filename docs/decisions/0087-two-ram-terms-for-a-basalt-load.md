# D87: Two RAM terms for a Basalt load

Date: 2026-12-21

## Decision

Adds to D85. The RAM tier of a Basalt load has two terms. The locked-RAM limit counts the cap (`resident-budget-gib`), because the engine checks the cap at the start and FN-46 records failures by the cap. The Windows RAM and commit limits count what the placement puts in RAM: the weights that the GPU does not hold, at least 1.5 GiB (an estimate, FN-48) and at most the cap. With no cap the tier stays unknown. A limit that is tight only by a cache that grows with the conversations shows `shorter_context` with the largest context at which each limit that holds that cache is at or below its tight threshold, or no step when no context is.

## Why

After D85 a library of eight Basalt packs read tight. Two of them were tight only because the tier counted at its cap while their weights fit on the GPU, and a load with a cap of 8 GiB put 1.5 GiB in RAM (FN-48). A pack that fits the share failed with no cap and loaded with a cap of 8 GiB (FN-46), so a pack with no cap keeps the step `set_ram_tier`. The loaded pack showed `smaller_model`, which does not help, and a shorter context does.
