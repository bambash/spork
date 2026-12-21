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
        return check_links.check(path, {}, self.root)

    def test_a_link_that_leaves_the_repository_does_not_resolve(self) -> None:
        self.write("x.md", "# X\n")
        top = self.write("index.md", "# Index\n\n[a](/../x.md) [b](../x.md) [c](../../x)\n")
        nested = self.write("guide/page.md", "# Page\n\n[d](../../x.md)\n")
        got = self.problems(top) + self.problems(nested)
        self.assertEqual(len(got), 4, got)
        self.assertTrue(all("leaves the repository" in p for p in got), got)
        self.assertIn("/../x.md: leaves the repository", got[0])

    def test_a_dot_dot_link_that_stays_inside_resolves(self) -> None:
        self.write("guide/models.md", "# Models\n")
        page = self.write("guide/deep/index.md", "# Index\n\n[a](../models.md) [b](../../index.md)\n")
        self.write("index.md", "# Root\n")
        self.assertEqual(self.problems(page), [])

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

    def test_a_link_from_the_root_names_a_path_from_the_root(self) -> None:
        self.write("docs/models.md", "# Models\n\n## The catalog\n")
        page = self.write(
            "guide/index.md",
            "# Index\n\n[a](/docs/models.md#the-catalog) [b](/docs/) [c](/docs/gone.md) [d](/docs/models.md#gone)\n",
        )
        got = check_links.check(page, {}, self.root)
        self.assertEqual(len(got), 2, got)
        self.assertIn("/docs/gone.md: no such file or folder", got[0])
        self.assertIn("/docs/models.md#gone: no such anchor", got[1])

    def test_skips_an_indented_code_block_but_not_an_indented_list_line(self) -> None:
        page = self.write(
            "index.md",
            "# Index\n\nRun this:\n\n    [a](gone-a.md)\n\n"
            "- An item.\n\n    [b](gone-b.md)\n\nText.\n\n\t[c](gone-c.md)\n",
        )
        got = self.problems(page)
        self.assertEqual(len(got), 1, got)
        self.assertIn("gone-b.md", got[0])

    def test_a_fence_closes_only_with_its_own_character(self) -> None:
        page = self.write(
            "index.md",
            "# Index\n\n~~~\n```\n[a](gone-a.md)\n~~~\n[b](gone-b.md)\n\n"
            "````\n```\n[c](gone-c.md)\n````\n[d](gone-d.md)\n",
        )
        got = self.problems(page)
        self.assertEqual(len(got), 2, got)
        self.assertIn("gone-b.md", got[0])
        self.assertIn("gone-d.md", got[1])

    def test_main_fails_on_a_broken_link(self) -> None:
        # main reads the files of the folder that it runs in, as CI does.
        cwd = os.getcwd()
        os.chdir(self.root)
        self.addCleanup(os.chdir, cwd)
        good = self.write("good.md", "# Good\n\n[a](#good)\n")
        bad = self.write("bad.md", "# Bad\n\n[a](gone.md)\n")
        with redirect_stdout(io.StringIO()):
            self.assertEqual(check_links.main([good]), 0)
            self.assertEqual(check_links.main([good, bad]), 1)


if __name__ == "__main__":
    unittest.main()
