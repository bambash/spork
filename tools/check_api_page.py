#!/usr/bin/env python3
"""Fails when docs/api.md and the OpenAPI description name other routes.

The table with the columns Area, Method, Path and Access must hold each route of
internal/api/openapi.json once, with its access. A code span elsewhere on the
page that names a method and a path of the control API must name a route too.
The script reads two files and makes no network request.

Usage:

  python3 tools/check_api_page.py

Exit status: 0 when the page matches, 1 when it does not, and 2 when a file
cannot be read or the page has no table with the columns Area, Method, Path and
Access.
"""

from __future__ import annotations

import json
import re
import sys
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent
PAGE = "docs/api.md"
DESCRIPTION = "internal/api/openapi.json"
HEADER = ["Area", "Method", "Path", "Access"]
SPAN = re.compile(r"`(GET|POST|PUT|PATCH|DELETE) (/api/v1/[^`?]*)(?:\?[^`]*)?`")

Route = tuple[str, str]


class NoTable(Exception):
    """The page has no table with the columns of HEADER."""


def access_of(operation: dict) -> str:
    """Returns the word of the page for the permission of an operation."""
    schemes = sorted(name for entry in operation["security"] for name in entry)
    local = operation.get("x-spork-local-only", False)
    if schemes == ["adminToken", "session"]:
        return "Session, HTTPS" if local else "Session"
    if schemes == [] and not local:
        return "None"
    if schemes == ["adminToken"] and not local:
        return "Admin token"
    raise ValueError(f"{operation.get('operationId')}: the permission {schemes} has no word on the page")


def described(document: dict) -> dict[Route, str]:
    """Returns the access of each route of the description."""
    return {
        (method.upper(), path): access_of(operation)
        for path, item in document["paths"].items()
        for method, operation in item.items()
    }


def row(area: str, method: str, path: str, access: str) -> str:
    """Returns the table row of a route."""
    return f"| {area} | `{method}` | `{path}` | {access} |"


def cells(line: str) -> list[str]:
    return [cell.strip() for cell in line.strip().strip("|").split("|")]


def problems(text: str, routes: dict[Route, str]) -> list[str]:
    """Returns the differences between the page and the routes.

    Raises NoTable when the page has no table with the columns of HEADER.
    """
    out: list[str] = []
    seen: dict[Route, int] = {}
    in_table = False
    tables = 0
    for number, line in enumerate(text.splitlines(), 1):
        where = f"{PAGE}:{number}"
        for method, path in SPAN.findall(line):
            if (method, path) not in routes:
                out.append(
                    f"{where}: the text names {method} {path}, which the description has no route for. "
                    "Fix the path or remove the mention."
                )
        if not line.startswith("|"):
            in_table = False
            continue
        got = cells(line)
        if got == HEADER:
            in_table = True
            tables += 1
            continue
        if not in_table or set("".join(got)) <= set("-: "):
            continue
        if len(got) != len(HEADER):
            out.append(f"{where}: the row has {len(got)} cells, and the table has {len(HEADER)}. Give each row four cells.")
            continue
        route = (got[1].strip("`"), got[2].strip("`"))
        if route not in routes:
            out.append(
                f"{where}: the table names {route[0]} {route[1]}, which the description has no route for. "
                "Fix the method or the path, or remove the row."
            )
            continue
        if route in seen:
            out.append(
                f"{where}: the table names {route[0]} {route[1]} again. Line {seen[route]} has it already. "
                "Remove this row."
            )
            continue
        seen[route] = number
        if got[3] != routes[route]:
            out.append(
                f"{where}: the access of {route[0]} {route[1]} is {got[3]!r}, and the description says "
                f"{routes[route]!r}. Change the word to {routes[route]!r}."
            )
    if tables == 0:
        raise NoTable(f"{PAGE}: no table has the columns {', '.join(HEADER)}")
    for method, path in sorted(set(routes) - set(seen), key=lambda route: (route[1], route[0])):
        out.append(
            f"{PAGE}: no row for {method} {path}, which the description has. "
            f"Add a row to the table: {row('<area>', method, path, routes[(method, path)])}"
        )
    return out


def run(repo: Path) -> tuple[int, list[str]]:
    """Compares the page and the description of the repository at repo.

    Returns the exit status and the lines to print.
    """
    try:
        document = json.loads((repo / DESCRIPTION).read_text(encoding="utf-8"))
        routes = described(document)
    except (OSError, ValueError, KeyError, TypeError) as error:
        return 2, [f"{DESCRIPTION}: the check cannot read the description: {error}"]
    try:
        text = (repo / PAGE).read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as error:
        return 2, [f"{PAGE}: the check cannot read the page: {error}"]
    try:
        found = problems(text, routes)
    except NoTable as error:
        return 2, [f"{error}. Add the table of the routes."]
    if found:
        return 1, found + [f"{len(found)} differences between {PAGE} and {DESCRIPTION}."]
    return 0, [f"{PAGE} names the {len(routes)} routes of {DESCRIPTION}."]


def main() -> int:
    status, lines = run(REPO)
    for line in lines:
        print(line, file=sys.stderr if status == 2 else sys.stdout)
    return status


if __name__ == "__main__":
    sys.exit(main())
