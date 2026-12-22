# D30: The workbench session is a bearer token

Date: 2026-12-19

## Decision

The workbench session is a bearer token that the browser keeps in the storage of the workbench's origin. There is no session cookie. The daemon keeps the list of sessions.

## Why

A cookie has no port in its scope: every other server on the loopback address receives it, and a program can replay it. Browser storage is scoped to the port. A browser never sends a bearer token on its own, so a request forged by another site carries no credentials. Supersedes the session cookie of the first draft.
