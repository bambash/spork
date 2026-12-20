#!/usr/bin/env python3
"""Fails when a Markdown file has a relative link that does not resolve.

A link resolves when the file or folder that it names exists, relative to the
folder of the Markdown file. A link with an anchor (#name) to a Markdown file
also needs a heading, or an HTML id or name, that gives that anchor. Anchors
follow the rule of GitHub: the heading text in lower case, without
punctuation, with a dash for each space, and -1, -2 and so on for a repeated
heading.

The script makes no network request. It skips every link with a scheme, such
as https: or mailto:, and every link in a code block or a code span.

Usage:

  python3 tools/check_links.py FILE...

Exit status: 0 when every link resolves, 1 when a link does not.
"""

from __future__ import annotations

import os
import re
import sys
import urllib.parse

FENCE = re.compile(r"^\s*(```|~~~)")
CODE_SPAN = re.compile(r"`+[^`]*`+")
LINK = re.compile(
    r"!?\[(?:[^\[\]]|\[[^\[\]]*\])*\]\(\s*<?([^)\s>]+)>?(?:\s+\"[^\"]*\")?\s*\)"
)
REFERENCE = re.compile(r"^\s{0,3}\[[^\]]+\]:\s*<?(\S+?)>?(?:\s+.*)?$")
HEADING = re.compile(r"^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$")
HTML_ID = re.compile(r"<[^>]+\s(?:id|name)=\"([^\"]+)\"")
SCHEME = re.compile(r"^[a-zA-Z][a-zA-Z0-9+.-]*:")


def slug(heading: str) -> str:
    """Returns the anchor that GitHub gives a heading with this text."""
    text = CODE_SPAN.sub(lambda m: m.group(0).strip("`"), heading)
    text = re.sub(r"!?\[([^\]]*)\]\([^)]*\)", r"\1", text)
    text = re.sub(r"<[^>]+>", "", text)
    text = re.sub(r"[^\w\- ]", "", text.strip().lower())
    return text.replace(" ", "-")


def lines_outside_code(path: str):
    """Yields the number and the text of each line outside a code block."""
    with open(path, encoding="utf-8") as f:
        fenced = False
        for number, line in enumerate(f, 1):
            if FENCE.match(line):
                fenced = not fenced
                continue
            if not fenced:
                yield number, line.rstrip("\n")


def anchors_of(path: str) -> set[str]:
    """Returns every anchor that a Markdown file gives."""
    found: set[str] = set()
    counts: dict[str, int] = {}
    for _, line in lines_outside_code(path):
        for m in HTML_ID.finditer(line):
            found.add(m.group(1))
        h = HEADING.match(line)
        if h:
            base = slug(h.group(2))
            n = counts.get(base, 0)
            counts[base] = n + 1
            found.add(base if n == 0 else f"{base}-{n}")
    return found


def check(path: str, anchors: dict[str, set[str]]) -> list[str]:
    """Returns a line for each link of the file that does not resolve.

    anchors caches the anchors of each Markdown file that a link names.
    """
    problems = []
    for number, line in lines_outside_code(path):
        text = CODE_SPAN.sub("", line)
        targets = [m.group(1) for m in LINK.finditer(text)]
        ref = REFERENCE.match(text)
        if ref:
            targets.append(ref.group(1))
        for target in targets:
            if SCHEME.match(target) or target.startswith("//"):
                continue
            file_part, _, anchor = target.partition("#")
            file_part = urllib.parse.unquote(file_part.split("?", 1)[0])
            dest = path
            if file_part:
                dest = os.path.normpath(os.path.join(os.path.dirname(path), file_part))
            if not os.path.exists(dest):
                problems.append(f"{path}:{number}: {target}: no such file or folder")
                continue
            if not anchor or not dest.endswith(".md"):
                continue
            if dest not in anchors:
                anchors[dest] = anchors_of(dest)
            if urllib.parse.unquote(anchor) not in anchors[dest]:
                problems.append(f"{path}:{number}: {target}: no such anchor")
    return problems


def main(paths: list[str]) -> int:
    anchors: dict[str, set[str]] = {}
    problems = [p for path in paths for p in check(path, anchors)]
    for p in problems:
        print(p)
    print(f"Checked the links of {len(paths)} Markdown files: {len(problems)} do not resolve.")
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
