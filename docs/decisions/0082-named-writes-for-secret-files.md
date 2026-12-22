# D82: Named writes for secret files

Date: 2026-12-21

## Decision

Adds to D33. `store` has a named secret write, `WriteSecretFile` and `WriteSecretJSON`, which ignores the mode that a caller passes and makes the file owner only from the moment it exists. The engine key file of a start uses it. The other secret files are written through `store` with an owner-only mode, which gives the same access list, and move to the named write in a follow-up. A guard test fails on a raw `os` write outside `store` that is not on its allow list.

## Why

The access list is part of the creation call, so the file is private whatever its folder is. One named call is easy to review, and the guard keeps new raw writes out of the product code.
