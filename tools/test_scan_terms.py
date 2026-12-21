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
WORD_TERMS = ["zorb", "zorb.example"]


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

    def test_a_term_inside_a_longer_word_is_no_hit(self) -> None:
        for line in (b"absorbzorbing\n", b"prezorb\n", b"zorbXexample\n"):
            self.assertEqual(scan_terms.scan("notes.txt", line, WORD_TERMS), [], line)

    def test_a_term_next_to_punctuation_or_at_the_line_ends_is_a_hit(self) -> None:
        for line in (b"zorb.\n", b"(zorb)\n", b"zorb\n", b"the zorb\n", b"zorb at the start\n"):
            self.assertEqual(
                scan_terms.scan("notes.txt", line, WORD_TERMS),
                ["notes.txt:1: holds term number 1"],
                line,
            )

    def test_a_term_with_a_dot_matches_literally(self) -> None:
        # The short term also matches here, because a full stop follows it.
        self.assertEqual(
            scan_terms.scan("notes.txt", b"see zorb.example\n", WORD_TERMS),
            [
                "notes.txt:1: holds term number 1",
                "notes.txt:1: holds term number 2",
            ],
        )
        self.assertEqual(
            scan_terms.scan("notes.txt", b"see zorb.example.\n", ["zorb.example"]),
            ["notes.txt:1: holds term number 1"],
        )
        self.assertEqual(scan_terms.scan("notes.txt", b"zorbXexample\n", WORD_TERMS), [])

    def test_matching_ignores_case(self) -> None:
        self.assertEqual(
            scan_terms.scan("notes.txt", b"ZORB here\n", WORD_TERMS),
            ["notes.txt:1: holds term number 1"],
        )

    def test_a_path_matches_as_a_whole_word(self) -> None:
        self.assertEqual(
            scan_terms.scan("a/zorb/b.txt", b"ok\n", WORD_TERMS),
            [f"{scan_terms.HIDDEN_PATH}: the path holds term number 1"],
        )
        self.assertEqual(scan_terms.scan("a/zorbs/b.txt", b"ok\n", WORD_TERMS), [])


class TermRuleTest(unittest.TestCase):
    """The rule of term_pattern. The same rule is tested in site/test/terms.test.mjs."""

    def hits(self, term: str, line: str) -> list[str]:
        return scan_terms.scan("notes.txt", line.encode(), [term])

    def test_passes_a_term_inside_a_longer_word(self) -> None:
        for line in ("barn", "crowbar", "crowBar"):
            with self.subTest(line=line):
                # Case does not matter, so crowBar is lower-cased to crowbar first and passes.
                self.assertEqual(self.hits("bar", line), [])

    def test_fails_a_term_as_a_word_in_any_case_or_next_to_a_boundary(self) -> None:
        for line in ("bar", "BAR", "bar2", "2bar", "bar_backup", "my_bar", "bar-code", "the bar.", "x/bar/y"):
            with self.subTest(line=line):
                self.assertEqual(self.hits("bar", line), ["notes.txt:1: holds term number 1"])

    def test_a_term_that_starts_with_a_dot_has_no_condition_before_it(self) -> None:
        self.assertEqual(self.hits(".bar", "foo.bar"), ["notes.txt:1: holds term number 1"])
        self.assertEqual(self.hits(".bar", "foo.barn"), [])

    def test_a_term_that_ends_with_a_hyphen_has_no_condition_after_it(self) -> None:
        self.assertEqual(self.hits("bar-", "bar-x"), ["notes.txt:1: holds term number 1"])
        self.assertEqual(self.hits("bar-", "crowbar-x"), [])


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
