# D1732-2: The usage commands show the recorded key

Date: 2026-12-24

## Decision

Replaces D1610-2. Changes D1610: `spork usage --by key` reads the usage history (D1732), and not the
request log. The refusal `usage_log_short` no longer exists. The rules of D1610 for whole hours, for
the reply speed, and for the first kept day stay.

`spork usage --by key` has one row for each key ID. It shows the name of the key today and the ID. A
revoked key shows its ID and the word `revoked`. The requests without a key show a dash, and the
requests of an earlier version show `not recorded`.

`spork usage requests` shows the name and the ID of the record, also for a revoked key.

## Why

The record holds the ID, so no command compares names. Two keys with one name have two rows, and the
ID is the one that `spork keys revoke` takes.

## Rejected

- One row for all revoked keys: `spork launch` makes a key for each start, and one row would hide
  which start used the tokens.
- Old requests in the row without a key: the row would count requests that had a key.
