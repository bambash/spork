#!/usr/bin/env python3
"""Writes and checks the licence notices of Spork.

The script lists the third-party components that end up in the Spork program
(Go modules) and in its workbench (npm packages and fonts). It checks each
licence against tools/allowed-licences.txt, and each licence file against the
licence templates in this script, and writes these files:

  NOTICE                                      the notices, as plain text
  web/src/pages/about/notices.go.gen.json     the Go modules, for the About page
  web/src/pages/about/notices.web.gen.json    the npm packages, for the About page
  web/src/pages/about/notices.spork.gen.json  the licence of Spork and the statement
  README.md                                   the statement, between its markers

A licence file passes only when its whole text is the text of an allowed
licence, a sequence of them that tools/allowed-licences.txt lists, or a text
that tools/allowed-licences.txt lists by its digest. Copyright lines, case,
line breaks, list markers and separator rules may differ. Any other text,
such as an added clause, fails the check.

It reads only local files: web/package-lock.json, web/node_modules, the Go
module cache and GOROOT. It makes no network request.

Usage:

  python3 tools/notices.py {web,go,all} [--check]

"web" collects the npm packages, "go" the Go modules, "all" both. A part that
is not collected comes from its committed JSON file. With --check the script
writes nothing and fails when a file is stale. "web" needs "npm ci" in web
first. "go" needs the modules in the module cache ("go mod download").

Exit status: 0 when all is well, 1 when a licence is not allowed or a file is
stale, 2 when an input is missing.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import subprocess
import sys
import textwrap
from collections.abc import Container
from dataclasses import dataclass, field
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
ALLOWED = ROOT / "tools" / "allowed-licences.txt"
STATEMENT = ROOT / "docs" / "non-affiliation.txt"
LICENSE = ROOT / "LICENSE"
NOTICE = ROOT / "NOTICE"
README = ROOT / "README.md"
WEB = ROOT / "web"
ABOUT = WEB / "src" / "pages" / "about"
GO_JSON = ABOUT / "notices.go.gen.json"
WEB_JSON = ABOUT / "notices.web.gen.json"
SPORK_JSON = ABOUT / "notices.spork.gen.json"

START = "<!-- non-affiliation:start -->"
END = "<!-- non-affiliation:end -->"
BANNER = "=" * 80
RULE = "-" * 80
GO_STD = "Go standard library"
NO_TEXT = "The package ships no licence file. Its licence asks for no notice."
ALLOW_HINT = (
    "A licence file must hold the whole text of an allowed licence and nothing "
    "more. Review the terms of a new licence or of a changed text before you "
    "add it to tools/allowed-licences.txt, or remove the component."
)

# The template prints one line per package that belongs to a module other than
# Spork itself. Packages of the standard library print an empty line.
GO_FORMAT = "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}"

NOTICE_FILE = re.compile(r"^notices?([.\-_].*)?$", re.IGNORECASE)
LICENCE_FILE = re.compile(r"^(licen[cs]e|copying)([.\-_].*)?$", re.IGNORECASE)
# Files that can hold terms or notices but that the check does not read. The
# script names them, and a person reads them.
UNREAD_FILE = re.compile(r"^(patents|copyrights?)([.\-_].*)?$", re.IGNORECASE)
# The one licence whose NOTICE file a component may ship.
NOTICE_LICENCE = "Apache-2.0"

# A copyright line names a year or carries a copyright sign, or says only "All
# rights reserved". A line that only starts with the word, such as "copyright
# notice, this list of conditions", is licence text and stays.
COPYRIGHT_LINE = re.compile(
    r"^\s*(?:copyright\s+(?:(?:\(c\)|\u00a9)\s*)?(?:\d{4}|\[yyyy\])"
    r"|copyright\s*(?:\(c\)|\u00a9)"
    r"|(?:\(c\)|\u00a9)\s*\d{4}"
    r"|all\s+rights\s+reserved\.?\s*$)",
    re.IGNORECASE,
)
# Words that state a term. A copyright line or a variable part that holds one
# is not dropped, so a term cannot hide in it. "no" is not here: it is too
# common in a holder's name, such as a company called "No Limit", and a name
# field would then fail for no term.
TERM_WORDS = re.compile(
    r"\b(?:shall|must|may|not|except|unless|only|permission|permitted|licen[cs]e[ds]?"
    r"|commercial|prohibit\w*|restrict\w*|condition\w*|terms?"
    r"|forbid\w*|ban|banned|resal\w*|resell\w*|sell\w*|sold|cannot|never|without)\b",
    re.IGNORECASE,
)
# A copyright line longer than this is kept, so a long rider cannot hide in one.
# Real copyright lines list several holders and their font file names, so 200
# was too short; the longest real line of the current dependencies is 306.
COPYRIGHT_LINE_LIMIT = 400
# List markers and separator rules carry no term, and copies of a licence
# differ in them.
LIST_MARKER = re.compile(r"^\s*(?:[*\-\u2022]|\d+\.|\([a-z0-9]\))\s+", re.IGNORECASE)
SEPARATOR = re.compile(r"[-=_*~]{3,}")
TEMPLATE_MARKUP = re.compile(r"\{\{|\}\}|<<name>>|<<url>>")
# A name field holds a holder, an organisation or a font name: 1 to 60 characters
# from letters, digits, the space and , & ' ( ) @ < > / . - only. Letters are
# ASCII, because the text is case-folded before the match. Any other character,
# such as ; : ! or ?, is a sentence mark, and a name field must not hold one.
NAME_FIELD = r"([a-z0-9 ,&'()@<>/.\-]{1,60})"
# An address field is one run of 1 to 100 characters with no white space.
URL_FIELD = r"(\S{1,100})"
DIGEST = re.compile(r"[0-9a-f]{64}")
CHARACTERS = (
    ("\u201c", '"'),
    ("\u201d", '"'),
    ("\u2018", "'"),
    ("\u2019", "'"),
    ("\u2013", "-"),
    ("\u2014", "-"),
    ("https://", "http://"),
)


class InputError(Exception):
    """An input of the script is missing or cannot be read."""


@dataclass(frozen=True)
class Policy:
    """What a third-party component may carry, from tools/allowed-licences.txt.

    licences holds the allowed SPDX identifiers. templates holds the pattern
    of each of them. sequences holds the orders in which one file may hold
    several licence texts. exact maps the digest of a reviewed text to its
    identifier and reason. no_text maps an npm package that may ship without a
    licence file to the licence that it must declare and the reason.
    """

    licences: frozenset[str]
    templates: dict[str, re.Pattern[str]] = field(default_factory=dict)
    sequences: tuple[tuple[str, ...], ...] = ()
    exact: dict[str, tuple[str, str]] = field(default_factory=dict)
    no_text: dict[str, tuple[str, str]] = field(default_factory=dict)


def shown(path: Path) -> str:
    """Returns a path relative to the repository when it is inside it."""
    try:
        return path.relative_to(ROOT).as_posix()
    except ValueError:
        return str(path)


def read_raw(path: Path) -> str:
    """Returns a UTF-8 text file with LF line ends."""
    try:
        text = path.read_bytes().decode("utf-8-sig")
    except (OSError, UnicodeDecodeError) as err:
        raise InputError(f"read {shown(path)}: {err}") from err
    return text.replace("\r\n", "\n").replace("\r", "\n")


def read_text(path: Path) -> str:
    """Returns a text file without spaces at line ends and without blank lines around it."""
    lines = [line.rstrip() for line in read_raw(path).split("\n")]
    return "\n".join(lines).strip("\n")


def read_json(path: Path) -> dict:
    """Returns a committed JSON file."""
    if not path.is_file():
        raise InputError(f"{shown(path)} is missing. Run 'python3 tools/notices.py all'.")
    try:
        return json.loads(read_raw(path))
    except json.JSONDecodeError as err:
        raise InputError(f"parse {shown(path)}: {err}") from err


def is_copyright_line(line: str) -> bool:
    """Reports whether a line is a short copyright notice that states no term."""
    return (
        len(line) <= COPYRIGHT_LINE_LIMIT
        and COPYRIGHT_LINE.match(line) is not None
        and TERM_WORDS.search(line) is None
    )


def normalise(text: str) -> str:
    """Returns a licence text in the form in which the check compares it.

    The form drops copyright lines, list markers, separator rules, case and the
    width of white space, because none of them carries a term of the licence.
    """
    lines = [LIST_MARKER.sub("", line, count=1) for line in text.split("\n") if not is_copyright_line(line)]
    flat = "\n".join(lines).casefold()
    for old, new in CHARACTERS:
        flat = flat.replace(old, new)
    flat = SEPARATOR.sub(" ", flat)
    return " ".join(flat.split())


def text_digest(text: str) -> str:
    """Returns the SHA-256 digest of the normalised form of a licence text."""
    return hashlib.sha256(normalise(text).encode("utf-8")).hexdigest()


def literal_pattern(text: str) -> str:
    """Returns a pattern for fixed template text in which a space may also be absent."""
    return " ?".join(re.escape(word) for word in text.split(" "))


def compile_template(text: str, name: str) -> re.Pattern[str]:
    """Returns the pattern of a licence template.

    In a template, {{ and }} enclose an optional part. <<name>> stands for a
    name field, and <<url>> for an address field; see NAME_FIELD and URL_FIELD.
    Optional parts do not nest.
    """
    flat = normalise(text)
    parts: list[str] = []
    optional = False
    position = 0
    for mark in TEMPLATE_MARKUP.finditer(flat):
        parts.append(literal_pattern(flat[position : mark.start()]))
        token = mark.group()
        if token == "{{":
            if optional:
                raise InputError(f"template {name}: an optional part opens inside another")
            optional = True
            parts.append("(?:")
        elif token == "}}":
            if not optional:
                raise InputError(f"template {name}: an optional part closes but did not open")
            optional = False
            parts.append(")?")
        elif token == "<<name>>":
            parts.append(NAME_FIELD)
        else:
            parts.append(URL_FIELD)
        position = mark.end()
    parts.append(literal_pattern(flat[position:]))
    if optional:
        raise InputError(f"template {name}: an optional part does not close")
    return re.compile("".join(parts), re.DOTALL)


def whole_match(pattern: re.Pattern[str], flat: str) -> bool:
    """Reports whether a pattern covers the whole text and no variable part states a term."""
    found = pattern.fullmatch(flat)
    if found is None:
        return False
    return not any(TERM_WORDS.search(value) for value in found.groups() if value)


def identify(text: str, policy: Policy) -> list[str] | None:
    """Returns the licences whose texts make up the whole of a licence file, or None."""
    flat = normalise(text)
    reviewed = policy.exact.get(hashlib.sha256(flat.encode("utf-8")).hexdigest())
    if reviewed is not None:
        return [reviewed[0]]
    for licence in sorted(policy.templates):
        if whole_match(policy.templates[licence], flat):
            return [licence]
    for sequence in policy.sequences:
        joined = re.compile(" ?".join(policy.templates[i].pattern for i in sequence), re.DOTALL)
        if whole_match(joined, flat):
            return list(sequence)
    return None


def load_policy(path: Path, templates: dict[str, str]) -> Policy:
    """Returns the policy of tools/allowed-licences.txt, with a pattern for each allowed licence."""
    licences: set[str] = set()
    sequences: list[tuple[str, ...]] = []
    exact: dict[str, tuple[str, str]] = {}
    no_text: dict[str, tuple[str, str]] = {}
    for number, line in enumerate(read_text(path).split("\n"), start=1):
        line = line.split("#", 1)[0].strip()
        if not line:
            continue
        parts = line.split()
        where = f"{shown(path)} line {number}"
        if parts[0] == "sequence":
            if len(parts) < 3:
                raise InputError(f"{where}: expected 'sequence <SPDX identifier> <SPDX identifier> ...'")
            sequences.append(tuple(parts[1:]))
        elif parts[0] == "exact-text":
            if len(parts) < 4 or DIGEST.fullmatch(parts[2]) is None:
                raise InputError(f"{where}: expected 'exact-text <SPDX identifier> <sha256> <reason>'")
            exact[parts[2]] = (parts[1], " ".join(parts[3:]))
        elif parts[0] == "no-text":
            if len(parts) < 4:
                raise InputError(f"{where}: expected 'no-text <npm package> <SPDX identifier> <reason>'")
            no_text[parts[1]] = (parts[2], " ".join(parts[3:]))
        elif len(parts) == 1:
            licences.add(parts[0])
        else:
            raise InputError(f"{where}: expected '<SPDX identifier>', 'sequence', 'exact-text' or 'no-text'")
    used = [i for sequence in sequences for i in sequence] + [i for i, _ in exact.values()]
    used += [i for i, _ in no_text.values()]
    for identifier in used:
        if identifier not in licences:
            raise InputError(f"{shown(path)}: {identifier} is used but is not an allowed licence")
    for identifier in sorted(licences):
        if identifier not in templates:
            raise InputError(f"{shown(path)}: {identifier} has no template in tools/notices.py")
    patterns = {i: compile_template(templates[i], i) for i in sorted(licences)}
    return Policy(frozenset(licences), patterns, tuple(sequences), exact, no_text)


def expression_ids(expression: str) -> tuple[str, list[str]]:
    """Splits an SPDX expression into its operator (ONE, OR, AND or UNKNOWN) and identifiers.

    Nested brackets, WITH, and a mix of OR and AND are UNKNOWN: a person reads those.
    """
    inner = expression.strip()
    if inner.startswith("(") and inner.endswith(")"):
        inner = inner[1:-1].strip()
    if "(" in inner or ")" in inner or " WITH " in inner:
        return ("UNKNOWN", [expression])
    if " OR " in inner and " AND " in inner:
        return ("UNKNOWN", [expression])
    if " OR " in inner:
        return ("OR", [part.strip() for part in inner.split(" OR ")])
    if " AND " in inner:
        return ("AND", [part.strip() for part in inner.split(" AND ")])
    return ("ONE", [inner])


def is_allowed(expression: str, allowed: Container[str]) -> bool:
    """Reports whether a component under the expression may ship with Spork."""
    operator, ids = expression_ids(expression)
    if operator == "UNKNOWN":
        return False
    if operator == "OR":
        return any(i in allowed for i in ids)
    return all(i in allowed for i in ids)


def licence_files(directory: Path) -> list[Path]:
    """Returns the licence and notice files at the top of a package, sorted by name."""
    files = [p for p in directory.iterdir() if p.is_file() and (LICENCE_FILE.match(p.name) or NOTICE_FILE.match(p.name))]
    return sorted(files, key=lambda p: (p.name.lower(), p.name))


def is_notice(path: Path) -> bool:
    """Reports whether a file of licence_files is a NOTICE file."""
    return NOTICE_FILE.match(path.name) is not None


def unread_warnings(label: str, directory: Path) -> list[str]:
    """Returns a warning for each file at the top of a package that UNREAD_FILE names."""
    names = sorted(p.name for p in directory.iterdir() if p.is_file() and UNREAD_FILE.match(p.name))
    return [f"{label}: ships {name}, which the check does not read" for name in names]


def notice_problem(label: str, path: Path) -> str:
    """Returns the problem of a NOTICE file of a component that is not under Apache-2.0."""
    return f"{label}: ships {path.name}, but a NOTICE file is accepted only for {NOTICE_LICENCE}"


def component(name: str, version: str, licence: str, files: list[Path]) -> dict:
    """Returns one component as the JSON files hold it."""
    return {
        "licence": licence,
        "name": name,
        "texts": [{"file": f.name, "text": read_text(f)} for f in files],
        "version": version,
    }


def package_licence(directory: Path) -> str:
    """Returns the licence that an npm package declares in its package.json, or ""."""
    path = directory / "package.json"
    if not path.is_file():
        return ""
    try:
        data = json.loads(read_raw(path))
    except json.JSONDecodeError as err:
        raise InputError(f"parse {shown(path)}: {err}") from err
    licence = data.get("license")
    if isinstance(licence, str):
        return licence
    if isinstance(licence, dict) and isinstance(licence.get("type"), str):
        return licence["type"]
    many = data.get("licenses")
    if isinstance(many, list):
        names = [m.get("type") if isinstance(m, dict) else m for m in many]
        names = [n for n in names if isinstance(n, str) and n]
        if names:
            return " OR ".join(names)
    return ""


def unknown_text(label: str, file_name: str, text: str) -> str:
    """Returns the problem of a licence file that is not exactly an allowed licence text.

    The digest lets a maintainer list the text in tools/allowed-licences.txt
    after a review.
    """
    return (
        f"{label}: licence file {file_name} is not exactly the text of an allowed licence "
        f"(normalised sha256 {text_digest(text)})"
    )


def file_problems(label: str, licence: str, files: list[Path], policy: Policy) -> list[str]:
    """Returns the problems of licence files that do not match the declared licence.

    Each file must be the whole text of licences of the declared expression. A
    NOTICE file is not a licence text. It passes only when the expression names
    Apache-2.0.
    """
    _, declared = expression_ids(licence)
    problems: list[str] = []
    for f in files:
        if is_notice(f):
            if NOTICE_LICENCE not in declared:
                problems.append(notice_problem(label, f))
            continue
        text = read_text(f)
        found = identify(text, policy)
        if found is None:
            problems.append(unknown_text(label, f.name, text))
        elif any(i not in declared for i in found):
            problems.append(f"{label}: declares '{licence}' but licence file {f.name} is {' AND '.join(found)}")
    return problems


def collect_web(web_dir: Path, policy: Policy, warnings: list[str] | None = None) -> tuple[list[dict], list[str]]:
    """Returns the npm packages that the workbench bundles, and the licence problems.

    A warning for a file that the check does not read goes to warnings.
    """
    lock_path = web_dir / "package-lock.json"
    try:
        lock = json.loads(read_raw(lock_path))
    except json.JSONDecodeError as err:
        raise InputError(f"parse {shown(lock_path)}: {err}") from err
    packages = lock.get("packages")
    if lock.get("lockfileVersion") not in (2, 3) or not isinstance(packages, dict):
        raise InputError(f"{shown(lock_path)}: expected lockfileVersion 2 or 3 with a packages map")
    found: dict[tuple[str, str], dict] = {}
    problems: list[str] = []
    for key in sorted(packages):
        entry = packages[key]
        # Development packages never reach the build.
        if key == "" or entry.get("dev") or entry.get("devOptional") or entry.get("link"):
            continue
        name = entry.get("name") or key.rsplit("node_modules/", 1)[-1]
        version = entry.get("version", "")
        if (name, version) in found:
            continue
        directory = web_dir / key
        if not directory.is_dir():
            raise InputError(f"{shown(directory)} is missing. Run 'npm ci' in web first.")
        licence = entry.get("license")
        if not isinstance(licence, str) or not licence:
            licence = package_licence(directory)
        label = f"npm {name} {version}"
        if not licence:
            problems.append(f"{label}: declares no licence")
            continue
        if not is_allowed(licence, policy.licences):
            problems.append(f"{label}: licence '{licence}' is not in tools/allowed-licences.txt")
            continue
        files = licence_files(directory)
        text_problems = file_problems(label, licence, files, policy)
        if text_problems:
            problems += text_problems
            continue
        # A NOTICE file is not a licence text, so it does not count as one.
        texts = [f for f in files if not is_notice(f)]
        if not texts:
            bound = policy.no_text.get(name)
            if bound is None:
                problems.append(f"{label}: ships no licence file, and tools/allowed-licences.txt does not list it as no-text")
                continue
            if expression_ids(licence) != ("ONE", [bound[0]]):
                problems.append(f"{label}: declares '{licence}', but tools/allowed-licences.txt lists it as no-text for {bound[0]}")
                continue
        if warnings is not None:
            warnings += unread_warnings(label, directory)
        found[(name, version)] = component(name, version, licence, files)
    return [found[k] for k in sorted(found)], problems


def go_env() -> dict[str, str]:
    """Returns the environment for the go command: the shipped target, and no network."""
    env = dict(os.environ)
    env.update(
        {
            "GOOS": "windows",
            "GOARCH": "arm64",
            "CGO_ENABLED": "0",
            "GOPROXY": "off",
            "GOTOOLCHAIN": "local",
            "GOFLAGS": "-mod=readonly -p=2",
        }
    )
    return env


def run_go(args: list[str], root: Path) -> str:
    """Runs the go command in the repository and returns what it prints."""
    try:
        done = subprocess.run(
            ["go", *args],
            cwd=root,
            env=go_env(),
            capture_output=True,
            text=True,
            encoding="utf-8",
            check=False,
        )
    except FileNotFoundError as err:
        raise InputError("go is not on PATH") from err
    if done.returncode != 0:
        raise InputError(f"go {' '.join(args)} failed:\n{done.stderr.strip()}")
    return done.stdout


def go_components(
    listing: str, goroot: Path, policy: Policy, warnings: list[str] | None = None
) -> tuple[list[dict], list[str]]:
    """Returns the Go modules of a go list listing with the standard library, and the problems.

    Every licence file of a module must be the whole text of allowed licences.
    A NOTICE file passes only for a module under Apache-2.0. A warning for a
    file that the check does not read goes to warnings.
    """
    modules: dict[str, tuple[str, Path]] = {}
    for line in listing.splitlines():
        if not line.strip():
            continue
        parts = line.strip().split("\t")
        if len(parts) != 3:
            raise InputError(f"go list printed an unexpected line: {line}")
        path, version, directory = parts
        modules[path] = (version, Path(directory))
    entries = [(GO_STD, "", goroot)] + [(p, v, d) for p, (v, d) in sorted(modules.items())]
    found: list[dict] = []
    problems: list[str] = []
    for name, version, directory in entries:
        if not directory.is_dir():
            raise InputError(f"the folder of {name} is missing: {directory}")
        files = licence_files(directory)
        label = f"go {name} {version}".rstrip()
        ids: set[str] = set()
        unknown: list[str] = []
        for f in files:
            if is_notice(f):
                continue
            text = read_text(f)
            matched = identify(text, policy)
            if matched is None:
                unknown.append(unknown_text(label, f.name, text))
            else:
                ids.update(matched)
        if unknown:
            problems += unknown
            continue
        if not ids:
            problems.append(f"{label}: ships no licence file")
            continue
        licence = " AND ".join(sorted(ids))
        if not is_allowed(licence, policy.licences):
            problems.append(f"{label}: licence '{licence}' is not in tools/allowed-licences.txt")
            continue
        notice_problems = [notice_problem(label, f) for f in files if is_notice(f) and NOTICE_LICENCE not in ids]
        if notice_problems:
            problems += notice_problems
            continue
        if warnings is not None:
            warnings += unread_warnings(label, directory)
        found.append(component(name, version, licence, files))
    found.sort(key=lambda c: (c["name"], c["version"]))
    return found, problems


def collect_go(root: Path, policy: Policy, warnings: list[str] | None = None) -> tuple[list[dict], list[str]]:
    """Returns the Go modules that the shipped program links, and the licence problems."""
    listing = run_go(["list", "-deps", "-f", GO_FORMAT, "./cmd/..."], root)
    goroot = Path(run_go(["env", "GOROOT"], root).strip())
    return go_components(listing, goroot, policy, warnings)


def unused_exceptions(policy: Policy, components: list[dict]) -> list[str]:
    """Returns a problem for each no-text or exact-text line that no component uses."""
    bare: set[str] = set()
    digests: set[str] = set()
    for item in components:
        texts = [t["text"] for t in item["texts"] if not t["file"].lower().startswith("notice")]
        if not texts:
            bare.add(item["name"])
        digests.update(text_digest(text) for text in texts)
    problems = [
        f"tools/allowed-licences.txt: no-text {name} names no package that ships without a licence file"
        for name in sorted(policy.no_text)
        if name not in bare
    ]
    problems += [
        f"tools/allowed-licences.txt: exact-text {identifier} {digest} matches no licence file"
        for digest, (identifier, _) in sorted(policy.exact.items())
        if digest not in digests
    ]
    return problems


def spork_data(licence_text: str, statement: str, policy: Policy) -> dict:
    """Returns the licence of Spork, its copyright line and the statement."""
    found = identify(licence_text, policy)
    if found is None or len(found) != 1:
        raise InputError("LICENSE must hold exactly the text of one allowed licence")
    lines = [line for line in licence_text.split("\n") if line.startswith("Copyright")]
    if len(lines) != 1:
        raise InputError("LICENSE must hold exactly one line that starts with 'Copyright'")
    return {"copyright": lines[0], "licence": found[0], "statement": statement, "text": licence_text}


def render_json(data: dict) -> str:
    """Returns JSON with sorted keys, so a second run gives the same bytes."""
    return json.dumps(data, indent=2, ensure_ascii=False, sort_keys=True) + "\n"


def render_notice(spork: dict, go: list[dict], web: list[dict]) -> str:
    """Returns the text of NOTICE."""
    out = [
        "Spork",
        spork["copyright"],
        "",
        f"Spork is under the {spork['licence']} licence. The file LICENSE holds its text.",
        "",
        *textwrap.wrap(spork["statement"], width=80, break_long_words=False, break_on_hyphens=False),
        "",
        "This file lists the third-party components in the Spork program and in its",
        "workbench, with their licences. tools/notices.py writes it from the licence",
        "files of the components. Do not edit it by hand.",
    ]
    for title, components in (
        ("Components in the program: Go modules", go),
        ("Components in the workbench: npm packages and fonts", web),
    ):
        out += ["", BANNER, title, BANNER]
        for index, item in enumerate(components):
            if index:
                out += ["", RULE]
            out += ["", f"{item['name']} {item['version']}".rstrip(), f"Licence: {item['licence']}"]
            if not item["texts"]:
                out += ["", NO_TEXT]
            for text in item["texts"]:
                out += ["", f"--- {text['file']} ---", "", text["text"]]
    return "\n".join(out) + "\n"


def replace_statement(readme: str, statement: str) -> str:
    """Returns the README with the statement between its two markers."""
    start = readme.find(START)
    end = readme.find(END)
    if start < 0 or end < start:
        raise InputError(f"README.md must hold {START} and {END}, in that order")
    return readme[: start + len(START)] + "\n" + statement + "\n" + readme[end:]


def current(path: Path) -> str | None:
    """Returns the committed text of an output, or None when it does not exist."""
    return read_raw(path) if path.is_file() else None


# The licence templates, by SPDX identifier. Each is the text that the authors
# of the licence publish, without its copyright lines. {{ and }} enclose an
# optional part. <<name>> stands for a name field and <<url>> for an address.
TEMPLATES: dict[str, str] = {
    "Apache-2.0": """\
                                 Apache License
                           Version 2.0, January 2004
                        http://www.apache.org/licenses/

   TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION

   1. Definitions.

      "License" shall mean the terms and conditions for use, reproduction,
      and distribution as defined by Sections 1 through 9 of this document.

      "Licensor" shall mean the copyright owner or entity authorized by
      the copyright owner that is granting the License.

      "Legal Entity" shall mean the union of the acting entity and all
      other entities that control, are controlled by, or are under common
      control with that entity. For the purposes of this definition,
      "control" means (i) the power, direct or indirect, to cause the
      direction or management of such entity, whether by contract or
      otherwise, or (ii) ownership of fifty percent (50%) or more of the
      outstanding shares, or (iii) beneficial ownership of such entity.

      "You" (or "Your") shall mean an individual or Legal Entity
      exercising permissions granted by this License.

      "Source" form shall mean the preferred form for making modifications,
      including but not limited to software source code, documentation
      source, and configuration files.

      "Object" form shall mean any form resulting from mechanical
      transformation or translation of a Source form, including but
      not limited to compiled object code, generated documentation,
      and conversions to other media types.

      "Work" shall mean the work of authorship, whether in Source or
      Object form, made available under the License, as indicated by a
      copyright notice that is included in or attached to the work
      (an example is provided in the Appendix below).

      "Derivative Works" shall mean any work, whether in Source or Object
      form, that is based on (or derived from) the Work and for which the
      editorial revisions, annotations, elaborations, or other modifications
      represent, as a whole, an original work of authorship. For the purposes
      of this License, Derivative Works shall not include works that remain
      separable from, or merely link (or bind by name) to the interfaces of,
      the Work and Derivative Works thereof.

      "Contribution" shall mean any work of authorship, including
      the original version of the Work and any modifications or additions
      to that Work or Derivative Works thereof, that is intentionally
      submitted to Licensor for inclusion in the Work by the copyright owner
      or by an individual or Legal Entity authorized to submit on behalf of
      the copyright owner. For the purposes of this definition, "submitted"
      means any form of electronic, verbal, or written communication sent
      to the Licensor or its representatives, including but not limited to
      communication on electronic mailing lists, source code control systems,
      and issue tracking systems that are managed by, or on behalf of, the
      Licensor for the purpose of discussing and improving the Work, but
      excluding communication that is conspicuously marked or otherwise
      designated in writing by the copyright owner as "Not a Contribution."

      "Contributor" shall mean Licensor and any individual or Legal Entity
      on behalf of whom a Contribution has been received by Licensor and
      subsequently incorporated within the Work.

   2. Grant of Copyright License. Subject to the terms and conditions of
      this License, each Contributor hereby grants to You a perpetual,
      worldwide, non-exclusive, no-charge, royalty-free, irrevocable
      copyright license to reproduce, prepare Derivative Works of,
      publicly display, publicly perform, sublicense, and distribute the
      Work and such Derivative Works in Source or Object form.

   3. Grant of Patent License. Subject to the terms and conditions of
      this License, each Contributor hereby grants to You a perpetual,
      worldwide, non-exclusive, no-charge, royalty-free, irrevocable
      (except as stated in this section) patent license to make, have made,
      use, offer to sell, sell, import, and otherwise transfer the Work,
      where such license applies only to those patent claims licensable
      by such Contributor that are necessarily infringed by their
      Contribution(s) alone or by combination of their Contribution(s)
      with the Work to which such Contribution(s) was submitted. If You
      institute patent litigation against any entity (including a
      cross-claim or counterclaim in a lawsuit) alleging that the Work
      or a Contribution incorporated within the Work constitutes direct
      or contributory patent infringement, then any patent licenses
      granted to You under this License for that Work shall terminate
      as of the date such litigation is filed.

   4. Redistribution. You may reproduce and distribute copies of the
      Work or Derivative Works thereof in any medium, with or without
      modifications, and in Source or Object form, provided that You
      meet the following conditions:

      (a) You must give any other recipients of the Work or
          Derivative Works a copy of this License; and

      (b) You must cause any modified files to carry prominent notices
          stating that You changed the files; and

      (c) You must retain, in the Source form of any Derivative Works
          that You distribute, all copyright, patent, trademark, and
          attribution notices from the Source form of the Work,
          excluding those notices that do not pertain to any part of
          the Derivative Works; and

      (d) If the Work includes a "NOTICE" text file as part of its
          distribution, then any Derivative Works that You distribute must
          include a readable copy of the attribution notices contained
          within such NOTICE file, excluding those notices that do not
          pertain to any part of the Derivative Works, in at least one
          of the following places: within a NOTICE text file distributed
          as part of the Derivative Works; within the Source form or
          documentation, if provided along with the Derivative Works; or,
          within a display generated by the Derivative Works, if and
          wherever such third-party notices normally appear. The contents
          of the NOTICE file are for informational purposes only and
          do not modify the License. You may add Your own attribution
          notices within Derivative Works that You distribute, alongside
          or as an addendum to the NOTICE text from the Work, provided
          that such additional attribution notices cannot be construed
          as modifying the License.

      You may add Your own copyright statement to Your modifications and
      may provide additional or different license terms and conditions
      for use, reproduction, or distribution of Your modifications, or
      for any such Derivative Works as a whole, provided Your use,
      reproduction, and distribution of the Work otherwise complies with
      the conditions stated in this License.

   5. Submission of Contributions. Unless You explicitly state otherwise,
      any Contribution intentionally submitted for inclusion in the Work
      by You to the Licensor shall be under the terms and conditions of
      this License, without any additional terms or conditions.
      Notwithstanding the above, nothing herein shall supersede or modify
      the terms of any separate license agreement you may have executed
      with Licensor regarding such Contributions.

   6. Trademarks. This License does not grant permission to use the trade
      names, trademarks, service marks, or product names of the Licensor,
      except as required for reasonable and customary use in describing the
      origin of the Work and reproducing the content of the NOTICE file.

   7. Disclaimer of Warranty. Unless required by applicable law or
      agreed to in writing, Licensor provides the Work (and each
      Contributor provides its Contributions) on an "AS IS" BASIS,
      WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or
      implied, including, without limitation, any warranties or conditions
      of TITLE, NON-INFRINGEMENT, MERCHANTABILITY, or FITNESS FOR A
      PARTICULAR PURPOSE. You are solely responsible for determining the
      appropriateness of using or redistributing the Work and assume any
      risks associated with Your exercise of permissions under this License.

   8. Limitation of Liability. In no event and under no legal theory,
      whether in tort (including negligence), contract, or otherwise,
      unless required by applicable law (such as deliberate and grossly
      negligent acts) or agreed to in writing, shall any Contributor be
      liable to You for damages, including any direct, indirect, special,
      incidental, or consequential damages of any character arising as a
      result of this License or out of the use or inability to use the
      Work (including but not limited to damages for loss of goodwill,
      work stoppage, computer failure or malfunction, or any and all
      other commercial damages or losses), even if such Contributor
      has been advised of the possibility of such damages.

   9. Accepting Warranty or Additional Liability. While redistributing
      the Work or Derivative Works thereof, You may choose to offer,
      and charge a fee for, acceptance of support, warranty, indemnity,
      or other liability obligations and/or rights consistent with this
      License. However, in accepting such obligations, You may act only
      on Your own behalf and on Your sole responsibility, not on behalf
      of any other Contributor, and only if You agree to indemnify,
      defend, and hold each Contributor harmless for any liability
      incurred by, or claims asserted against, such Contributor by reason
      of your accepting any such warranty or additional liability.

   {{END OF TERMS AND CONDITIONS}}

   {{APPENDIX: How to apply the Apache License to your work.

      To apply the Apache License to your work, attach the following
      boilerplate notice, with the fields enclosed by brackets "[]"
      replaced with your own identifying information. (Don't include
      the brackets!)  The text should be enclosed in the appropriate
      comment syntax for the file format. We also recommend that a
      file or class name and description of purpose be included on the
      same "printed page" as the copyright notice for easier
      identification within third-party archives.

   Copyright [yyyy] [name of copyright owner]

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.}}
""",
    "BSD-2-Clause": """\
Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

  * Redistributions of source code must retain the above copyright
    notice, this list of conditions and the following disclaimer.
  * Redistributions in binary form must reproduce the above copyright
    notice, this list of conditions and the following disclaimer in the
    documentation and/or other materials provided with the distribution.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
