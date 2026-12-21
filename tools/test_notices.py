"""Tests of tools/notices.py.

Run from the repository root: python3 -m unittest discover -s tools -p test_notices.py
"""

from __future__ import annotations

import io
import json
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))

import notices  # noqa: E402

HOLDER = "Copyright (c) 2026 Sample Authors"
RIDER = "The Software may not be sold on its own, and these terms apply to every copy."
GPL = "GNU GENERAL PUBLIC LICENSE\nVersion 3, 29 June 2007\n"
DIGEST = "a" * 64


def licence_text(spdx: str, holder: str = HOLDER, name: str = "Sample Project") -> str:
    """Returns a full licence text built from a template of the script, with every optional part."""
    text = notices.TEMPLATES[spdx].replace("{{", "").replace("}}", "")
    text = text.replace("<<name>>", name).replace("<<url>>", "https://example.com/faq")
    return f"{holder}\n\n{text}"


def make_policy(**kwargs) -> notices.Policy:
    """Returns a policy that allows every licence with a template."""
    templates = {i: notices.compile_template(t, i) for i, t in notices.TEMPLATES.items()}
    return notices.Policy(frozenset(notices.TEMPLATES), templates, **kwargs)


POLICY = make_policy()
MIT = licence_text("MIT")
APACHE = licence_text("Apache-2.0", "Copyright 2026 Sample Authors")
BSD3 = licence_text("BSD-3-Clause", "Copyright 2009 Sample Authors.")
OFL = licence_text("OFL-1.1", "Copyright 2020 The Sample Project Authors")
ISC = licence_text("ISC")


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


def unknown(label: str, file_name: str, text: str) -> str:
    """Returns the problem that the script reports for a text that is not an allowed licence."""
    return (
        f"{label}: licence file {file_name} is not exactly the text of an allowed licence "
        f"(normalised sha256 {notices.text_digest(text)})"
    )


class NormaliseTest(unittest.TestCase):
    def test_drops_copyright_lines_markers_rules_case_and_spaces(self) -> None:
        text = "Copyright (c) 2026 Sample Authors\nAll rights reserved.\n-----\n  * One   Rule.\n1. Two\n"
        self.assertEqual(notices.normalise(text), "one rule. two")

    def test_keeps_a_line_that_only_starts_with_the_word_copyright(self) -> None:
        text = "copyright notice, this list of conditions"
        self.assertEqual(notices.normalise(text), text)

    def test_keeps_a_copyright_line_that_states_a_term(self) -> None:
        text = f"{HOLDER}. Commercial use is prohibited."
        self.assertEqual(notices.normalise(text), text.casefold())

    def test_keeps_a_copyright_line_longer_than_400_characters(self) -> None:
        short = "Copyright (c) 2026 " + "x" * 381
        long = "Copyright (c) 2026 " + "x" * 382
        self.assertEqual(len(short), 400)
        self.assertEqual(len(long), 401)
        self.assertEqual(notices.normalise(short), "")
        self.assertEqual(notices.normalise(long), long.casefold())


class TemplateTest(unittest.TestCase):
    def test_every_template_matches_its_own_full_text(self) -> None:
        for spdx in notices.TEMPLATES:
            with self.subTest(spdx=spdx):
                self.assertEqual(notices.identify(licence_text(spdx), POLICY), [spdx])

    def test_optional_parts_may_be_left_out(self) -> None:
        body = notices.TEMPLATES["MIT"].split("\n", 2)[2].replace("{{.}}", ".")
        for title in ("", "MIT License\n\n", "The MIT License (MIT)\n\n"):
            with self.subTest(title=title):
                self.assertEqual(notices.identify(f"{HOLDER}\n\n{title}{body}", POLICY), ["MIT"])

    def test_refuses_a_template_with_broken_optional_parts(self) -> None:
        for text in ("a {{b {{c}} d}}", "a {{b", "a }} b"):
            with self.subTest(text=text):
                with self.assertRaises(notices.InputError):
                    notices.compile_template(text, "Sample-1.0")

    def test_the_licence_of_spork_is_mit(self) -> None:
        self.assertEqual(notices.identify(notices.read_text(notices.LICENSE), POLICY), ["MIT"])


