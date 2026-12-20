#!/usr/bin/env python3
"""Writes and checks the licence notices of Spork.

The script lists the third-party components that end up in the Spork program
(Go modules) and in its workbench (npm packages and fonts). It checks each
licence against tools/allowed-licences.txt and writes these files:

  NOTICE                                      the notices, as plain text
  web/src/pages/about/notices.go.gen.json     the Go modules, for the About page
  web/src/pages/about/notices.web.gen.json    the npm packages, for the About page
  web/src/pages/about/notices.spork.gen.json  the licence of Spork and the statement
  README.md                                   the statement, between its markers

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
import json
import os
import re
import subprocess
import sys
import textwrap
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
    "Add a licence to tools/allowed-licences.txt only after a review of its "
    "terms, or remove the component."
)

# The template prints one line per package that belongs to a module other than
# Spork itself. Packages of the standard library print an empty line.
GO_FORMAT = "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}"

LICENCE_FILE = re.compile(r"^(licen[cs]e|copying|notice)([.\-_].*)?$", re.IGNORECASE)


class InputError(Exception):
    """An input of the script is missing or cannot be read."""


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


def load_allowed(path: Path) -> dict[str, bool]:
    """Returns the allowed identifiers, each with whether its text is optional."""
    allowed: dict[str, bool] = {}
    for number, line in enumerate(read_text(path).split("\n"), start=1):
        line = line.split("#", 1)[0].strip()
        if not line:
            continue
        parts = line.split()
        if len(parts) > 2 or (len(parts) == 2 and parts[1] != "text-optional"):
            raise InputError(
                f"{shown(path)} line {number}: expected '<SPDX identifier> [text-optional]'"
            )
        allowed[parts[0]] = len(parts) == 2
    return allowed


def classify(text: str) -> str | None:
    """Returns the SPDX identifier of a licence text, or None for a text it does not know."""
    flat = " ".join(text.split())
    upper = flat.upper()
    if "APACHE LICENSE" in upper and "VERSION 2.0" in upper:
        return "Apache-2.0"
    if "SIL OPEN FONT LICENSE" in upper and "VERSION 1.1" in upper:
        return "OFL-1.1"
    if "Permission is hereby granted, free of charge, to any person obtaining a copy" in flat:
        return "MIT"
    if "Redistribution and use in source and binary forms" in flat:
        return "BSD-3-Clause" if "Neither the name" in flat else "BSD-2-Clause"
    if "This is free and unencumbered software released into the public domain" in flat:
        return "Unlicense"
    if "Permission to use, copy, modify, and/or distribute this software for any purpose" in flat:
        return "ISC"
    return None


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


def is_allowed(expression: str, allowed: dict[str, bool]) -> bool:
    """Reports whether a component under the expression may ship with Spork."""
    operator, ids = expression_ids(expression)
    if operator == "UNKNOWN":
        return False
    if operator == "OR":
        return any(i in allowed for i in ids)
    return all(i in allowed for i in ids)


def needs_text(expression: str, allowed: dict[str, bool]) -> bool:
    """Reports whether a component under the expression must ship a licence text."""
    operator, ids = expression_ids(expression)
    if operator == "OR":
        return not any(allowed.get(i, False) for i in ids)
    return not all(allowed.get(i, False) for i in ids)


def licence_files(directory: Path) -> list[Path]:
    """Returns the licence and notice files at the top of a package, sorted by name."""
    files = [p for p in directory.iterdir() if p.is_file() and LICENCE_FILE.match(p.name)]
    return sorted(files, key=lambda p: (p.name.lower(), p.name))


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


def file_problems(label: str, licence: str, files: list[Path]) -> list[str]:
    """Returns the problems of licence files that do not match the declared licence.

    A file must classify to an identifier of the declared expression. A file
    that does not classify is a problem too. A NOTICE file is not a licence text
    and is not checked.
    """
    _, declared = expression_ids(licence)
    problems: list[str] = []
    for f in files:
        if f.name.lower().startswith("notice"):
            continue
        found_id = classify(read_text(f))
        if found_id is None:
            problems.append(f"{label}: licence file {f.name} is not a licence text that tools/notices.py recognises")
        elif found_id not in declared:
            problems.append(f"{label}: declares '{licence}' but licence file {f.name} is {found_id}")
    return problems


def collect_web(web_dir: Path, allowed: dict[str, bool]) -> tuple[list[dict], list[str]]:
    """Returns the npm packages that the workbench bundles, and the licence problems."""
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
        if not is_allowed(licence, allowed):
            problems.append(f"{label}: licence '{licence}' is not in tools/allowed-licences.txt")
            continue
        files = licence_files(directory)
        text_problems = file_problems(label, licence, files)
        if text_problems:
            problems += text_problems
            continue
        if not files and needs_text(licence, allowed):
            problems.append(f"{label}: ships no licence file, and {licence} asks for its text")
            continue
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


def go_components(listing: str, goroot: Path, allowed: dict[str, bool]) -> tuple[list[dict], list[str]]:
    """Returns the Go modules of a go list listing with the standard library, and the problems."""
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
        ids = sorted(
            {
                found_id
                for f in files
                if not f.name.lower().startswith("notice")
                for found_id in [classify(read_text(f))]
                if found_id
            }
        )
        label = f"go {name} {version}".rstrip()
        if not ids:
            problems.append(f"{label}: no licence file that tools/notices.py recognises")
            continue
        licence = " AND ".join(ids)
        if not is_allowed(licence, allowed):
            problems.append(f"{label}: licence '{licence}' is not in tools/allowed-licences.txt")
            continue
        found.append(component(name, version, licence, files))
    found.sort(key=lambda c: (c["name"], c["version"]))
    return found, problems


def collect_go(root: Path, allowed: dict[str, bool]) -> tuple[list[dict], list[str]]:
    """Returns the Go modules that the shipped program links, and the licence problems."""
    listing = run_go(["list", "-deps", "-f", GO_FORMAT, "./cmd/..."], root)
    goroot = Path(run_go(["env", "GOROOT"], root).strip())
    return go_components(listing, goroot, allowed)


def spork_data(licence_text: str, statement: str) -> dict:
    """Returns the licence of Spork, its copyright line and the statement."""
    licence = classify(licence_text)
    if licence is None:
        raise InputError("LICENSE holds a licence text that tools/notices.py does not know")
    lines = [line for line in licence_text.split("\n") if line.startswith("Copyright")]
    if len(lines) != 1:
        raise InputError("LICENSE must hold exactly one line that starts with 'Copyright'")
    return {"copyright": lines[0], "licence": licence, "statement": statement, "text": licence_text}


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


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Write and check the licence notices of Spork.")
    parser.add_argument("part", choices=("web", "go", "all"))
    parser.add_argument("--check", action="store_true", help="write nothing; fail when a file is stale")
    args = parser.parse_args(argv)
    problems: list[str] = []
    try:
        allowed = load_allowed(ALLOWED)
        expected: dict[Path, str] = {}
        if args.part in ("web", "all"):
            web, found = collect_web(WEB, allowed)
            problems += found
            expected[WEB_JSON] = render_json({"components": web})
        else:
            web = read_json(WEB_JSON)["components"]
        if args.part in ("go", "all"):
            go, found = collect_go(ROOT, allowed)
            problems += found
            expected[GO_JSON] = render_json({"components": go})
        else:
            go = read_json(GO_JSON)["components"]
        spork = spork_data(read_text(LICENSE), " ".join(read_text(STATEMENT).split()))
        expected[SPORK_JSON] = render_json(spork)
        expected[NOTICE] = render_notice(spork, go, web)
        expected[README] = replace_statement(read_raw(README), spork["statement"])
        stale = [path for path, text in expected.items() if current(path) != text]
    except InputError as err:
        print(f"notices: {err}", file=sys.stderr)
        return 2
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
