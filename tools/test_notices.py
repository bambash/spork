"""Tests of tools/notices.py.

Run from the repository root: python3 -m unittest discover -s tools -p test_notices.py
"""

from __future__ import annotations

import json
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import notices  # noqa: E402

MIT = (
    "MIT License\n\nCopyright (c) 2026 Sample Authors\n\n"
    "Permission is hereby granted, free of charge, to any person obtaining a copy\n"
    "of this software and associated documentation files.\n"
)
APACHE = "                Apache License\n          Version 2.0, January 2004\n"
BSD3 = (
    "Copyright 2009 Sample Authors.\n\n"
    "Redistribution and use in source and binary forms, with or without\n"
    "modification, are permitted.\n\n"
    "   * Neither the name of Sample nor the names of its contributors may be used.\n"
)
BSD2 = (
    "Copyright 2009 Sample Authors.\n\n"
    "Redistribution and use in source and binary forms, with or without\n"
    "modification, are permitted.\n"
)
OFL = (
    "Copyright 2020 The Sample Project Authors\n\n"
    "This Font Software is licensed under the SIL Open Font License, Version 1.1.\n"
)
UNLICENSE = "This is free and unencumbered software released into the public domain.\n"
ISC = (
    "Permission to use, copy, modify, and/or distribute this software for any purpose\n"
    "with or without fee is hereby granted.\n"
)
GPL = "GNU GENERAL PUBLIC LICENSE\nVersion 3, 29 June 2007\n"

ALLOWED = {
    "Apache-2.0": False,
    "BSD-2-Clause": False,
    "BSD-3-Clause": False,
    "ISC": False,
    "MIT": False,
    "OFL-1.1": False,
    "Unlicense": True,
}