ARE DISCLAIMED. IN NO EVENT SHALL <<name>> BE LIABLE FOR ANY
DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES
(INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES;
LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND
ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF
THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
""",
    "BSD-3-Clause": """\
Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of <<name>> nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL <<name>>
BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
""",
    "ISC": """\
{{The}} {{ISC}} {{License}}

Permission to use, copy, modify, and/or distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN
ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF OR
IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
""",
    "MIT": """\
{{(}}{{The}} {{MIT}} {{License}}{{)}} {{(MIT)}} {{(Expat)}}

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE{{.}}
""",
    "OFL-1.1": """\
{{This Font Software is licensed under the SIL Open Font License, Version 1.1.
This license is copied below, and is also available with a FAQ at:
<<url>>}}


-----------------------------------------------------------
SIL OPEN FONT LICENSE Version 1.1 - 26 February 2007
-----------------------------------------------------------

PREAMBLE
The goals of the Open Font License (OFL) are to stimulate worldwide
development of collaborative font projects, to support the font creation
efforts of academic and linguistic communities, and to provide a free and
open framework in which fonts may be shared and improved in partnership
with others.

The OFL allows the licensed fonts to be used, studied, modified and
redistributed freely as long as they are not sold by themselves. The
fonts, including any derivative works, can be bundled, embedded,
redistributed and/or sold with any software provided that any reserved
names are not used by derivative works. The fonts and derivatives,
however, cannot be released under any other type of license. The
requirement for fonts to remain under this license does not apply
to any document created using the fonts or their derivatives.

DEFINITIONS
"Font Software" refers to the set of files released by the Copyright
Holder(s) under this license and clearly marked as such. This may
include source files, build scripts and documentation.

"Reserved Font Name" refers to any names specified as such after the
copyright statement(s).

"Original Version" refers to the collection of Font Software components as
distributed by the Copyright Holder(s).

"Modified Version" refers to any derivative made by adding to, deleting,
or substituting -- in part or in whole -- any of the components of the
Original Version, by changing formats or by porting the Font Software to a
new environment.

"Author" refers to any designer, engineer, programmer, technical
writer or other person who contributed to the Font Software.

PERMISSION & CONDITIONS
Permission is hereby granted, free of charge, to any person obtaining
a copy of the Font Software, to use, study, copy, merge, embed, modify,
redistribute, and sell modified and unmodified copies of the Font
Software, subject to the following conditions:

1) Neither the Font Software nor any of its individual components,
in Original or Modified Versions, may be sold by itself.

