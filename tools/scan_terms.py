#!/usr/bin/env python3
"""Fails when a tracked file of the repository holds a private term.

The terms come from the environment variable PRIVATE_TERMS, one per line.
Blank lines are ignored and case does not matter. A term matches as a whole
word: an ASCII letter may not stand directly before a term that begins with
a letter, or directly after a term that ends with one. Digits, underscores,
hyphens, dots, slashes and spaces do not stop a match. The script never prints a term. A hit names the file, the line and
the number of the term in the list.
When the path itself holds a term, the hit does not name the path: run the
scan on your machine to see it.

Usage:

  python3 tools/scan_terms.py [--require-terms]

The script reads the files that `git ls-files` lists, and their paths. It
reads only the path of a file that holds a NUL byte.

Exit status: 0 when no file holds a term, 1 when a file holds one, 2 when
--require-terms is set and PRIVATE_TERMS is empty, or when git cannot list
the files.
"""

from __future__ import annotations

import argparse
import os
import re
import string
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
ENV = "PRIVATE_TERMS"
HIDDEN_PATH = "a file whose path holds a private term"
ASCII_LETTERS = frozenset(string.ascii_letters)


def read_terms(text: str | None) -> list[str]:
    """Returns the terms of the list in lower case, without blank lines."""
    return [line.strip().lower() for line in (text or "").splitlines() if line.strip()]


def term_pattern(term: str) -> re.Pattern[str]:
    """Returns the pattern that matches the term in lower case text.

    An ASCII letter may not stand before the term when the term starts with a
    letter, and may not stand after it when the term ends with a letter. A term
    that starts or ends with another character has no condition on that side.
    The same rule is in site/check.mjs, in termPattern. Keep the two in step.
    """
    before = "(?<![A-Za-z])" if term[:1] in ASCII_LETTERS else ""
    after = "(?![A-Za-z])" if term[-1:] in ASCII_LETTERS else ""
    return re.compile(before + re.escape(term) + after)


def scan(path: str, data: bytes, terms: list[str]) -> list[str]:
    """Returns one problem for each term in the path and for each line that holds a term.

    A term matches under the rule of term_pattern.
    """
    problems = []
    patterns = [term_pattern(term) for term in terms]
    lowered_path = path.lower()
    path_terms = [
        number for number, pattern in enumerate(patterns, start=1) if pattern.search(lowered_path)
    ]
    where = HIDDEN_PATH if path_terms else path
    for number in path_terms:
        problems.append(f"{where}: the path holds term number {number}")
    if b"\0" in data:
        return problems
    text = data.decode("utf-8", errors="replace").lower()
    for line_number, line in enumerate(text.splitlines(), start=1):
        for number, pattern in enumerate(patterns, start=1):
            if pattern.search(line):
                problems.append(f"{where}:{line_number}: holds term number {number}")
    return problems


def tracked_files(root: Path) -> list[str]:
    """Returns the paths that git tracks under root, relative to it."""
    out = subprocess.run(
        ["git", "ls-files", "-z"], cwd=root, check=True, capture_output=True
    ).stdout
    return [path for path in out.decode("utf-8").split("\0") if path]


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(
        description="Fails when a tracked file holds a private term."
    )
    parser.add_argument(
        "--require-terms", action="store_true", help=f"fail when {ENV} is empty"
    )
    args = parser.parse_args(argv)

    terms = read_terms(os.environ.get(ENV))
    if not terms:
        if args.require_terms:
            print(f"{ENV} is empty, so the scan cannot run.", file=sys.stderr)
            return 2
        print(f"Note: {ENV} is empty, so the scan did not run.")
        return 0
    try:
        paths = tracked_files(ROOT)
    except (OSError, subprocess.CalledProcessError) as err:
        print(f"list the tracked files: {err}", file=sys.stderr)
        return 2
    problems = []
    for path in paths:
        file = ROOT / path
        # A tracked file that is deleted in the working tree has nothing to read.
        if not file.is_file():
            continue
        problems.extend(scan(path, file.read_bytes(), terms))
    for problem in problems:
        print(problem, file=sys.stderr)
    if problems:
        print(f"The scan found {len(problems)} private terms.", file=sys.stderr)
        return 1
    print(f"The scan read {len(paths)} files and found no private term.")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
