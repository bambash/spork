# D1603: The workbench names a route by its operation ID

Date: 2026-12-24

## Decision

Adds to D1602. The generator `internal/api/openapigen` also writes
`web/src/api/routes.gen.ts`, from the same records as the description. It
holds the method and the path of each route, and the types of its parameters,
its body and its answer. The key is the operation ID.

`tygo` still writes `web/src/api/types.gen.ts`, with the wire types and the
constants. The routes file imports its types from there.

A page calls a route with `client.call` or `client.stream` and the operation
ID. It holds no path. A route that takes the admin token only is not in the
file. The tests and the fake daemon of the tests still write paths as text.

## Why

A wrong path, a wrong parameter or a wrong body then fails the type check. Go
stays the one source, and the workbench gets no new package.

The pages use constants such as the error codes and the topics. The
description does not hold them, so it cannot replace the file of `tygo`.

The fake daemon plays the server. Its own paths prove that a call still sends
what the server expects.

## Rejected

- A package of npm that makes types from the description. It gives a second
  set of names for the wire types, and it is one more package to update.
- The path as the key of a call. Every page would then hold paths again.
- One written function for each route. It is a second list of the routes.
