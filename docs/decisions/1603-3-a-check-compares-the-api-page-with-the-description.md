# D1603-3: A check compares the API page with the description

Date: 2026-12-24

## Decision

Adds to D1602. `docs/api.md` has one table row for each route of the control
API: its area, its method, its path and who can call it. The step `docs` of
`tools/ci.sh` compares the rows with `internal/api/openapi.json`. A code span
on the page with a method and a path of the control API must name a route too.

People write the page. The check does not compare the text, the fields or the
error codes.

## Why

The list of the routes on the page was not complete, and nobody saw it. The
check needs only Python, so it runs in the job that already reads the page.

## Rejected

- A generated table. A Go generator would write into a user document, and a
  change of a document runs no Go job.
- The old row with many routes in one cell. A program cannot read it safely,
  and it had no place for the access of each route.
