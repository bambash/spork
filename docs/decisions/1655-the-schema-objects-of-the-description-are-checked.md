# D1655: The schema objects of the description are checked

Date: 2026-12-24

## Decision

Adds to D1602. The step `api-schema` checks each schema object of
`internal/api/openapi.json` against the JSON Schema 2020-12 meta-schema. The
schema of the step wraps the official schema of OpenAPI 3.1 and defines its
anchor `meta` again. The meta-schema comes from the validator `jv`, whose
version `tools/ci.sh` pins.

The generator fails for a constant of a named string type that is not a plain
literal with its type. The message names the constant.

## Why

The official schema says only that a schema object is an object or a boolean.
It accepts the type `strin`. A constant that the generator leaves out makes an
enum that refuses a correct answer.

## Rejected

- A copy of the meta-schema in the repository. It is eight files with their
  own licence, and the validator holds them already.
- A Go library in `go.mod` and a test. It adds a module for a check that CI has.
- A refusal of unknown keywords in a schema object. It would also refuse the
  extensions and the keywords that OpenAPI allows there.
- A type check of the wire types to compute each constant. A plain literal is
  the form that every constant has.