2) Original or Modified Versions of the Font Software may be bundled,
redistributed and/or sold with any software, provided that each copy
contains the above copyright notice and this license. These can be
included either as stand-alone text files, human-readable headers or
in the appropriate machine-readable metadata fields within text or
binary files as long as those fields can be easily viewed by the user.

3) No Modified Version of the Font Software may use the Reserved Font
Name(s) unless explicit written permission is granted by the corresponding
Copyright Holder. This restriction only applies to the primary font name as
presented to the users.

4) The name(s) of the Copyright Holder(s) or the Author(s) of the Font
Software shall not be used to promote, endorse or advertise any
Modified Version, except to acknowledge the contribution(s) of the
Copyright Holder(s) and the Author(s) or with their explicit written
permission.

5) The Font Software, modified or unmodified, in part or in whole,
must be distributed entirely under this license, and must not be
distributed under any other license. The requirement for fonts to
remain under this license does not apply to any document created
using the Font Software.

TERMINATION
This license becomes null and void if any of the above conditions are
not met.

DISCLAIMER
THE FONT SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO ANY WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT
OF COPYRIGHT, PATENT, TRADEMARK, OR OTHER RIGHT. IN NO EVENT SHALL THE
COPYRIGHT HOLDER BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
INCLUDING ANY GENERAL, SPECIAL, INDIRECT, INCIDENTAL, OR CONSEQUENTIAL
DAMAGES, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
FROM, OUT OF THE USE OR INABILITY TO USE THE FONT SOFTWARE OR FROM
OTHER DEALINGS IN THE FONT SOFTWARE.
""",
    "Unlicense": """\
