# D1610-2: A key ID is shown only when it fits

Date: 2026-12-24

## Decision

`spork usage` and `spork usage requests` show the ID of a key only when one key of today has the name
of the record, and that key was created before the request. Otherwise they show the name alone, and
`key_id` is null with `--json`. Requests of keys with the same name share one row.

## Why

A usage record holds the name of a key and not its ID. Two keys can have one name, and `spork launch`
creates a key with the same name for each start and revokes it at the end. A wrong ID can make a
person revoke the wrong key.

One case stays: when two keys had one name and one of them was revoked, the requests that are newer than
the key that is left show the ID of that key, whichever of the two keys sent them.

## Rejected

- The first key with the name: it can be the wrong one.
- No ID at all: `spork keys revoke` takes the ID.
