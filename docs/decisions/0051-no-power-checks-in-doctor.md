# D51: No power checks in Doctor

Date: 2026-12-20

## Decision

Doctor does not check or change power settings: it has no power checks and offers no power fix. An entry of a power fix in the undo journal can still be undone.

## Why

The checks cannot know a setup that the owner tuned by hand, and the right values differ by model and by owner. A write of a power plan makes that plan active again, so Windows applies every stored value of it. The vendor tool of the reference machine changes the active plan with the power mode and the charger, so a fix holds for one plan only.
