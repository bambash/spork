# D1576: The advice for RAM that ran out

Date: 2026-12-24

## Decision

Adds to D73 and D1449. A Basalt load that ends with "RAM ran out loading" has the class `out_of_memory` and one of two causes. When the engine names a RAM budget, the cause is `ram_tier_too_large`, and the advice sends the person to the launch setting `resident-budget-gib` and to the value in the engine log. For every other form the cause is `ram_ran_out`, and the advice is to close programs or to choose a smaller model. The line "commit charge used up while loading" has the cause `commit_limit`. The texts are the same on Windows and on Linux.

The advice of `basalt_ram_tier` names a proposed value only as a condition.

## Why

The engine measured the free RAM, so the cause is certain. The next step differs only when the engine names a budget.

The engine also names `--resident-experts` and `--mmap-experts`, for every model that keeps no resident copy. Only one model family takes these options, and another model refuses to start with them.

Spork proposes a RAM budget at two memory splits of the RTX Spark. Everywhere else, "the proposed value" does not exist.

## Rejected

- The advice names the option that the engine names: a model can refuse it.
- The advice copies the value from the log: the advice holds no log text (D73).
- The advice names 8 GiB: that value was measured at two memory splits only.
- One cause for every form: the person with a budget to set would close programs instead.
- The pattern in the shared rules of all engines: the words belong to Basalt.
