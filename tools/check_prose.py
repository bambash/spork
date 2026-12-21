#!/usr/bin/env python3
"""Fails when a README or a user document breaks a prose rule that a program can test.

The rules and their limits are in tools/prose-rules.json. docs/prose.md says what
they are. The script checks the README and the user documents: the troubleshooting
page, the security model, the API page, the device list, and every Markdown file
under docs/guide/. It reads only the files that git tracks.

The script checks these rules:

- A banned phrase, as a whole phrase, without case. A banned pattern is searched
  in each sentence.
- The em dash, when the rules do not allow it.
- At most max_sentences sentences in a paragraph or a list item.
- Sentence case in a heading, with the names of heading_names allowed.

Text in a code block, an indented code block, a code span, a URL, or an HTML
comment is never tested.

Usage:

  python3 tools/check_prose.py

Exit status: 0 when every file passes, 1 when a file breaks a rule.
"""

from __future__ import annotations

import json
import re
import subprocess
import sys
from dataclasses import dataclass, field
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent
RULES = REPO / "tools" / "prose-rules.json"
PAGES = [
    "README.md",
    "docs/troubleshooting.md",
    "docs/security.md",
    "docs/api.md",
    "docs/devices.md",
    "docs/guide/*.md",
]

# A code span becomes this private-use character. It counts as a word, and as
# a back quote for the sentence boundary.
CODE = "\ue000"
# A link becomes its text after this private-use character, so a link can start
# a sentence. The banned phrases and the headings are read without it.
LINK_START = "\ue001"
EM_DASH = "\u2014"

FENCE = re.compile(r"^\s*(`{3,}|~{3,})")
LIST = re.compile(r"^(\s*)([-*+]|\d+[.)])\s+(.*)$")
HEADING = re.compile(r"^\s{0,3}#{1,6}\s+(.*?)\s*#*\s*$")
CODE_SPAN = re.compile(r"(`+)(.+?)\1")
LINK = re.compile(r"!?\[([^\]]*)\]\([^)]*\)")
AUTOLINK = re.compile(r"<[^<>\s]+(?:@|:)[^<>\s]+>")
BARE_URL = re.compile(r"[A-Za-z][A-Za-z0-9+.-]*://\S+")
TAG = re.compile(r"</?[A-Za-z][^<>]*>")
ABBREVIATION = re.compile(r"\b(e\.g|i\.e|etc)\.", re.IGNORECASE)
# An acronym of two or more capitals with a plural s, such as GPUs or APIs.
PLURAL_ACRONYM = re.compile(r"[A-Z][A-Z0-9]*[A-Z]s")
BOUNDARY = re.compile(r"(?<=[.?!])\s+(?=[A-Z0-9\[*" + CODE + LINK_START + r"])")


@dataclass
class Block:
    """A paragraph, a list item, a heading or a table row, outside code.

    lines holds the line number and the visible text of each line of the block.
    """

    kind: str
    line: int
    lines: list[tuple[int, str]] = field(default_factory=list)

    @property
    def text(self) -> str:
        """Returns the visible text of the block on one line."""
        return " ".join(text for _, text in self.lines if text).strip()


def clean(text: str) -> str:
    """Returns the visible text of a line: no code, no link target, no URL, no tag."""
    text = CODE_SPAN.sub(CODE, text)
    text = LINK.sub(LINK_START + r"\1", text)
    text = AUTOLINK.sub(" ", text)
    text = BARE_URL.sub(" ", text)
    text = TAG.sub(" ", text)
    return text.replace("\u2019", "'")


