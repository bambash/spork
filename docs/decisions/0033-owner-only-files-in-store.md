# D33: Owner-only files in store

Date: 2026-12-19

## Decision

`store` may import `winsys`, and nothing else from Spork. A write with a mode that admits the owner only creates its file with an owner-only access list on Windows.

## Why

Windows ignores file modes, and a file that is made private after it was created can be opened in between. A file in a folder whose access list admits the owner only is private from the moment it exists, but that depends on the folder: the user can choose the home folder, and another tool can change the access list of a folder later. An access list that is part of the creation call does not depend on the folder. That call is a Win32 call, and `store` is where secret files are written.
