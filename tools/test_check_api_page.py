"""Tests of tools/check_api_page.py.

Run from the repository root: python3 -m unittest discover -s tools -p test_check_api_page.py
"""

from __future__ import annotations

import json
import shutil
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import check_api_page  # noqa: E402

REPO = Path(__file__).resolve().parent.parent

HEAD = """# API

The **Access** column says who can call a route.

| Area | Method | Path | Access |
|---|---|---|---|
"""

GOOD_ROWS = [
    "| Examples | `GET` | `/api/v1/examples/open` | None |",
    "| Examples | `GET` | `/api/v1/examples/session` | Session |",
    "| Examples | `PUT` | `/api/v1/examples/local` | Session, HTTPS |",
    "| Examples | `POST` | `/api/v1/examples/admin` | Admin token |",
]


def page(rows: list[str]) -> str:
    """Returns an invented page with the table of rows."""
    return HEAD + "\n".join(rows) + "\n"


def description() -> dict:
    """Returns an invented description with one route for each access word."""
    session = [{"session": []}, {"adminToken": []}]
    return {
        "paths": {
            "/api/v1/examples/open": {"get": {"operationId": "open", "security": []}},
            "/api/v1/examples/session": {"get": {"operationId": "session", "security": session}},
            "/api/v1/examples/local": {
                "put": {"operationId": "local", "security": session, "x-spork-local-only": True},
            },
            "/api/v1/examples/admin": {"post": {"operationId": "admin", "security": [{"adminToken": []}]}},
        }
    }


def routes() -> dict:
    return check_api_page.described(description())


class AccessTest(unittest.TestCase):
    def test_each_access_word_comes_from_its_security(self) -> None:
        got = routes()
        self.assertEqual(got[("GET", "/api/v1/examples/open")], "None")
        self.assertEqual(got[("GET", "/api/v1/examples/session")], "Session")
        self.assertEqual(got[("PUT", "/api/v1/examples/local")], "Session, HTTPS")
        self.assertEqual(got[("POST", "/api/v1/examples/admin")], "Admin token")

    def test_a_permission_without_a_word_raises(self) -> None:
        with self.assertRaises(ValueError) as caught:
            check_api_page.access_of({"operationId": "odd", "security": [{"other": []}]})
        self.assertIn("odd", str(caught.exception))


class ProblemsTest(unittest.TestCase):
    def test_a_matching_page_gives_no_problem(self) -> None:
        self.assertEqual(check_api_page.problems(page(GOOD_ROWS), routes()), [])

    def test_a_missing_row_names_the_route_and_gives_the_row_to_add(self) -> None:
        rows = [row for row in GOOD_ROWS if "/session" not in row]
        got = check_api_page.problems(page(rows), routes())
        self.assertEqual(len(got), 1)
        self.assertIn("no row for GET /api/v1/examples/session", got[0])
        self.assertIn("| <area> | `GET` | `/api/v1/examples/session` | Session |", got[0])

    def test_an_unknown_route_in_the_table_fails(self) -> None:
        rows = GOOD_ROWS + ["| Examples | `GET` | `/api/v1/examples/unknown` | None |"]
        got = check_api_page.problems(page(rows), routes())
        self.assertEqual(len(got), 1)
        self.assertIn("GET /api/v1/examples/unknown", got[0])
        self.assertIn("Fix the method or the path, or remove the row.", got[0])

    def test_a_wrong_method_fails_and_the_route_is_missing(self) -> None:
        rows = [row.replace("`GET` | `/api/v1/examples/session`", "`POST` | `/api/v1/examples/session`") for row in GOOD_ROWS]
        got = check_api_page.problems(page(rows), routes())
        self.assertEqual(len(got), 2)
        self.assertTrue(any("the table names POST /api/v1/examples/session" in line for line in got))
        self.assertTrue(any("no row for GET /api/v1/examples/session" in line for line in got))

    def test_a_wrong_access_word_fails_and_names_the_route(self) -> None:
        rows = [row.replace("| Session |", "| None |") if "/session" in row else row for row in GOOD_ROWS]
        got = check_api_page.problems(page(rows), routes())
        self.assertEqual(len(got), 1)
        self.assertIn("the access of GET /api/v1/examples/session is 'None'", got[0])
        self.assertIn("Change the word to 'Session'.", got[0])

    def test_a_row_that_is_there_twice_fails(self) -> None:
        got = check_api_page.problems(page(GOOD_ROWS + [GOOD_ROWS[0]]), routes())
        self.assertEqual(len(got), 1)
        self.assertIn("names GET /api/v1/examples/open again", got[0])
        self.assertIn("Line 7 has it already", got[0])

    def test_a_row_with_three_cells_fails(self) -> None:
        rows = ["| Examples | `GET` | `/api/v1/examples/open` |"] + GOOD_ROWS[1:]
        got = check_api_page.problems(page(rows), routes())
        self.assertTrue(any("the row has 3 cells" in line for line in got))

    def test_a_page_without_the_table_raises(self) -> None:
        with self.assertRaises(check_api_page.NoTable):
            check_api_page.problems("# API\n\nNo table here.\n", routes())

    def test_the_table_of_the_gateway_routes_is_not_read(self) -> None:
        text = (
            "| Method | Path | API | Key scope |\n"
            "|---|---|---|---|\n"
            "| `GET` | `/v1/models` | OpenAI | `inference+models` |\n\n"
            + page(GOOD_ROWS)
        )
        self.assertEqual(check_api_page.problems(text, routes()), [])

    def test_a_code_span_with_a_query_passes(self) -> None:
        text = page(GOOD_ROWS) + "\nUse `GET /api/v1/examples/session?fresh=true` to read it.\n"
        self.assertEqual(check_api_page.problems(text, routes()), [])

    def test_a_code_span_with_an_unknown_path_fails(self) -> None:
        text = page(GOOD_ROWS) + "\nUse `GET /api/v1/examples/gone` to read it.\n"
        got = check_api_page.problems(text, routes())
        self.assertEqual(len(got), 1)
        self.assertIn("the text names GET /api/v1/examples/gone", got[0])


