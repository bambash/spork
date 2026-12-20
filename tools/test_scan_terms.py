"""Tests of tools/scan_terms.py.

Run from the repository root: python3 -m unittest discover -s tools -p test_scan_terms.py
"""

from __future__ import annotations

import io
import os
import sys
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))

import scan_terms  # noqa: E402

TERMS = ["pantry-door", "larder.example"]


class ReadTermsTest(unittest.TestCase):
    def test_strips_lowers_and_drops_blank_lines(self) -> None:
        self.assertEqual(
            scan_terms.read_terms("  Pantry-Door \n\n\tLarder.Example\n"), TERMS
        )

    def test_empty_and_missing(self) -> None:
        self.assertEqual(scan_terms.read_terms(""), [])
        self.assertEqual(scan_terms.read_terms(None), [])


class ScanTest(unittest.TestCase):
    def test_finds_a_term_in_any_case_with_its_line(self) -> None:
        data = b"first line\nsee PANTRY-DOOR here\nlast line\n"
        self.assertEqual(
            scan_terms.scan("docs/note.md", data, TERMS),
            ["docs/note.md:2: holds term number 1"],
        )

    def test_never_prints_a_term(self) -> None:
        data = b"pantry-door and larder.example\n"
        for problem in scan_terms.scan("notes.txt", data, TERMS):
            for term in TERMS:
                self.assertNotIn(term, problem.lower())

    def test_hides_a_path_that_holds_a_term(self) -> None:
        problems = scan_terms.scan("cmd/pantry-door/main.go", b"pantry-door\n", TERMS)
        self.assertEqual(
            problems,
            [
                f"{scan_terms.HIDDEN_PATH}: the path holds term number 1",
                f"{scan_terms.HIDDEN_PATH}:1: holds term number 1",
            ],
        )

    def test_reads_only_the_path_of_a_binary_file(self) -> None:
        self.assertEqual(scan_terms.scan("image.png", b"\0pantry-door", TERMS), [])

    def test_a_clean_file_has_no_problem(self) -> None:
        self.assertEqual(scan_terms.scan("main.go", b"package main\n", TERMS), [])


class MainTest(unittest.TestCase):
    def run_main(self, env: dict[str, str], argv: list[str]) -> int:
        with mock.patch.dict(os.environ, env, clear=False), redirect_stdout(
            io.StringIO()
        ), redirect_stderr(io.StringIO()):
            return scan_terms.main(argv)

    def test_empty_list_passes_without_the_flag(self) -> None:
        self.assertEqual(self.run_main({scan_terms.ENV: ""}, []), 0)

    def test_empty_list_fails_with_the_flag(self) -> None:
        self.assertEqual(self.run_main({scan_terms.ENV: ""}, ["--require-terms"]), 2)


if __name__ == "__main__":
    unittest.main()
