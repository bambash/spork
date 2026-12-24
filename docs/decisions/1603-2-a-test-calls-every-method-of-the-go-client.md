# D1603-2: A test calls every method of the Go client

Date: 2026-12-24

## Decision

Adds to D1602. A test finds each method of `internal/api/client` that sends a
request, calls it with made values, and compares the request and the answer
with the record of the route. The paths of the client stay text in the code.
`Do` is left out, because its caller gives the path.

The test compares each request with the record of the route that was sent, not
of the route that was meant. A method that calls another route of the same
shape passes, and the tests of each method are still needed. The test also
does not check the escaping of a text, because every made text is the same
short word. It does find a method that drops a set argument from its request,
and a method that sends the token where the route is open or leaves it out
where the route needs it.

## Why

The test checks the method, the path, the query, the body and the type of the
answer. It finds a new method by itself, so nobody adds a line for it.

## Rejected

- Generated constants for the paths. They hold no method and no type, and
  every call would still need a test.
- A test that reads the source. The paths are built in parts, so the test
  would have to run them in its head.
- A list of the calls in the test. A method that nobody lists is not checked.
