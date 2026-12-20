#!/usr/bin/env python3
"""Writes the release files of Spork: the archive and the checksum file.

The archive is reproducible. Its entries are stored in the order given, under
their base names, with one fixed time and fixed attributes. So the same files
give the same bytes on any machine with the same Python and zlib.

Usage:

  python3 tools/release_files.py zip --epoch <seconds> <archive> <file>...
  python3 tools/release_files.py sums <folder>

"zip" writes <archive> with each <file> at its top level. <seconds> is the
commit time in seconds since 1970 (git log -1 --format=%ct), at 1980 or later,
because a zip file cannot store an earlier time.

"sums" writes <folder>/SHA256SUMS with the SHA-256 of every other file in
<folder>, sorted by name, in the form that "sha256sum -c" reads.

Exit status: 0 when the file is written, 1 when an input is wrong, 2 for a
usage error.
"""

from __future__ import annotations

import argparse
import hashlib
import re
import sys
import time
import zipfile
from pathlib import Path

SUMS = "SHA256SUMS"
# 1980-01-01T00:00:00Z, the earliest time that a zip file can store.
EARLIEST = 315532800
# A release file name has no space and no path, so a line of SHA256SUMS has
# exactly two fields.
NAME = re.compile(r"^[A-Za-z0-9._+-]+$")
# A regular file that all may read and the owner may write.
MODE = 0o100644
# The Unix value of "made by". The attributes in MODE are Unix attributes.
UNIX = 3


class InputError(Exception):
    """An input of the release files is wrong."""


def check_name(name: str) -> None:
    if not NAME.match(name):
        raise InputError(f"{name!r} is not a plain file name")


def write_zip(archive: Path, epoch: int, files: list[Path]) -> None:
    """Writes archive with each file at its top level, in the order given."""
    if epoch < EARLIEST:
        raise InputError(f"the time {epoch} is before 1980, which a zip file cannot store")
    if not files:
        raise InputError("give at least one file")
    stamp = time.gmtime(epoch)[:6]
    names: set[str] = set()
    entries: list[tuple[str, bytes]] = []
    for path in files:
        name = path.name
        check_name(name)
        if name in names:
            raise InputError(f"two files are named {name}")
        if not path.is_file():
            raise InputError(f"there is no file at {path}")
        names.add(name)
        entries.append((name, path.read_bytes()))
    archive.parent.mkdir(parents=True, exist_ok=True)
    with zipfile.ZipFile(archive, "w") as out:
        for name, data in entries:
            info = zipfile.ZipInfo(name, date_time=stamp)
            info.compress_type = zipfile.ZIP_DEFLATED
            info.create_system = UNIX
            info.external_attr = MODE << 16
            out.writestr(info, data, compresslevel=9)


def write_sums(folder: Path) -> Path:
    """Writes folder/SHA256SUMS for every other file in folder and returns its path."""
    if not folder.is_dir():
        raise InputError(f"there is no folder at {folder}")
    lines: list[str] = []
    for path in sorted(folder.iterdir(), key=lambda p: p.name):
        if path.name == SUMS:
            continue
        if not path.is_file():
            raise InputError(f"{path.name} in {folder} is not a file")
        check_name(path.name)
        digest = hashlib.sha256(path.read_bytes()).hexdigest()
        lines.append(f"{digest}  {path.name}\n")
    if not lines:
        raise InputError(f"{folder} holds no files")
    target = folder / SUMS
    target.write_text("".join(lines), encoding="ascii", newline="\n")
    return target


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        prog="release_files.py", description="Writes the release files of Spork."
    )
    commands = parser.add_subparsers(dest="command", required=True)
    zip_command = commands.add_parser("zip", help="write the archive")
    zip_command.add_argument(
        "--epoch", type=int, required=True, help="the commit time in seconds since 1970"
    )
    zip_command.add_argument("archive", type=Path, help="the archive to write")
    zip_command.add_argument("files", type=Path, nargs="+", help="the files to pack")
    sums_command = commands.add_parser("sums", help="write SHA256SUMS")
    sums_command.add_argument("folder", type=Path, help="the folder of the release files")
    args = parser.parse_args(argv)
    try:
        if args.command == "zip":
            write_zip(args.archive, args.epoch, args.files)
            print(f"wrote {args.archive}")
        else:
            print(f"wrote {write_sums(args.folder)}")
    except InputError as err:
        print(f"release_files: {err}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
