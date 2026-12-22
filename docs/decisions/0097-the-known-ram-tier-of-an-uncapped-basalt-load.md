# D97: The known RAM tier of an uncapped Basalt load

Date: 2026-12-21

## Decision

Adds to D87. A Basalt load with no cap has a known RAM tier in one case: no plan, no resident cache, a pack of at most 61.9 GB whose weights fit on the GPU, Windows sees 45 to 48 GiB, and the GPU share is at least 78 GiB. The tier counts as the most RAM that a recorded load locked, and it is a soft term in every limit. The disk limit counts the disk with less free space of the models disk and the home disk. A disk with no reading is left out.

## Why

One pack of 61.9 GB loaded there with no cap (FN-46), and its label was tight. The rule extends that to smaller packs. The tier of that load was not recorded, so the count is high, and as a soft term it can make a label tight but never will not fit. The place of an engine's cache is not recorded, so either disk can hold it. At the 96 GB split the same pack failed with no cap, so the rule does not hold there.
