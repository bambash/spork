# D48: One click updates an engine and makes it the default

Date: 2026-12-19

## Decision

Adds to D46; it replaces nothing that D46 did not already replace. The workbench starts an install that also makes the new copy the default with one click on "Update <engine> to <version>", and the click is the confirmation. A check once a day, while `updates.check` is true (on by default), raises that notice. The check asks an engine's feed at most once a day: a saved answer younger than a day serves it, and a switch turned on runs the check at once, still under that floor.

## Why

The owner wants one click from the notice to the new version. A running model is not stopped by an update (D46), so making the new copy the default costs nothing until the next load. The once-a-day floor keeps a daemon that starts often from asking the publisher often.