class IdentifyTest(unittest.TestCase):
    def test_an_exact_allowed_text_passes(self) -> None:
        self.assertEqual(notices.identify(MIT, POLICY), ["MIT"])

    def test_other_copyright_lines_pass(self) -> None:
        text = MIT.replace(HOLDER, "Copyright 2019-2024 Other Sample Holders\nCopyright (c) Sample Corporation.")
        self.assertEqual(notices.identify(text, POLICY), ["MIT"])
        self.assertEqual(notices.text_digest(text), notices.text_digest(MIT))

    def test_an_allowed_text_with_a_rider_fails(self) -> None:
        cases = {
            "after": f"{MIT}\n\n{RIDER}\n",
            "before": f"{RIDER}\n\n{MIT}",
            "on the copyright line": MIT.replace(HOLDER, f"{HOLDER}. {RIDER}"),
            "in a variable part": BSD3.replace(
                "Neither the name of Sample Project nor",
                "Neither the name of Sample Project, which must not be sold, nor",
            ),
        }
        for where, text in cases.items():
            with self.subTest(where=where):
                self.assertIsNone(notices.identify(text, POLICY))

    def test_a_name_field_that_states_a_term_fails(self) -> None:
        text = licence_text("BSD-3-Clause", name="X, who also forbids resale,")
        self.assertIsNone(notices.identify(text, POLICY))

    def test_a_name_field_is_bounded_to_sixty_characters(self) -> None:
        sixty = licence_text("BSD-3-Clause", name="Sample " + "a" * 53)
        sixty_one = licence_text("BSD-3-Clause", name="Sample " + "a" * 54)
        self.assertEqual(notices.identify(sixty, POLICY), ["BSD-3-Clause"])
        self.assertIsNone(notices.identify(sixty_one, POLICY))

    def test_a_name_field_refuses_a_sentence_mark(self) -> None:
        text = licence_text("BSD-3-Clause", name="Sample Project; see below")
        self.assertIsNone(notices.identify(text, POLICY))

    def test_an_address_field_is_one_run_without_white_space(self) -> None:
        text = licence_text("Unlicense").replace(
            "refer to https://example.com/faq",
            "refer to https://example.com/faq and resale is forbidden",
        )
        self.assertIsNone(notices.identify(text, POLICY))

    def test_a_copyright_line_of_400_characters_passes_and_401_fails(self) -> None:
        at_limit = "Copyright (c) 2026 " + "x" * 381
        over_limit = "Copyright (c) 2026 " + "x" * 382
        self.assertEqual(notices.identify(MIT.replace(HOLDER, at_limit), POLICY), ["MIT"])
        self.assertIsNone(notices.identify(MIT.replace(HOLDER, over_limit), POLICY))

    def test_a_text_that_differs_by_one_sentence_fails(self) -> None:
        text = MIT.replace(
            "copies or substantial portions of the Software.",
            "copies or substantial portions of the Software that you sell.",
        )
        self.assertNotEqual(text, MIT)
        self.assertIsNone(notices.identify(text, POLICY))

    def test_two_licences_in_one_file_pass_only_as_a_listed_sequence(self) -> None:
        text = f"{MIT}\n\n----\n\n{APACHE}"
        self.assertIsNone(notices.identify(text, POLICY))
        self.assertIsNone(notices.identify(text, make_policy(sequences=(("Apache-2.0", "MIT"),))))
        self.assertEqual(
            notices.identify(text, make_policy(sequences=(("MIT", "Apache-2.0"),))),
            ["MIT", "Apache-2.0"],
        )

    def test_three_licences_in_one_file_pass_only_as_a_listed_sequence(self) -> None:
        text = f"{MIT}\n\n----\n\n{APACHE}\n\n----\n\n{BSD3}"
        three = ("MIT", "Apache-2.0", "BSD-3-Clause")
        self.assertIsNone(notices.identify(text, make_policy(sequences=(("MIT", "Apache-2.0"),))))
        self.assertIsNone(notices.identify(text, make_policy(sequences=(("Apache-2.0", "MIT", "BSD-3-Clause"),))))
        self.assertEqual(notices.identify(text, make_policy(sequences=(three,))), list(three))
        self.assertIsNone(notices.identify(f"{text}\n\n{RIDER}", make_policy(sequences=(three,))))

    def test_a_listed_digest_passes(self) -> None:
        text = MIT.replace("Permission is hereby granted", "Sample Tool\n\nPermission is hereby granted")
        self.assertIsNone(notices.identify(text, POLICY))
        reviewed = make_policy(exact={notices.text_digest(text): ("MIT", "Reviewed sample text.")})
        self.assertEqual(notices.identify(text, reviewed), ["MIT"])

    def test_an_unknown_text_fails(self) -> None:
        self.assertIsNone(notices.identify(GPL, POLICY))
        self.assertIsNone(notices.identify("", POLICY))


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
                self.assertEqual(notices.is_allowed(expression, POLICY.licences), want)


