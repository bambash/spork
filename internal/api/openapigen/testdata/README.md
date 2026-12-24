# Test data for the OpenAPI description

This folder holds the files that `bash tools/ci.sh api-schema` reads.

| File | What it is |
|---|---|
| `openapi-3.1-schema.json` | The official JSON Schema of OpenAPI 3.1 |
| `openapi-3.1-with-schema-objects.json` | The schema that the step uses: the official one, with each schema object held to JSON Schema 2020-12 |
| `LICENSE-openapi` | The Apache License 2.0 that covers the schema, unchanged |
| `small.json` | A correct document with one route and one query parameter |
| `broken-parameter.json` | `small.json` with a parameter location that the schema refuses |
| `broken-schema.json` | `small.json` with a parameter schema that is a number |
| `broken-type.json` | `small.json` with a parameter schema of the unknown type `strin` |

## The official schema

| Item | Value |
|---|---|
| Address | `https://spec.openapis.org/oas/3.1/schema/2022-10-07` |
| Copied | 2026-12-24 (UTC), unchanged |
| SHA-256 | `da01ba28852cac0de53893797cb8d1942bc3b05084f526dcc216717dec314ed0` |
| Licence | Apache License 2.0. The full text is in `LICENSE-openapi`, copied unchanged from the `LICENSE` file of the [OpenAPI Specification repository](https://github.com/OAI/OpenAPI-Specification). |

The file is test data. It is not part of a release.

The JSON Schema 2020-12 meta-schema is not in this folder. The validator `jv` holds it.

## Changing these files

Do not edit `openapi-3.1-schema.json`. To update it, copy the new file from the address,
check its SHA-256, and update this table.
