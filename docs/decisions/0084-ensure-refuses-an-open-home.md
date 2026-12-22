# D84: Ensure refuses an open home

Date: 2026-12-21

## Decision

Adds to D83. `Ensure` refuses a home, `engines\` or `tools\` folder that is open to change, with the code `home_open`, before it makes anything inside the home. An `engines\` or `tools\` folder on a volume that keeps no access lists is refused the same way; a home on such a volume keeps the code `home_unprotected` of the run folder rule. A folder that others can only read is not refused, and neither is one whose list cannot be read. Spork never changes the list of such a folder, and no setting turns the refusal off.

## Why

A home that Spork makes passes, so only a folder that a person made by hand can fail, and the fix is one setting: a new `SPORK_HOME`, which Spork makes private. The secrets are in `run\`, which stays owner only, so a read right costs the privacy of settings and logs, not a secret. A failed read is no proof of an open folder, and a refusal on it would lock a person out.
