"""Tests of tools/release_files.py.

Run from the repository root: python3 -m unittest discover -s tools -p test_release_files.py
"""

from __future__ import annotations

import calendar
import hashlib
import io
import os
import re
import sys
import tarfile
import tempfile
import unittest
import zipfile
from contextlib import redirect_stderr
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import release_files  # noqa: E402

# An even second: a zip file stores the time in steps of two seconds.
EPOCH = calendar.timegm((2026, 3, 4, 5, 6, 8, 0, 0, 0))
# The form of a line of SHA256SUMS that site/lib/html.mjs reads.
SITE_LINE = re.compile(r"^([0-9a-fA-F]{64}) [ *](.+)$")


def make_files(folder: Path, mtime: int) -> list[Path]:
    """Writes three sample files with the given file time and returns their paths."""
    files = []
    for name, data in (
        ("sample.exe", b"MZ sample program"),
        ("LICENSE", b"Sample licence\n"),
        ("NOTICE", b"Sample notice\n"),
    ):
        path = folder / name
        path.write_bytes(data)
        os.utime(path, (mtime, mtime))
        files.append(path)
    return files


class ZipTest(unittest.TestCase):
    def test_same_files_give_same_bytes(self) -> None:
        with tempfile.TemporaryDirectory() as a, tempfile.TemporaryDirectory() as b:
            first = Path(a) / "out" / "sample.zip"
            second = Path(b) / "out" / "sample.zip"
            release_files.write_zip(first, EPOCH, make_files(Path(a), 1_000_000_000))
            release_files.write_zip(second, EPOCH, make_files(Path(b), 1_500_000_000))
            self.assertEqual(first.read_bytes(), second.read_bytes())

    def test_entries(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            files = make_files(folder, 1_000_000_000)
            archive = folder / "out" / "sample.zip"
            release_files.write_zip(archive, EPOCH, files)
            with zipfile.ZipFile(archive) as zf:
                infos = zf.infolist()
                self.assertEqual([i.filename for i in infos], ["sample.exe", "LICENSE", "NOTICE"])
                for info, path in zip(infos, files):
                    self.assertEqual(info.date_time, (2026, 3, 4, 5, 6, 8))
                    self.assertEqual(info.compress_type, zipfile.ZIP_DEFLATED)
                    self.assertEqual(info.external_attr >> 16, 0o100644)
                    self.assertEqual(zf.read(info), path.read_bytes())
                self.assertIsNone(zf.testzip())

    def test_refuses_a_time_before_1980(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            files = make_files(Path(tmp), 1_000_000_000)
            with self.assertRaises(release_files.InputError):
                release_files.write_zip(Path(tmp) / "sample.zip", 0, files)

    def test_refuses_two_files_with_one_name(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            files = make_files(folder, 1_000_000_000)
            other = folder / "other"
            other.mkdir()
            (other / "LICENSE").write_bytes(b"Other licence\n")
            with self.assertRaises(release_files.InputError):
                release_files.write_zip(folder / "sample.zip", EPOCH, [*files, other / "LICENSE"])

    def test_refuses_a_missing_file(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            with self.assertRaises(release_files.InputError):
                release_files.write_zip(Path(tmp) / "sample.zip", EPOCH, [Path(tmp) / "absent.exe"])

    def test_refuses_a_name_with_a_space(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "sample file.exe"
            path.write_bytes(b"MZ")
            with self.assertRaises(release_files.InputError):
                release_files.write_zip(Path(tmp) / "sample.zip", EPOCH, [path])


class TarTest(unittest.TestCase):
    def test_same_files_give_same_bytes(self) -> None:
        with tempfile.TemporaryDirectory() as a, tempfile.TemporaryDirectory() as b:
            first = Path(a) / "out" / "a.tar.gz"
            second = Path(b) / "out" / "b.tar.gz"
            program_a, *others_a = make_files(Path(a), 1_000_000_000)
            program_b, *others_b = make_files(Path(b), 1_500_000_000)
            release_files.write_tar_gz(first, EPOCH, program_a, others_a)
            release_files.write_tar_gz(second, EPOCH, program_b, others_b)
            self.assertEqual(first.read_bytes(), second.read_bytes())

    def test_gzip_header_holds_no_time_and_no_name(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            program, *others = make_files(Path(tmp), 1_000_000_000)
            archive = Path(tmp) / "out" / "sample.tar.gz"
            release_files.write_tar_gz(archive, EPOCH, program, others)
            header = archive.read_bytes()[:8]
            self.assertEqual(header[:3], b"\x1f\x8b\x08")
            self.assertEqual(header[3], 0)
            self.assertEqual(header[4:8], b"\x00\x00\x00\x00")

    def test_entries(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            files = make_files(folder, 1_000_000_000)
            archive = folder / "out" / "sample.tar.gz"
            release_files.write_tar_gz(archive, EPOCH, files[0], files[1:])
            with tarfile.open(archive, "r:gz") as tf:
                members = tf.getmembers()
                self.assertEqual([m.name for m in members], ["sample.exe", "LICENSE", "NOTICE"])
                self.assertEqual([m.mode for m in members], [0o755, 0o644, 0o644])
                for member, path in zip(members, files):
                    self.assertEqual(member.mtime, EPOCH)
                    self.assertEqual((member.uid, member.gid), (0, 0))
                    self.assertEqual((member.uname, member.gname), ("", ""))
                    self.assertTrue(member.isreg())
                    extracted = tf.extractfile(member)
                    assert extracted is not None
                    self.assertEqual(extracted.read(), path.read_bytes())

    def test_refuses_a_time_before_1970(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            program, *others = make_files(Path(tmp), 1_000_000_000)
            with self.assertRaises(release_files.InputError):
                release_files.write_tar_gz(Path(tmp) / "sample.tar.gz", -1, program, others)

    def test_refuses_two_files_with_one_name(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            program, *others = make_files(folder, 1_000_000_000)
            other = folder / "other"
            other.mkdir()
            (other / "LICENSE").write_bytes(b"Other licence\n")
            with self.assertRaises(release_files.InputError):
                release_files.write_tar_gz(
                    folder / "sample.tar.gz", EPOCH, program, [*others, other / "LICENSE"]
                )

    def test_refuses_a_missing_file(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            program, *_ = make_files(Path(tmp), 1_000_000_000)
            with self.assertRaises(release_files.InputError):
                release_files.write_tar_gz(
                    Path(tmp) / "sample.tar.gz", EPOCH, program, [Path(tmp) / "absent.txt"]
                )


class SumsTest(unittest.TestCase):
    def test_lines(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            (folder / "b.zip").write_bytes(b"archive")
            (folder / "a.json").write_bytes(b"{}")
            (folder / "SHA256SUMS").write_text("stale\n", encoding="ascii")
            target = release_files.write_sums(folder)
            self.assertEqual(target, folder / "SHA256SUMS")
            raw = target.read_bytes()
            self.assertNotIn(b"\r", raw)
            lines = raw.decode("ascii").splitlines()
            self.assertEqual(
                lines,
                [
                    f"{hashlib.sha256(b'{}').hexdigest()}  a.json",
                    f"{hashlib.sha256(b'archive').hexdigest()}  b.zip",
                ],
            )
            for line in lines:
                self.assertRegex(line, SITE_LINE)

    def test_refuses_a_folder_inside(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            (folder / "a.zip").write_bytes(b"archive")
            (folder / "inner").mkdir()
            with self.assertRaises(release_files.InputError):
                release_files.write_sums(folder)

    def test_refuses_an_empty_folder(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            with self.assertRaises(release_files.InputError):
                release_files.write_sums(Path(tmp))


class MainTest(unittest.TestCase):
    def test_zip_then_sums(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            files = make_files(folder, 1_000_000_000)
            out = folder / "out"
            code = release_files.main(
                ["zip", "--epoch", str(EPOCH), str(out / "sample.zip"), *map(str, files)]
            )
            self.assertEqual(code, 0)
            self.assertEqual(release_files.main(["sums", str(out)]), 0)
            sums = (out / "SHA256SUMS").read_text(encoding="ascii")
            self.assertTrue(sums.endswith("  sample.zip\n"))

    def test_tar_then_sums(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            files = make_files(folder, 1_000_000_000)
            zipped = release_files.main(
                [
                    "zip",
                    "--epoch",
                    str(EPOCH),
                    str(folder / "zipped" / "sample.zip"),
                    *map(str, files),
                ]
            )
            self.assertEqual(zipped, 0)
            out = folder / "out"
            code = release_files.main(
                [
                    "tar",
                    "--epoch",
                    str(EPOCH),
                    "--program",
                    str(files[0]),
                    str(out / "sample.tar.gz"),
                    *map(str, files[1:]),
                ]
            )
            self.assertEqual(code, 0)
            self.assertEqual(release_files.main(["sums", str(out)]), 0)
            sums = (out / "SHA256SUMS").read_text(encoding="ascii")
            self.assertTrue(sums.endswith("  sample.tar.gz\n"))

    def test_wrong_input_exits_1(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            stderr = io.StringIO()
            with redirect_stderr(stderr):
                code = release_files.main(["sums", str(Path(tmp) / "absent")])
            self.assertEqual(code, 1)
            self.assertIn("release_files:", stderr.getvalue())


if __name__ == "__main__":
    unittest.main()
