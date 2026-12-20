#!/usr/bin/env python3
"""Writes the winget manifest of one Spork release.

The manifest has three files: the version file, the installer file and the
default locale file. You submit them by hand to microsoft/winget-pkgs, in the
folder manifests/b/bambash/Spork/<version>/.

Usage:

  python3 tools/winget_manifest.py --version <version> --repository <owner/name>
      --zip-sha256 <hex> --release-date <YYYY-MM-DD> --out <folder>
      [--statement <file>]

The installer is the archive spork-windows-arm64.zip of the GitHub release
v<version>. winget unpacks it and installs spork.exe as a portable program
with the command "spork". The description is the non-affiliation statement,
read from docs/non-affiliation.txt unless --statement names another file.

Every value is written as a double-quoted string, so no YAML reader takes a
version, a date or a checksum for a number.

Exit status: 0 when the files are written, 1 when an input is wrong, 2 for a
usage error.
"""

from __future__ import annotations

import argparse
import datetime
import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
STATEMENT = ROOT / "docs" / "non-affiliation.txt"

IDENTIFIER = "bambash.Spork"
# The manifest schema version. microsoft/winget-cli keeps a frozen copy of it
# in schemas/JSON/manifests/v1.12.0.
SCHEMA = "1.12.0"
LOCALE = "en-US"
ARCHIVE = "spork-windows-arm64.zip"
PROGRAM = "spork.exe"
COMMAND = "spork"
PUBLISHER = "The Spork Authors"
PACKAGE_NAME = "Spork"
LICENSE = "MIT"
COPYRIGHT = "Copyright (c) 2026 The Spork Authors"
SHORT_DESCRIPTION = (
    "Checks an RTX Spark laptop, installs and updates inference engines, finds models "
    "that fit, and serves them to agents and chat clients."
)
TAGS = ("inference", "llm", "local-ai")

VERSION = re.compile(r"^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$")
REPOSITORY = re.compile(r"^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$")
SHA256 = re.compile(r"^[0-9a-fA-F]{64}$")
DATE = re.compile(r"^[0-9]{4}-[0-9]{2}-[0-9]{2}$")


class InputError(Exception):
    """An input of the manifest is wrong."""


def quote(value: str) -> str:
    """Returns value as a YAML double-quoted string. A JSON string is one."""
    return json.dumps(value)


def file_names() -> dict[str, str]:
    """Returns the file name of each manifest type."""
    return {
        "version": f"{IDENTIFIER}.yaml",
        "installer": f"{IDENTIFIER}.installer.yaml",
        "defaultLocale": f"{IDENTIFIER}.locale.{LOCALE}.yaml",
    }


def header(kind: str) -> str:
    # winget reads the manifest type from this line too, and knows it only
    # in the spelling of the ManifestType field.
    return (
        "# yaml-language-server: $schema=https://aka.ms/winget-manifest."
        f"{kind}.{SCHEMA}.schema.json\n\n"
    )


def check_inputs(version: str, repository: str, zip_sha256: str, release_date: str, statement: str) -> None:
    if not VERSION.match(version):
        raise InputError(f"{version!r} is not a version like 1.2.3 or 1.2.3-rc.1")
    if not REPOSITORY.match(repository):
        raise InputError(f"{repository!r} is not a repository like owner/name")
    if not SHA256.match(zip_sha256):
        raise InputError(f"{zip_sha256!r} is not a SHA-256 of 64 hexadecimal digits")
    if not DATE.match(release_date):
        raise InputError(f"{release_date!r} is not a date like 2026-12-31")
    try:
        datetime.date.fromisoformat(release_date)
    except ValueError as err:
        raise InputError(f"{release_date!r} is not a date like 2026-12-31") from err
    if not 3 <= len(statement) <= 10000:
        raise InputError("the statement must hold 3 to 10000 characters")