class RunTest(unittest.TestCase):
    def repo(self, text: str | None, document: object) -> Path:
        """Writes an invented repository and returns its folder."""
        folder = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, folder, True)
        (folder / "internal/api").mkdir(parents=True)
        (folder / "docs").mkdir()
        if isinstance(document, str):
            (folder / check_api_page.DESCRIPTION).write_text(document, encoding="utf-8")
        else:
            (folder / check_api_page.DESCRIPTION).write_text(json.dumps(document), encoding="utf-8")
        if text is not None:
            (folder / check_api_page.PAGE).write_text(text, encoding="utf-8")
        return folder

    def test_a_matching_page_exits_0(self) -> None:
        status, lines = check_api_page.run(self.repo(page(GOOD_ROWS), description()))
        self.assertEqual(status, 0)
        self.assertEqual(lines, ["docs/api.md names the 4 routes of internal/api/openapi.json."])

    def test_a_difference_exits_1(self) -> None:
        status, lines = check_api_page.run(self.repo(page(GOOD_ROWS[:3]), description()))
        self.assertEqual(status, 1)
        self.assertIn("no row for POST /api/v1/examples/admin", lines[0])
        self.assertEqual(lines[-1], "1 differences between docs/api.md and internal/api/openapi.json.")

    def test_a_missing_page_exits_2(self) -> None:
        status, lines = check_api_page.run(self.repo(None, description()))
        self.assertEqual(status, 2)
        self.assertIn("cannot read the page", lines[0])

    def test_a_page_without_a_table_exits_2(self) -> None:
        status, lines = check_api_page.run(self.repo("# API\n", description()))
        self.assertEqual(status, 2)
        self.assertIn("no table has the columns Area, Method, Path, Access", lines[0])

    def test_a_page_that_is_not_utf_8_exits_2_and_names_the_file(self) -> None:
        folder = self.repo(None, description())
        (folder / check_api_page.PAGE).write_bytes(b"# API\n\xff\xfe not UTF-8\n")
        status, lines = check_api_page.run(folder)
        self.assertEqual(status, 2)
        self.assertTrue(lines[0].startswith("docs/api.md: the check cannot read the page"), lines[0])

    def test_a_description_that_is_not_json_exits_2(self) -> None:
        status, lines = check_api_page.run(self.repo(page(GOOD_ROWS), "{not json"))
        self.assertEqual(status, 2)
        self.assertIn("cannot read the description", lines[0])

    def test_a_permission_without_a_word_exits_2(self) -> None:
        document = {"paths": {"/api/v1/examples/odd": {"get": {"operationId": "odd", "security": [{"other": []}]}}}}
        status, lines = check_api_page.run(self.repo(page(GOOD_ROWS), document))
        self.assertEqual(status, 2)
        self.assertIn("odd", lines[0])


class RepositoryTest(unittest.TestCase):
    def test_the_real_page_matches_the_real_description(self) -> None:
        status, lines = check_api_page.run(REPO)
        self.assertEqual(status, 0, "\n".join(lines))


if __name__ == "__main__":
    unittest.main()
