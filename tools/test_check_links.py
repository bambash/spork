"""Tests of tools/check_links.py.

Run from the repository root: python3 -m unittest discover -s tools -p test_check_links.py
"""

from __future__ import annotations

import io
import os
import sys
import tempfile
import unittest
from contextlib import redirect_stdout
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import check_links  # noqa: E402


class SlugTest(unittest.TestCase):
    def test_follows_the_rule_of_github(self) -> None:
        cases = {
            "The port is in use": "the-port-is-in-use",
            "Spork does not start": "spork-does-not-start",
            "`spork serve --demo`": "spork-serve---demo",
            "Doctor, and its grade!": "doctor-and-its-grade",
            "Go on Linux (CI)": "go-on-linux-ci",
            "[Models](models.md) and folders": "models-and-folders",
        }
        for heading, want in cases.items():
            with self.subTest(heading=heading):
                self.assertEqual(check_links.slug(heading), want)


class CheckTest(unittest.TestCase):
    def setUp(self) -> None:
        self.dir = tempfile.TemporaryDirectory()
        self.addCleanup(self.dir.cleanup)
        self.root = self.dir.name

    def write(self, name: str, text: str) -> str:
        path = os.path.join(self.root, name)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w", encoding="utf-8") as f:
            f.write(text)
        return path

    def problems(self, path: str) -> list[str]:
        return check_links.check(path, {})

    def test_accepts_links_that_resolve(self) -> None:
        self.write("guide/models.md", "# Models\n\n## The catalog\n\n## Notes\n\n## Notes\n")
        self.write("guide/image.png", "invented")
        page = self.write(
            "guide/index.md",
            "# Index\n\n## Start here\n\n"
            "[a](models.md) [b](models.md#the-catalog) [c](models.md#notes-1)\n"
            "[d](#start-here) ![e](image.png) [f](../guide/) [g](https://example.invalid/x#y)\n"
            "[h](mailto:someone@example.invalid) <a id=\"kept\"></a> [i](#kept)\n"
            "[ref]: models.md#notes\n",
        )
        self.assertEqual(self.problems(page), [])

    def test_names_a_missing_file_and_a_missing_anchor(self) -> None:
        self.write("models.md", "# Models\n")
        page = self.write("index.md", "# Index\n\n[a](gone.md) [b](models.md#gone) [c](#nowhere)\n")
        got = self.problems(page)
        self.assertEqual(len(got), 3)
        self.assertIn("gone.md: no such file or folder", got[0])
        self.assertIn("models.md#gone: no such anchor", got[1])
        self.assertIn("#nowhere: no such anchor", got[2])
        self.assertTrue(all(":3: " in p for p in got))

    def test_skips_code(self) -> None:
        page = self.write("index.md", "# Index\n\n`[a](gone.md)`\n\n```\n[b](gone.md)\n```\n")
        self.assertEqual(self.problems(page), [])

    def test_main_fails_on_a_broken_link(self) -> None:
        good = self.write("good.md", "# Good\n\n[a](#good)\n")
        bad = self.write("bad.md", "# Bad\n\n[a](gone.md)\n")
        with redirect_stdout(io.StringIO()):
            self.assertEqual(check_links.main([good]), 0)
            self.assertEqual(check_links.main([good, bad]), 1)


if __name__ == "__main__":
    unittest.main()
