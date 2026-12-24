# D1606-2: A recipe from the settings in use

Date: 2026-12-24

## Decision

Adds to D1440. `spork recipes set --from-current` copies every setting that a start with no settings
sends now, also the full context, and then applies the pairs. Without it, the recipe holds the pairs
alone. A recipe with the same name is replaced as a whole. When Spork proposes a RAM cap for the model
on this machine and the recipe holds none, the command prints a caution on standard error and saves
the recipe. A person who ignores the proposal gets no caution. The daemon says what it proposes and
checks each value. The command holds no rule about memory.

## Why

A recipe replaces the saved settings and the proposal, so a recipe with one setting drops the RAM cap
without a sign. The copy keeps it. A recipe without the cap can be what the person wants, so the
command warns and does not refuse. The choice to ignore the proposal already answers the caution.

## Rejected

- A merge with the recipe that has the name: a setting that the person did not type would stay.
- A refusal without the cap: the API and the workbench save such a recipe.
- The cap added without a question: the recipe would hold a value that the person did not name.
- The full context left out, as the workbench does: the recipe would not hold every setting in use.