def parse(text: str) -> list[Block]:
    """Returns the blocks of a Markdown text that hold visible words."""
    blocks: list[Block] = []
    current: Block | None = None
    in_comment = False
    fence: tuple[str, int] | None = None
    in_list = False
    prev_blank = True

    for number, raw in enumerate(text.splitlines(), 1):
        if fence is not None:
            stripped = raw.strip()
            if stripped and set(stripped) == {fence[0]} and len(stripped) >= fence[1]:
                fence = None
            continue
        line = raw
        if in_comment:
            end = line.find("-->")
            if end < 0:
                continue
            line = line[end + 3 :]
            in_comment = False
        while "<!--" in line:
            start = line.find("<!--")
            end = line.find("-->", start + 4)
            if end < 0:
                line = line[:start]
                in_comment = True
                break
            line = line[:start] + line[end + 3 :]

        fenced = FENCE.match(line)
        if fenced:
            fence = (fenced.group(1)[0], len(fenced.group(1)))
            current = None
            prev_blank = False
            continue

        body = line
        quoted = False
        while body.lstrip().startswith(">"):
            body = body.lstrip()[1:]
            body = body[1:] if body.startswith(" ") else body
            quoted = True
        if not body.strip():
            current = None
            prev_blank = True
            continue

        indent = len(body) - len(body.lstrip(" "))
        if not quoted and indent >= 4 and current is None and not in_list:
            prev_blank = False
            continue

        number_text = clean(body.strip())
        if body.lstrip().startswith("|"):
            blocks.append(Block("table", number, [(number, number_text)]))
            current = None
            prev_blank = False
            continue

        heading = HEADING.match(body)
        if heading:
            blocks.append(Block("heading", number, [(number, clean(heading.group(1)))]))
            current = None
            in_list = in_list and indent > 0
            prev_blank = False
            continue

        item = LIST.match(body)
        if item:
            in_list = True
            current = Block("item", number, [(number, clean(item.group(3)))])
            blocks.append(current)
            prev_blank = False
            continue

        if current is None:
            if indent == 0 and prev_blank:
                in_list = False
            current = Block("paragraph", number, [])
            blocks.append(current)
        current.lines.append((number, clean(body.strip())))
        prev_blank = False
    return blocks


def sentences(text: str) -> list[str]:
    """Returns the sentences of a visible text.

    A sentence ends at a period, a question mark or an exclamation mark that
    is followed by a space and an upper-case letter, a digit, a code span, a
    link bracket or a bold mark. The periods of e.g., i.e. and etc. do not end
    a sentence.
    """
    protected = ABBREVIATION.sub(lambda m: m.group(1) + "\u0001", text)
    parts = BOUNDARY.split(protected)
    return [part.replace("\u0001", ".").strip() for part in parts if part.strip()]


def phrase_pattern(phrase: str) -> re.Pattern[str]:
    """Returns a pattern for a whole phrase: no letter on either side, no case."""
    words = r"\s+".join(re.escape(word) for word in phrase.split())
    return re.compile(r"(?<![A-Za-z])" + words + r"(?![A-Za-z])", re.IGNORECASE)


def core(token: str) -> str:
    """Returns the word of a token without its punctuation at either end."""
    return re.sub(r"^[^A-Za-z" + CODE + r"]+|[^A-Za-z" + CODE + r"]+$", "", token)


def name_positions(tokens: list[str], names: list[str]) -> set[int]:
    """Returns the positions of the tokens that a name of heading_names covers."""
    found: set[int] = set()
    cores = [core(token) for token in tokens]
    for name in names:
        words = name.split()
        for start in range(len(cores) - len(words) + 1):
            if cores[start : start + len(words)] == words:
                found.update(range(start, start + len(words)))
    return found


def heading_problems(text: str, names: list[str]) -> list[str]:
    """Returns a problem for each word of a heading that breaks sentence case."""
    tokens = text.split()
    marked = name_positions(tokens, names)
    problems: list[str] = []
    seen_word = False
    for index, token in enumerate(tokens):
        if CODE in token:
            seen_word = True
            continue
        word = core(token)
        if not any(ch.isalpha() for ch in word):
            continue
        if not seen_word:
            seen_word = True
            if not word[0].isupper():
                problems.append("the first word of a heading starts with an upper-case letter")
            continue
        if index in marked:
            continue
        if index > 0 and tokens[index - 1].endswith(":"):
            continue
        letters = sum(ch.isalpha() for ch in word)
        if word.isupper() and letters >= 2:
            continue
        if PLURAL_ACRONYM.fullmatch(word):
            continue
        if word == word.lower():
            continue
        problems.append(f'the word "{word}" must be lower case in a heading')
    return problems


