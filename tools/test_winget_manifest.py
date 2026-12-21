"""Tests of tools/winget_manifest.py.

Run from the repository root: python3 -m unittest discover -s tools -p test_winget_manifest.py
"""

from __future__ import annotations

import io
import json
import re
import sys
import tempfile
import unittest
from contextlib import redirect_stderr
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import winget_manifest  # noqa: E402

STATEMENT = "Sample is an independent project. It is not affiliated with anyone."
SHA = "ab" * 32
VERSION_FILE = "bambash.Spork.yaml"
INSTALLER_FILE = "bambash.Spork.installer.yaml"
LOCALE_FILE = "bambash.Spork.locale.en-US.yaml"
# A key with a quoted value, at the top level or inside a list item.
FIELD = re.compile(r'^(?:- |  )?([A-Za-z0-9]+): (".*")$')
# A list item that is only a quoted value.
ITEM = re.compile(r'^- (".*")$')
# The schema line: the manifest type and the schema version.
SCHEMA_LINE = re.compile(
    r"# yaml-language-server: \$schema=https://aka\.ms/winget-manifest\.([A-Za-z]+)\.([0-9.]+)\.schema\.json"
)
# A key that opens a list.
OPENER = re.compile(r"^[A-Za-z0-9]+:$")


def render(**changes: str) -> dict[str, str]:
    args = {
        "version": "1.2.3",
        "repository": "sample-owner/sample",
        "zip_sha256": SHA,
        "release_date": "2026-03-04",
        "statement": STATEMENT,
    }
    args.update(changes)
    return winget_manifest.render(**args)


def fields(text: str) -> dict[str, str]:
    """Returns the first value of each key in text."""
    found: dict[str, str] = {}
    for line in text.splitlines():
        match = FIELD.match(line)
        if match:
            found.setdefault(match.group(1), json.loads(match.group(2)))
    return found


class RenderTest(unittest.TestCase):
    def test_file_names(self) -> None:
        self.assertEqual(set(render()), {VERSION_FILE, INSTALLER_FILE, LOCALE_FILE})

    def test_every_value_is_a_quoted_string(self) -> None:
        for name, text in render().items():
            for line in text.splitlines():
                if line == "" or line.startswith("#"):
                    continue
                field = FIELD.match(line)
                item = ITEM.match(line)
                self.assertTrue(field or item or OPENER.match(line), f"{name}: {line}")
                if field:
                    json.loads(field.group(2))
                if item:
                    json.loads(item.group(1))

    def test_common_fields(self) -> None:
        kinds = {VERSION_FILE: "version", INSTALLER_FILE: "installer", LOCALE_FILE: "defaultLocale"}
        for name, text in render().items():
            values = fields(text)
            self.assertEqual(values["PackageIdentifier"], "bambash.Spork")
            self.assertEqual(values["PackageVersion"], "1.2.3")
            self.assertEqual(values["ManifestType"], kinds[name])
            self.assertEqual(values["ManifestVersion"], "1.12.0")
            first = text.splitlines()[0]
            self.assertEqual(
                first,
                "# yaml-language-server: $schema=https://aka.ms/winget-manifest."
                f"{kinds[name]}.1.12.0.schema.json",
            )
            self.assertTrue(text.endswith("\n"))

    def test_schema_line_names_the_manifest_type_of_its_file(self) -> None:
        for name, text in render().items():
            with self.subTest(name=name):
                schema = SCHEMA_LINE.fullmatch(text.splitlines()[0])
                self.assertIsNotNone(schema, text.splitlines()[0])
                self.assertEqual(schema.group(1), fields(text)["ManifestType"])
                self.assertEqual(schema.group(2), fields(text)["ManifestVersion"])

    def test_version_file(self) -> None:
        self.assertEqual(fields(render()[VERSION_FILE])["DefaultLocale"], "en-US")

    def test_installer_file(self) -> None:
        values = fields(render()[INSTALLER_FILE])
        self.assertEqual(values["InstallerType"], "zip")
        self.assertEqual(values["NestedInstallerType"], "portable")
        self.assertEqual(values["RelativeFilePath"], "spork.exe")
        self.assertEqual(values["PortableCommandAlias"], "spork")
        self.assertEqual(values["Architecture"], "arm64")
        self.assertEqual(
            values["InstallerUrl"],
            "https://github.com/sample-owner/sample/releases/download/v1.2.3/spork-windows-arm64.zip",
        )
        self.assertEqual(values["InstallerSha256"], SHA.upper())
        self.assertEqual(values["ReleaseDate"], "2026-03-04")

    def test_locale_file(self) -> None:
        values = fields(render()[LOCALE_FILE])
        self.assertEqual(values["PackageLocale"], "en-US")
        self.assertEqual(values["PackageName"], "Spork")
        self.assertEqual(values["License"], "MIT")
        self.assertEqual(values["LicenseUrl"], "https://github.com/sample-owner/sample/blob/v1.2.3/LICENSE")
        self.assertEqual(values["PublisherUrl"], "https://github.com/sample-owner")
        self.assertEqual(values["Description"], STATEMENT)
        self.assertLessEqual(len(values["ShortDescription"]), 256)

    def test_pre_release_version(self) -> None:
        values = fields(render(version="0.1.0-rc.1")[INSTALLER_FILE])
        self.assertIn("/download/v0.1.0-rc.1/", values["InstallerUrl"])

    def test_same_inputs_give_same_text(self) -> None:
        self.assertEqual(render(), render())

    def test_refuses_wrong_inputs(self) -> None:
        cases = [
            ("version", "1.2"),
            ("version", "v1.2.3"),
            ("repository", "sample"),
            ("repository", "sample-owner/sample/extra"),
            ("zip_sha256", "ab" * 31),
            ("zip_sha256", "zz" * 32),
            ("release_date", "2026-13-01"),
            ("release_date", "20260304"),
            ("statement", "ab"),
        ]
        for key, value in cases:
            with self.subTest(key=key, value=value):
                with self.assertRaises(winget_manifest.InputError):
                    render(**{key: value})


class MainTest(unittest.TestCase):
    def test_writes_the_files(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp)
            statement = folder / "statement.txt"
            statement.write_text("Sample is an independent\nproject.\n", encoding="utf-8")
            out = folder / "out"
            code = winget_manifest.main(
                [
                    "--version", "1.2.3",
                    "--repository", "sample-owner/sample",
                    "--zip-sha256", SHA,
                    "--release-date", "2026-03-04",
                    "--out", str(out),
                    "--statement", str(statement),
                ]
            )
            self.assertEqual(code, 0)
            self.assertEqual(
                sorted(p.name for p in out.iterdir()),
                sorted([VERSION_FILE, INSTALLER_FILE, LOCALE_FILE]),
            )
            locale = (out / LOCALE_FILE).read_bytes()
            self.assertNotIn(b"\r", locale)
            self.assertEqual(
                fields(locale.decode("utf-8"))["Description"], "Sample is an independent project."
            )

    def test_missing_statement_exits_1(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            stderr = io.StringIO()
            with redirect_stderr(stderr):
                code = winget_manifest.main(
                    [
                        "--version", "1.2.3",
                        "--repository", "sample-owner/sample",
                        "--zip-sha256", SHA,
                        "--release-date", "2026-03-04",
                        "--out", str(Path(tmp) / "out"),
                        "--statement", str(Path(tmp) / "absent.txt"),
                    ]
                )
            self.assertEqual(code, 1)
            self.assertIn("winget_manifest:", stderr.getvalue())


if __name__ == "__main__":
    unittest.main()