This is free and unencumbered software released into the public domain.

Anyone is free to copy, modify, publish, use, compile, sell, or
distribute this software, either in source code form or as a compiled
binary, for any purpose, commercial or non-commercial, and by any
means.

In jurisdictions that recognize copyright laws, the author or authors
of this software dedicate any and all copyright interest in the
software to the public domain. We make this dedication for the benefit
of the public at large and to the detriment of our heirs and
successors. We intend this dedication to be an overt act of
relinquishment in perpetuity of all present and future rights to this
software under copyright law.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.
IN NO EVENT SHALL THE AUTHORS BE LIABLE FOR ANY CLAIM, DAMAGES OR
OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE,
ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR
OTHER DEALINGS IN THE SOFTWARE.

{{For more information, please refer to <<url>>}}
""",
}


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Write and check the licence notices of Spork.")
    parser.add_argument("part", choices=("web", "go", "all"))
    parser.add_argument("--check", action="store_true", help="write nothing; fail when a file is stale")
    args = parser.parse_args(argv)
    problems: list[str] = []
    warnings: list[str] = []
    try:
        policy = load_policy(ALLOWED, TEMPLATES)
        expected: dict[Path, str] = {}
        if args.part in ("web", "all"):
            web, found = collect_web(WEB, policy, warnings)
            problems += found
            expected[WEB_JSON] = render_json({"components": web})
        else:
            web = read_json(WEB_JSON)["components"]
        if args.part in ("go", "all"):
            go, found = collect_go(ROOT, policy, warnings)
            problems += found
            expected[GO_JSON] = render_json({"components": go})
        else:
            go = read_json(GO_JSON)["components"]
        # A part that is not collected comes from its committed file, so every
        # line of the policy is checked against both parts.
        problems += unused_exceptions(policy, web + go)
        spork = spork_data(read_text(LICENSE), " ".join(read_text(STATEMENT).split()), policy)
        expected[SPORK_JSON] = render_json(spork)
        expected[NOTICE] = render_notice(spork, go, web)
        expected[README] = replace_statement(read_raw(README), spork["statement"])
        stale = [path for path, text in expected.items() if current(path) != text]
    except InputError as err:
        print(f"notices: {err}", file=sys.stderr)
        return 2
    for warning in warnings:
        print(f"notices: warning: {warning}", file=sys.stderr)
    if problems:
        for problem in problems:
            print(f"notices: {problem}", file=sys.stderr)
        print(f"notices: {ALLOW_HINT}", file=sys.stderr)
        return 1
    if args.check:
        for path in stale:
            print(
                f"notices: {shown(path)} is stale. Run 'python3 tools/notices.py all' and commit the result.",
                file=sys.stderr,
            )
        return 1 if stale else 0
    for path in stale:
        path.write_text(expected[path], encoding="utf-8", newline="\n")
        print(f"notices: wrote {shown(path)}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