class LoadPolicyTest(unittest.TestCase):
    def load(self, text: str, templates: dict[str, str] | None = None) -> notices.Policy:
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "allowed.txt"
            write(path, text)
            return notices.load_policy(path, notices.TEMPLATES if templates is None else templates)

    def test_reads_every_kind_of_line(self) -> None:
        policy = self.load(
            "# comment\nMIT\nApache-2.0  # trailing comment\n\n"
            "sequence MIT Apache-2.0\n"
            f"exact-text MIT {DIGEST} Reviewed sample text.\n"
            "no-text sample-pkg MIT Ships no file, and its licence asks for none.\n"
        )
        self.assertEqual(policy.licences, frozenset({"MIT", "Apache-2.0"}))
        self.assertEqual(set(policy.templates), {"MIT", "Apache-2.0"})
        self.assertEqual(policy.sequences, (("MIT", "Apache-2.0"),))
        self.assertEqual(policy.exact, {DIGEST: ("MIT", "Reviewed sample text.")})
        self.assertEqual(policy.no_text, {"sample-pkg": ("MIT", "Ships no file, and its licence asks for none.")})

    def test_refuses_a_line_it_cannot_use(self) -> None:
        cases = [
            "MIT sometimes",
            "Unlicense text-optional",
            f"exact-text MIT {DIGEST}",
            f"exact-text MIT {DIGEST}  # the reason sits in a comment",
            "exact-text MIT abc123 Reviewed sample text.",
            f"exact-text GPL-3.0-only {DIGEST} Reviewed sample text.",
            "no-text sample-pkg",
            "no-text sample-pkg MIT",
            "no-text sample-pkg GPL-3.0-only Ships no file.",
            "sequence MIT",
            "sequence MIT GPL-3.0-only",
        ]
        for line in cases:
            with self.subTest(line=line):
                with self.assertRaises(notices.InputError):
                    self.load(f"MIT\nUnlicense\n{line}\n")

    def test_refuses_an_allowed_licence_without_a_template(self) -> None:
        with self.assertRaises(notices.InputError):
            self.load("MIT\nSample-1.0\n")

    def test_the_repository_list_allows_what_spork_ships(self) -> None:
        policy = notices.load_policy(notices.ALLOWED, notices.TEMPLATES)
        for identifier in ("Apache-2.0", "BSD-3-Clause", "MIT", "OFL-1.1", "Unlicense"):
            self.assertIn(identifier, policy.licences)
        self.assertEqual(policy.no_text["wouter"][0], "Unlicense")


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
            found, problems = notices.collect_web(web, POLICY)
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
            found, problems = notices.collect_web(web, POLICY)
        self.assertEqual(found, [])
        self.assertEqual(
            problems,
            ["npm left-pad 1.0.0: licence 'GPL-3.0-only' is not in tools/allowed-licences.txt"],
        )

    def test_needs_a_licence_file_unless_the_package_is_listed_as_no_text(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(
                Path(tmp),
                {
                    "plain": ({"version": "1.0.0", "license": "MIT"}, {}),
                    "free": ({"version": "3.0.0", "license": "Unlicense"}, {}),
                    "loose": ({"version": "2.0.0", "license": "Unlicense"}, {}),
                },
            )
            policy = make_policy(no_text={"free": ("Unlicense", "Ships no file, and its licence asks for none.")})
            found, problems = notices.collect_web(web, policy)
        self.assertEqual([c["name"] for c in found], ["free"])
        self.assertEqual(found[0]["texts"], [])
        self.assertEqual(
            problems,
            [
                "npm loose 2.0.0: ships no licence file, and tools/allowed-licences.txt does not list it as no-text",
                "npm plain 1.0.0: ships no licence file, and tools/allowed-licences.txt does not list it as no-text",
            ],
        )

    def test_a_notice_file_alone_is_not_a_licence_file(self) -> None:
        notice = {"NOTICE": "Sample notice text.\n"}
        entry = {"version": "1.0.0", "license": "Apache-2.0"}
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(Path(tmp), {"sample-notice": (entry, notice)})
            _, problems = notices.collect_web(web, POLICY)
        self.assertEqual(
            problems,
            [
                "npm sample-notice 1.0.0: ships no licence file, and tools/allowed-licences.txt does not list it as no-text"
            ],
        )
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(Path(tmp), {"sample-notice": (entry, notice)})
            policy = make_policy(no_text={"sample-notice": ("Apache-2.0", "Ships a notice only.")})
            found, problems = notices.collect_web(web, policy)
        self.assertEqual(problems, [])
        self.assertEqual([c["name"] for c in found], ["sample-notice"])

    def test_a_no_text_line_holds_only_for_the_licence_that_it_names(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(Path(tmp), {"free": ({"version": "3.0.0", "license": "MIT"}, {})})
            policy = make_policy(no_text={"free": ("Unlicense", "Ships no file, and its licence asks for none.")})
            found, problems = notices.collect_web(web, policy)
        self.assertEqual(found, [])
        self.assertEqual(
            problems,
            ["npm free 3.0.0: declares 'MIT', but tools/allowed-licences.txt lists it as no-text for Unlicense"],
        )

    def test_a_no_text_line_does_not_accept_an_or_expression(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(Path(tmp), {"free": ({"version": "3.0.0", "license": "(MIT OR Unlicense)"}, {})})
            policy = make_policy(no_text={"free": ("Unlicense", "Ships no file, and its licence asks for none.")})
            found, problems = notices.collect_web(web, policy)
        self.assertEqual(found, [])
        self.assertEqual(
            problems,
            ["npm free 3.0.0: declares '(MIT OR Unlicense)', but tools/allowed-licences.txt lists it as no-text for Unlicense"],
        )

    def test_a_notices_file_is_a_notice_file_and_a_similar_name_is_not(self) -> None:
        notice = "Sample notice text.\n"
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(
                Path(tmp),
                {
                    "apache-pkg": ({"version": "1.0.0", "license": "Apache-2.0"}, {"LICENSE": APACHE, "NOTICES.txt": notice}),
                    "mit-pkg": (
                        {"version": "1.0.0", "license": "MIT"},
                        {"LICENSE": MIT, "notices": notice, "noticed.txt": notice},
                    ),
                },
            )
            found, problems = notices.collect_web(web, POLICY)
        self.assertEqual([c["name"] for c in found], ["apache-pkg"])
        self.assertEqual([t["file"] for t in found[0]["texts"]], ["LICENSE", "NOTICES.txt"])
        self.assertEqual(
            problems,
            ["npm mit-pkg 1.0.0: ships notices, but a NOTICE file is accepted only for Apache-2.0"],
        )

    def test_a_notice_file_passes_only_for_apache_2_0(self) -> None:
        notice = "Sample notice text.\n"
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(
                Path(tmp),
                {
                    "apache-pkg": ({"version": "1.0.0", "license": "Apache-2.0"}, {"LICENSE": APACHE, "NOTICE": notice}),
                    "mit-pkg": ({"version": "1.0.0", "license": "MIT"}, {"LICENSE": MIT, "NOTICE.md": notice}),
                },
            )
            found, problems = notices.collect_web(web, POLICY)
        self.assertEqual([c["name"] for c in found], ["apache-pkg"])
        self.assertEqual([t["file"] for t in found[0]["texts"]], ["LICENSE", "NOTICE"])
        self.assertEqual(
            problems,
            ["npm mit-pkg 1.0.0: ships NOTICE.md, but a NOTICE file is accepted only for Apache-2.0"],
        )

    def test_warns_of_a_file_that_it_does_not_read(self) -> None:
        files = {"LICENSE": MIT, "PATENTS": "Sample patent grant.\n", "COPYRIGHT.txt": "Sample Authors\n"}
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(Path(tmp), {"sample": ({"version": "1.0.0", "license": "MIT"}, files)})
            warnings: list[str] = []
            found, problems = notices.collect_web(web, POLICY, warnings)
        self.assertEqual(problems, [])
        self.assertEqual([t["file"] for t in found[0]["texts"]], ["LICENSE"])
        self.assertEqual(
            warnings,
            [
                "npm sample 1.0.0: ships COPYRIGHT.txt, which the check does not read",
                "npm sample 1.0.0: ships PATENTS, which the check does not read",
            ],
        )

    def test_names_a_licence_file_of_another_licence(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(
                Path(tmp),
                {"mixed": ({"version": "1.0.0", "license": "MIT"}, {"LICENSE": APACHE})},
            )
            found, problems = notices.collect_web(web, POLICY)
        self.assertEqual(found, [])
        self.assertEqual(
            problems,
            ["npm mixed 1.0.0: declares 'MIT' but licence file LICENSE is Apache-2.0"],
        )

    def test_names_an_mit_text_with_one_more_clause(self) -> None:
        text = f"{MIT}\n\n{RIDER}\n"
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(
                Path(tmp),
                {"extra": ({"version": "1.0.0", "license": "MIT"}, {"LICENSE": text})},
            )
            found, problems = notices.collect_web(web, POLICY)
        self.assertEqual(found, [])
        self.assertEqual(problems, [unknown("npm extra 1.0.0", "LICENSE", text.strip())])

    def test_names_a_licence_file_that_it_does_not_recognise(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            web = make_web(
                Path(tmp),
                {"unknown": ({"version": "1.0.0", "license": "MIT"}, {"LICENSE": GPL})},
            )
            found, problems = notices.collect_web(web, POLICY)
        self.assertEqual(found, [])
        self.assertEqual(problems, [unknown("npm unknown 1.0.0", "LICENSE", GPL.strip())])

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
            found, problems = notices.collect_web(web, POLICY)
        self.assertEqual(problems, [])
        self.assertEqual(found[0]["licence"], "ISC")
        self.assertEqual(found[0]["texts"][0]["file"], "license")

    def test_stops_when_node_modules_is_missing(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            web = Path(tmp) / "web"
            lock = {"lockfileVersion": 3, "packages": {"node_modules/gone": {"version": "1.0.0"}}}
            write(web / "package-lock.json", json.dumps(lock))
            with self.assertRaises(notices.InputError):
                notices.collect_web(web, POLICY)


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
        self.mod_d = root / "d"
        write(self.mod_d / "LICENSE", MIT)
        write(self.mod_d / "COPYING", GPL)
        self.mod_e = root / "e"
        write(self.mod_e / "README", "A sample module.\n")
        self.mod_f = root / "f"
        write(self.mod_f / "LICENSE", MIT)
        write(self.mod_f / "NOTICE", "Sample notice text.\n")
        self.mod_g = root / "g"
        write(self.mod_g / "LICENSE", APACHE)
        write(self.mod_g / "NOTICE", "Sample notice text.\n")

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
        found, problems = notices.go_components(listing, self.goroot, POLICY)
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

    def test_warns_of_a_file_that_it_does_not_read(self) -> None:
        listing = f"example.com/a\tv0.1.0\t{self.mod_a}\n"
        warnings: list[str] = []
        _, problems = notices.go_components(listing, self.goroot, POLICY, warnings)
        self.assertEqual(problems, [])
        self.assertEqual(warnings, ["go Go standard library: ships PATENTS, which the check does not read"])

    def test_a_notice_file_passes_only_for_apache_2_0(self) -> None:
        listing = f"example.com/f\tv1.0.0\t{self.mod_f}\nexample.com/g\tv1.0.0\t{self.mod_g}\n"
        found, problems = notices.go_components(listing, self.goroot, POLICY)
        self.assertEqual([c["name"] for c in found], ["Go standard library", "example.com/g"])
        self.assertEqual([t["file"] for t in found[1]["texts"]], ["LICENSE", "NOTICE"])
        self.assertEqual(
            problems,
            ["go example.com/f v1.0.0: ships NOTICE, but a NOTICE file is accepted only for Apache-2.0"],
        )

    def test_names_a_module_whose_licence_it_does_not_know(self) -> None:
        listing = f"example.com/c\tv1.0.0\t{self.mod_c}\n"
        found, problems = notices.go_components(listing, self.goroot, POLICY)
        self.assertEqual([c["name"] for c in found], ["Go standard library"])
        self.assertEqual(problems, [unknown("go example.com/c v1.0.0", "LICENSE", GPL.strip())])

    def test_names_a_module_with_a_second_licence_file_that_it_does_not_know(self) -> None:
        listing = f"example.com/d\tv1.0.0\t{self.mod_d}\n"
        found, problems = notices.go_components(listing, self.goroot, POLICY)
        self.assertEqual([c["name"] for c in found], ["Go standard library"])
        self.assertEqual(problems, [unknown("go example.com/d v1.0.0", "COPYING", GPL.strip())])

    def test_names_a_module_without_a_licence_file(self) -> None:
        listing = f"example.com/e\tv1.0.0\t{self.mod_e}\n"
        _, problems = notices.go_components(listing, self.goroot, POLICY)
        self.assertEqual(problems, ["go example.com/e v1.0.0: ships no licence file"])

    def test_names_a_module_whose_licence_is_not_listed(self) -> None:
        policy = notices.Policy(POLICY.licences - {"Apache-2.0"}, POLICY.templates)
        listing = f"example.com/b\tv1.2.0\t{self.mod_b}\n"
        _, problems = notices.go_components(listing, self.goroot, policy)
        self.assertEqual(
            problems,
            ["go example.com/b v1.2.0: licence 'Apache-2.0' is not in tools/allowed-licences.txt"],
        )


class UnusedExceptionsTest(unittest.TestCase):
    def test_names_a_line_that_no_component_uses(self) -> None:
        reviewed = MIT.replace("Permission is hereby granted", "Sample Tool\n\nPermission is hereby granted")
        policy = make_policy(
            no_text={"bare": ("MIT", "Reason."), "gone": ("MIT", "Reason.")},
            exact={notices.text_digest(reviewed): ("MIT", "Reason."), DIGEST: ("MIT", "Reason.")},
        )
        components = [
            notices.component("bare", "1.0.0", "MIT", []),
            {"licence": "MIT", "name": "kept", "texts": [{"file": "LICENSE", "text": reviewed}], "version": "1.0.0"},
            {"licence": "MIT", "name": "noted", "texts": [{"file": "NOTICE", "text": "Sample."}], "version": "1.0.0"},
        ]
        self.assertEqual(
            notices.unused_exceptions(policy, components),
            [
                "tools/allowed-licences.txt: no-text gone names no package that ships without a licence file",
                f"tools/allowed-licences.txt: exact-text MIT {DIGEST} matches no licence file",
            ],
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
        spork = notices.spork_data(self.LICENSE_TEXT, "Sample is independent.", POLICY)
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
        text = self.LICENSE_TEXT.replace(HOLDER, f"{HOLDER}\nCopyright (c) 2026 Other Sample Authors")
        with self.assertRaises(notices.InputError):
            notices.spork_data(text, "S.", POLICY)

    def test_spork_data_needs_exactly_an_allowed_licence(self) -> None:
        with self.assertRaises(notices.InputError):
            notices.spork_data(f"{self.LICENSE_TEXT}\n\n{RIDER}", "S.", POLICY)

    def test_replaces_the_statement_between_the_markers(self) -> None:
        readme = f"# Title\n\n{notices.START}\nold text\n{notices.END}\n"
        self.assertEqual(
            notices.replace_statement(readme, "New text."),
            f"# Title\n\n{notices.START}\nNew text.\n{notices.END}\n",
        )
        with self.assertRaises(notices.InputError):
            notices.replace_statement("# Title\n", "New text.")


class MainTest(unittest.TestCase):
    def run_web(self, packages: dict[str, tuple[dict, dict[str, str]]]) -> tuple[int, str, dict[str, str]]:
        """Runs the web part in a temporary tree. Returns the exit code, stderr and the written files."""
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            web = make_web(root, packages)
            about = web / "src" / "pages" / "about"
            statement = root / "statement.txt"
            licence = root / "LICENSE"
            readme = root / "README.md"
            notice = root / "NOTICE"
            allowed = root / "allowed-licences.txt"
            write(allowed, "MIT\n")
            write(statement, "Sample statement.\n")
            write(licence, MIT)
            write(readme, f"# Sample\n\n{notices.START}\nold\n{notices.END}\n")
            write(about / "notices.go.gen.json", json.dumps({"components": []}))
            outputs = {
                "WEB_JSON": about / "notices.web.gen.json",
                "SPORK_JSON": about / "notices.spork.gen.json",
            }
            err = io.StringIO()
            with mock.patch.multiple(
                notices,
                ALLOWED=allowed,
                STATEMENT=statement,
                LICENSE=licence,
                README=readme,
                NOTICE=notice,
                WEB=web,
                GO_JSON=about / "notices.go.gen.json",
                **outputs,
            ), redirect_stdout(io.StringIO()), redirect_stderr(err):
                code = notices.main(["web"])
            written = {
                "NOTICE": notice.read_text(encoding="utf-8"),
                "README": readme.read_text(encoding="utf-8"),
                **{name: path.read_text(encoding="utf-8") for name, path in outputs.items()},
            }
            return code, err.getvalue(), written

    def test_a_warning_goes_to_stderr_and_leaves_the_outputs_the_same(self) -> None:
        entry = {"version": "1.0.0", "license": "MIT"}
        code, err, plain = self.run_web({"sample": (entry, {"LICENSE": MIT})})
        self.assertEqual((code, err), (0, ""))
        code, err, warned = self.run_web({"sample": (entry, {"LICENSE": MIT, "PATENTS": "Sample patent grant.\n"})})
        self.assertEqual(code, 0)
        self.assertEqual(
            err,
            "notices: warning: npm sample 1.0.0: ships PATENTS, which the check does not read\n",
        )
        self.assertEqual(warned, plain)


if __name__ == "__main__":
    unittest.main()