def write(path: Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


def make_web(root: Path, packages: dict[str, tuple[dict, dict[str, str]]]) -> Path:
    """Writes a lockfile and node_modules. Each package: (lock entry, files by name)."""
    web = root / "web"
    lock = {"lockfileVersion": 3, "packages": {"": {"name": "sample"}}}
    for name, (entry, files) in packages.items():
        key = f"node_modules/{name}"
        lock["packages"][key] = entry
        (web / key).mkdir(parents=True, exist_ok=True)
        for file_name, text in files.items():
            write(web / key / file_name, text)
    write(web / "package-lock.json", json.dumps(lock))
    return web


class ClassifyTest(unittest.TestCase):
    def test_knows_the_permissive_licences(self) -> None:
        cases = [
            (MIT, "MIT"),
            (APACHE, "Apache-2.0"),
            (BSD3, "BSD-3-Clause"),
            (BSD2, "BSD-2-Clause"),
            (OFL, "OFL-1.1"),
            (UNLICENSE, "Unlicense"),
            (ISC, "ISC"),
        ]
        for text, want in cases:
            with self.subTest(want=want):
                self.assertEqual(notices.classify(text), want)

    def test_returns_none_for_a_text_it_does_not_know(self) -> None:
        self.assertIsNone(notices.classify(GPL))


class ExpressionTest(unittest.TestCase):
    def test_allows_only_listed_identifiers(self) -> None:
        cases = [
            ("MIT", True),
            ("GPL-3.0-only", False),
            ("(MIT OR GPL-3.0-only)", True),
            ("MIT AND GPL-3.0-only", False),
            ("MIT AND Apache-2.0", True),
            ("GPL-2.0-only WITH Classpath-exception-2.0", False),
        ]
        for expression, want in cases:
            with self.subTest(expression=expression):
                self.assertEqual(notices.is_allowed(expression, ALLOWED), want)

    def test_needs_a_text_unless_the_licence_is_text_optional(self) -> None:
        self.assertTrue(notices.needs_text("MIT", ALLOWED))
        self.assertFalse(notices.needs_text("Unlicense", ALLOWED))
        self.assertFalse(notices.needs_text("(Unlicense OR MIT)", ALLOWED))


class LoadAllowedTest(unittest.TestCase):
    def test_reads_identifiers_and_the_optional_flag(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "allowed.txt"
            write(path, "# comment\nMIT\n\nUnlicense text-optional  # public domain\n")
            self.assertEqual(notices.load_allowed(path), {"MIT": False, "Unlicense": True})

    def test_refuses_an_unknown_flag(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "allowed.txt"
            write(path, "MIT sometimes\n")
            with self.assertRaises(notices.InputError):
                notices.load_allowed(path)

    def test_the_repository_list_allows_what_spork_ships(self) -> None:
        allowed = notices.load_allowed(notices.ALLOWED)
        for identifier in ("Apache-2.0", "BSD-3-Clause", "MIT", "OFL-1.1", "Unlicense"):
            self.assertIn(identifier, allowed)
        self.assertTrue(allowed["Unlicense"])


class CollectWebTest(unittest.TestCase):
    def test_lists_production_packages_sorted_and_skips_development_ones(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(
                Path(tmp),
                {
                    "b-pkg": ({"version": "2.0.0", "license": "MIT"}, {"LICENSE": MIT}),
                    "a-font": ({"version": "1.0.0", "license": "OFL-1.1"}, {"LICENSE": OFL}),
                    "dev-tool": ({"version": "1.0.0", "license": "GPL-3.0-only", "dev": True}, {}),
                },
            )
            found, problems = notices.collect_web(web, ALLOWED)
        self.assertEqual(problems, [])
        self.assertEqual([c["name"] for c in found], ["a-font", "b-pkg"])
        self.assertEqual(found[0]["licence"], "OFL-1.1")
        self.assertEqual(found[0]["texts"][0]["file"], "LICENSE")
        self.assertIn("SIL Open Font License", found[0]["texts"][0]["text"])

    def test_names_a_package_with_an_unlisted_licence(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(
                Path(tmp),
                {"left-pad": ({"version": "1.0.0", "license": "GPL-3.0-only"}, {"LICENSE": GPL})},
            )
            found, problems = notices.collect_web(web, ALLOWED)
        self.assertEqual(found, [])
        self.assertEqual(
            problems,
            ["npm left-pad 1.0.0: licence 'GPL-3.0-only' is not in tools/allowed-licences.txt"],
        )

    def test_needs_a_licence_file_unless_the_licence_is_text_optional(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(
                Path(tmp),
                {
                    "plain": ({"version": "1.0.0", "license": "MIT"}, {}),
                    "free": ({"version": "3.0.0", "license": "Unlicense"}, {}),
                },
            )
            found, problems = notices.collect_web(web, ALLOWED)
        self.assertEqual([c["name"] for c in found], ["free"])
        self.assertEqual(found[0]["texts"], [])
        self.assertEqual(
            problems, ["npm plain 1.0.0: ships no licence file, and MIT asks for its text"]
        )

    def test_names_a_licence_file_of_another_licence(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(
                Path(tmp),
                {"mixed": ({"version": "1.0.0", "license": "MIT"}, {"LICENSE": APACHE})},
            )
            found, problems = notices.collect_web(web, ALLOWED)
        self.assertEqual(found, [])
        self.assertEqual(
            problems,
            ["npm mixed 1.0.0: declares 'MIT' but licence file LICENSE is Apache-2.0"],
        )

    def test_names_a_licence_file_that_it_does_not_recognise(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(
                Path(tmp),
                {"unknown": ({"version": "1.0.0", "license": "MIT"}, {"LICENSE": GPL})},
            )
            found, problems = notices.collect_web(web, ALLOWED)
        self.assertEqual(found, [])
        self.assertEqual(
            problems,
            ["npm unknown 1.0.0: licence file LICENSE is not a licence text that tools/notices.py recognises"],
        )

    def test_reads_the_licence_from_package_json_when_the_lockfile_has_none(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(
                Path(tmp),
                {
                    "quiet": (
                        {"version": "1.0.0"},
                        {"package.json": json.dumps({"license": "ISC"}), "license": ISC},
                    )
                },
            )
            found, problems = notices.collect_web(web, ALLOWED)
        self.assertEqual(problems, [])
        self.assertEqual(found[0]["licence"], "ISC")
        self.assertEqual(found[0]["texts"][0]["file"], "license")

    def test_stops_when_node_modules_is_missing(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            web = Path(tmp) / "web"
            lock = {"lockfileVersion": 3, "packages": {"node_modules/gone": {"version": "1.0.0"}}}
            write(web / "package-lock.json", json.dumps(lock))
            with self.assertRaises(notices.InputError):
                notices.collect_web(web, ALLOWED)


class GoComponentsTest(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        root = Path(self.tmp.name)
        self.goroot = root / "goroot"
        write(self.goroot / "LICENSE", BSD3)
        write(self.goroot / "PATENTS", "Additional IP Rights Grant\n")
        self.mod_a = root / "a"
        write(self.mod_a / "LICENSE", MIT)
        self.mod_b = root / "b"
        write(self.mod_b / "LICENSE.txt", APACHE)
        self.mod_c = root / "c"
        write(self.mod_c / "LICENSE", GPL)

    def tearDown(self) -> None:
        self.tmp.cleanup()

    def test_lists_the_modules_and_the_standard_library(self) -> None:
        listing = "\n".join(
            [
                "",
                f"example.com/b\tv1.2.0\t{self.mod_b}",
                f"example.com/a\tv0.1.0\t{self.mod_a}",
                "",
                f"example.com/a\tv0.1.0\t{self.mod_a}",
            ]
        )
        found, problems = notices.go_components(listing, self.goroot, ALLOWED)
        self.assertEqual(problems, [])
        self.assertEqual(
            [(c["name"], c["version"], c["licence"]) for c in found],
            [
                ("Go standard library", "", "BSD-3-Clause"),
                ("example.com/a", "v0.1.0", "MIT"),
                ("example.com/b", "v1.2.0", "Apache-2.0"),
            ],
        )
        self.assertEqual([t["file"] for t in found[0]["texts"]], ["LICENSE"])

    def test_names_a_module_whose_licence_it_does_not_know(self) -> None:
        listing = f"example.com/c\tv1.0.0\t{self.mod_c}\n"
        found, problems = notices.go_components(listing, self.goroot, ALLOWED)
        self.assertEqual([c["name"] for c in found], ["Go standard library"])
        self.assertEqual(
            problems,
            ["go example.com/c v1.0.0: no licence file that tools/notices.py recognises"],
        )

    def test_names_a_module_whose_licence_is_not_listed(self) -> None:
        allowed = {k: v for k, v in ALLOWED.items() if k != "Apache-2.0"}
        listing = f"example.com/b\tv1.2.0\t{self.mod_b}\n"
        _, problems = notices.go_components(listing, self.goroot, allowed)
        self.assertEqual(
            problems,
            ["go example.com/b v1.2.0: licence 'Apache-2.0' is not in tools/allowed-licences.txt"],
        )


class RenderTest(unittest.TestCase):
    LICENSE_TEXT = MIT.strip()

    def components(self) -> tuple[list[dict], list[dict]]:
        go = [{"licence": "MIT", "name": "example.com/a", "texts": [{"file": "LICENSE", "text": "A text"}], "version": "v0.1.0"}]
        web = [{"licence": "Unlicense", "name": "free", "texts": [], "version": "3.0.0"}]
        return go, web

    def test_json_is_stable(self) -> None:
        go, _ = self.components()
        first = notices.render_json({"components": go})
        self.assertEqual(first, notices.render_json({"components": go}))
        self.assertTrue(first.endswith("}\n"))
        self.assertLess(first.index('"licence"'), first.index('"name"'))

    def test_notice_holds_the_licence_the_statement_and_every_component(self) -> None:
        go, web = self.components()
        spork = notices.spork_data(self.LICENSE_TEXT, "Sample is independent.")
        text = notices.render_notice(spork, go, web)
        self.assertTrue(text.startswith("Spork\nCopyright (c) 2026 Sample Authors\n"))
        self.assertIn("Spork is under the MIT licence.", text)
        self.assertIn("Sample is independent.", text)
        self.assertIn("example.com/a v0.1.0\nLicence: MIT\n\n--- LICENSE ---\n\nA text", text)
        self.assertIn("free 3.0.0\nLicence: Unlicense\n\n" + notices.NO_TEXT, text)
        self.assertTrue(text.endswith("\n"))
        self.assertFalse(text.endswith("\n\n"))
        self.assertEqual(text, notices.render_notice(spork, go, web))

    def test_spork_data_needs_one_copyright_line(self) -> None:
        with self.assertRaises(notices.InputError):
            notices.spork_data(self.LICENSE_TEXT.replace("Copyright", "Held"), "S.")

    def test_replaces_the_statement_between_the_markers(self) -> None:
        readme = f"# Title\n\n{notices.START}\nold text\n{notices.END}\n"
        self.assertEqual(
            notices.replace_statement(readme, "New text."),
            f"# Title\n\n{notices.START}\nNew text.\n{notices.END}\n",
        )
        with self.assertRaises(notices.InputError):
            notices.replace_statement("# Title\n", "New text.")


if __name__ == "__main__":
    unittest.main()