def verbatim_texts(rules: dict, root: Path = REPO) -> set[str]:
    """Returns the collapsed text of each file that the verbatim_files rule names.

    A paragraph with one of these texts is skipped by the sentence limit only.
    """
    texts = set()
    for name in rules.get("verbatim_files", []):
        text = (root / name).read_text(encoding="utf-8")
        texts.add(" ".join(clean(text).replace(LINK_START, "").split()))
    return texts


def check_text(path: str, text: str, rules: dict, root: Path = REPO) -> list[str]:
    """Returns a line for each problem of a Markdown text. The rules come from prose-rules.json.

    root is the folder that the verbatim_files rule names its files in.
    """
    problems: list[str] = []
    verbatim = verbatim_texts(rules, root)
    phrases = [(phrase, phrase_pattern(phrase)) for phrase in rules["banned_phrases"]]
    patterns = [(source, re.compile(source, re.IGNORECASE)) for source in rules["banned_patterns"]]
    limit = rules["max_sentences"]
    names = rules["heading_names"]

    for block in parse(text):
        if not rules["em_dash"]:
            for number, line in block.lines:
                if EM_DASH in line:
                    problems.append(f"{path}:{number}: an em dash; use a period, a comma, or a colon")
        marked = block.text
        visible = marked.replace(LINK_START, "")
        for phrase, pattern in phrases:
            if pattern.search(visible):
                problems.append(f'{path}:{block.line}: the banned phrase "{phrase}"')
        if block.kind in ("paragraph", "item"):
            split = [sentence.replace(LINK_START, "") for sentence in sentences(marked)]
            for sentence in split:
                for source, pattern in patterns:
                    if pattern.search(sentence):
                        problems.append(f"{path}:{block.line}: the banned pattern {source}")
            count = len(split)
            copied = " ".join(visible.split()) in verbatim and block.kind == "paragraph"
            if count > limit and not copied:
                what = "a list item" if block.kind == "item" else "a paragraph"
                problems.append(f"{path}:{block.line}: {what} has {count} sentences; the limit is {limit}")
        if block.kind == "heading":
            for problem in heading_problems(visible, names):
                problems.append(f"{path}:{block.line}: {problem}")
    return problems


def load_rules(path: Path = RULES) -> dict:
    """Returns the rules in tools/prose-rules.json."""
    with open(path, encoding="utf-8") as f:
        return json.load(f)


def page_files(repo: Path = REPO) -> list[str]:
    """Returns the tracked files that the check reads, relative to the repository."""
    result = subprocess.run(
        ["git", "ls-files", "-z", "--", *PAGES],
        cwd=repo,
        capture_output=True,
        check=True,
    )
    return sorted(name for name in result.stdout.decode("utf-8").split("\0") if name)


def page_problems(repo: Path = REPO) -> tuple[list[str], list[str]]:
    """Returns the pages that the check reads and the problems of the page list.

    A single-file entry of PAGES with no tracked file is a problem, so a renamed
    page cannot leave the check unseen. Zero pages is a problem too.
    """
    files = page_files(repo)
    tracked = set(files)
    problems = []
    for entry in PAGES:
        if any(mark in entry for mark in "*?["):
            continue
        if entry not in tracked:
            problems.append(f"{entry}: no tracked file for this entry of the page list")
    if not files:
        problems.append("no tracked page: the check would read nothing")
    return files, problems


def run(repo: Path = REPO) -> int:
    """Checks the pages of repo, prints the problems, and returns the exit status."""
    rules = load_rules(repo / "tools" / "prose-rules.json")
    files, problems = page_problems(repo)
    for name in files:
        text = (repo / name).read_text(encoding="utf-8")
        problems.extend(check_text(name, text, rules, repo))
    for problem in problems:
        print(problem)
    if problems:
        return 1
    print(f"Checked the prose of {len(files)} files: no problems.")
    return 0


def main() -> int:
    return run()


if __name__ == "__main__":
    sys.exit(main())