def render(version: str, repository: str, zip_sha256: str, release_date: str, statement: str) -> dict[str, str]:
    """Returns the text of each manifest file, by file name."""
    check_inputs(version, repository, zip_sha256, release_date, statement)
    tag = f"v{version}"
    owner = repository.split("/")[0]
    repo_url = f"https://github.com/{repository}"
    archive_url = f"{repo_url}/releases/download/{tag}/{ARCHIVE}"
    common = f"PackageIdentifier: {quote(IDENTIFIER)}\nPackageVersion: {quote(version)}\n"
    names = file_names()
    version_text = (
        header("version")
        + common
        + f"DefaultLocale: {quote(LOCALE)}\n"
        + f"ManifestType: {quote('version')}\n"
        + f"ManifestVersion: {quote(SCHEMA)}\n"
    )
    installer_text = (
        header("installer")
        + common
        + f"InstallerType: {quote('zip')}\n"
        + f"NestedInstallerType: {quote('portable')}\n"
        + "NestedInstallerFiles:\n"
        + f"- RelativeFilePath: {quote(PROGRAM)}\n"
        + f"  PortableCommandAlias: {quote(COMMAND)}\n"
        + f"UpgradeBehavior: {quote('uninstallPrevious')}\n"
        + "Commands:\n"
        + f"- {quote(COMMAND)}\n"
        + f"ReleaseDate: {quote(release_date)}\n"
        + "Installers:\n"
        + f"- Architecture: {quote('arm64')}\n"
        + f"  InstallerUrl: {quote(archive_url)}\n"
        + f"  InstallerSha256: {quote(zip_sha256.upper())}\n"
        + f"ManifestType: {quote('installer')}\n"
        + f"ManifestVersion: {quote(SCHEMA)}\n"
    )
    locale_text = (
        header("defaultLocale")
        + common
        + f"PackageLocale: {quote(LOCALE)}\n"
        + f"Publisher: {quote(PUBLISHER)}\n"
        + f"PublisherUrl: {quote(f'https://github.com/{owner}')}\n"
        + f"PublisherSupportUrl: {quote(f'{repo_url}/issues')}\n"
        + f"PackageName: {quote(PACKAGE_NAME)}\n"
        + f"PackageUrl: {quote(repo_url)}\n"
        + f"License: {quote(LICENSE)}\n"
        + f"LicenseUrl: {quote(f'{repo_url}/blob/{tag}/LICENSE')}\n"
        + f"Copyright: {quote(COPYRIGHT)}\n"
        + f"ShortDescription: {quote(SHORT_DESCRIPTION)}\n"
        + f"Description: {quote(statement)}\n"
        + f"Moniker: {quote(COMMAND)}\n"
        + "Tags:\n"
        + "".join(f"- {quote(t)}\n" for t in TAGS)
        + f"ReleaseNotesUrl: {quote(f'{repo_url}/releases/tag/{tag}')}\n"
        + f"ManifestType: {quote('defaultLocale')}\n"
        + f"ManifestVersion: {quote(SCHEMA)}\n"
    )
    return {
        names["version"]: version_text,
        names["installer"]: installer_text,
        names["defaultLocale"]: locale_text,
    }


def read_statement(path: Path) -> str:
    """Returns the statement in path on one line."""
    try:
        text = path.read_text(encoding="utf-8")
    except OSError as err:
        raise InputError(f"read the statement {path}: {err.strerror}") from err
    return " ".join(text.split())


def write(out: Path, files: dict[str, str]) -> None:
    out.mkdir(parents=True, exist_ok=True)
    for name, text in files.items():
        (out / name).write_text(text, encoding="utf-8", newline="\n")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        prog="winget_manifest.py", description="Writes the winget manifest of one Spork release."
    )
    parser.add_argument("--version", required=True, help="the release version, without the leading v")
    parser.add_argument("--repository", required=True, help="the GitHub repository, owner/name")
    parser.add_argument("--zip-sha256", required=True, help=f"the SHA-256 of {ARCHIVE}")
    parser.add_argument("--release-date", required=True, help="the release date, YYYY-MM-DD")
    parser.add_argument("--out", required=True, type=Path, help="the folder for the three files")
    parser.add_argument(
        "--statement", type=Path, default=STATEMENT, help="the non-affiliation statement"
    )
    args = parser.parse_args(argv)
    try:
        statement = read_statement(args.statement)
        files = render(args.version, args.repository, args.zip_sha256, args.release_date, statement)
        write(args.out, files)
    except InputError as err:
        print(f"winget_manifest: {err}", file=sys.stderr)
        return 1
    for name in files:
        print(f"wrote {args.out / name}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
