# D1602: The OpenAPI description is generated from Go

Date: 2026-12-23

## Decision

Go is the source of the control API. `internal/api/openapi.json` describes it
in OpenAPI 3.1, and `go generate ./internal/api/...` writes that file. Nobody
edits it by hand. CI fails when it is stale.

The file is checked in as JSON. The daemon does not serve it.

`internal/api/routes.go` holds the method, the path, the access and the
handler of each route. A record in `internal/api/operations_*.go` adds the
types, the query parameters and the error codes. The two join by the pattern
of the route. A route without a record is an error. Until every route has a
record, a route can be listed in `notDescribedYet` in `operations_test.go`.

The generator is `internal/api/openapigen`. It uses the standard library only.

- **Errors.** The body is one schema, `ErrorBody`. Each status of a route lists
  its stable codes. The codes that the middleware gives are derived from the
  access and the body of the route, so no record repeats them.
- **Permission.** Two bearer schemes exist: the admin token and the session of
  a workbench. A route that carries `x-spork-local-only` refuses a session that
  uses plain HTTP from another machine. The admin token, a session of this
  machine and a session over HTTPS can call it. A gateway key opens no route of
  this API.
- **Required fields.** In an answer, a field without `omitempty` is required. A
  field that a request can leave out has the tag `openapi:"optional"`, and the
  description does not require it.
- **Streams.** A stream is `text/event-stream` with a text schema. The extension
  `x-spork-event-schema` names the type of one event.
- **Version.** `info.version` is `v1`, the version of the path. It does not
  follow a release.

The description leaves out the gateway, the message texts, the detail of each
code, the security headers, and a set of values that is plain text in Go.

## Why

The handlers and the wire types are Go, and TypeScript types come from them
already. A second source would drift. The tests of the handlers check each
answer against the record of its route.

JSON needs no library in Go. The control API can change in any release, so no
program outside Spork should depend on a served description yet.

## Rejected

- A library that builds the document. It adds modules to `go.mod`, to the
  vulnerability scan and to the licence notices, and it needs the same record
  for each route or another form of handler.
- A document written by hand, with Go generated from it. Every handler would
  change.
- A generator that reads the bodies of the handlers. The codes come from the
  services, and a reader of the code would miss some.
- OpenAPI 3.2. It can describe a stream better, but fewer tools read it.
- YAML. The standard library does not write it.
