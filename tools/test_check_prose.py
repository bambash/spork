"""Tests of tools/check_prose.py.

Run from the repository root: python3 -m unittest discover -s tools -p test_check_prose.py
"""

from __future__ import annotations

import io
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from contextlib import redirect_stdout
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import check_prose  # noqa: E402

RULES = {
    "banned_phrases": ["simply", "unlock", "in order to"],
    "banned_patterns": [r"\bnot (?:just|only|merely)\b[^.]*\bbut\b"],
    "em_dash": False,
    "max_sentences": 3,
    "heading_names": ["Spork", "Hugging Face", "Basalt"],
}


def problems(text: str, rules: dict | None = None) -> list[str]:
    """Returns the problems of an invented page."""
    return check_prose.check_text("page.md", text, rules or RULES)


class BannedPhraseTest(unittest.TestCase):
    def test_fails_a_banned_phrase(self) -> None:
        got = problems("# Start\n\nSpork can simply run.\n")
        self.assertEqual(len(got), 1)
        self.assertIn('page.md:3: the banned phrase "simply"', got[0])

    def test_passes_a_phrase_without_the_banned_word(self) -> None:
        self.assertEqual(problems("# Start\n\nSpork runs on the machine.\n"), [])

    def test_matches_without_case(self) -> None:
        self.assertEqual(len(problems("# Start\n\nSIMPLY run it.\n")), 1)

    def test_matches_a_phrase_across_a_line_break(self) -> None:
        self.assertEqual(len(problems("# Start\n\nRun it in\norder to start.\n")), 1)

    def test_ignores_a_phrase_inside_a_longer_word(self) -> None:
        self.assertEqual(problems("# Start\n\nThe oversimply made tool is unlocked.\n"), [])

    def test_ignores_a_phrase_in_a_code_span(self) -> None:
        self.assertEqual(problems("# Start\n\nRun `spork simply` now.\n"), [])

    def test_ignores_a_phrase_in_a_code_block(self) -> None:
        text = "# Start\n\n```sh\nspork simply run\n```\n\n    spork unlock\n"
        self.assertEqual(problems(text), [])

    def test_ignores_a_phrase_in_an_html_comment(self) -> None:
        self.assertEqual(problems("# Start\n\n<!-- simply\nunlock -->\nSpork runs.\n"), [])

    def test_ignores_a_phrase_in_a_link_target(self) -> None:
        self.assertEqual(problems("# Start\n\n[Spork](https://example.invalid/simply)\n"), [])

    def test_fails_a_banned_pattern_in_one_sentence(self) -> None:
        got = problems("# Start\n\nSpork is not only fast but small.\n")
        self.assertEqual(len(got), 1)
        self.assertIn("the banned pattern", got[0])

    def test_passes_a_pattern_that_spans_two_sentences(self) -> None:
        self.assertEqual(problems("# Start\n\nSpork is not only fast. It is small but calm.\n"), [])


class EmDashTest(unittest.TestCase):
    def test_fails_an_em_dash_when_the_rules_forbid_it(self) -> None:
        got = problems("# Start\n\nSpork runs \u2014 quietly.\n")
        self.assertEqual(len(got), 1)
        self.assertIn("page.md:3: an em dash", got[0])

    def test_passes_an_em_dash_when_the_rules_allow_it(self) -> None:
        rules = dict(RULES, em_dash=True)
        self.assertEqual(problems("# Start\n\nSpork runs \u2014 quietly.\n", rules), [])

    def test_ignores_an_em_dash_in_code(self) -> None:
        self.assertEqual(problems("# Start\n\n`a \u2014 b`\n\n```\na \u2014 b\n```\n"), [])


class SentenceLimitTest(unittest.TestCase):
    def test_passes_a_paragraph_of_three_sentences(self) -> None:
        self.assertEqual(problems("# Start\n\nOne. Two here. Three here.\n"), [])

    def test_fails_a_paragraph_of_four_sentences(self) -> None:
        got = problems("# Start\n\nOne here. Two here. Three here. Four here.\n")
        self.assertEqual(got, ["page.md:3: a paragraph has 4 sentences; the limit is 3"])

    def test_counts_the_sentences_of_a_block_quote(self) -> None:
        got = problems("# Start\n\n> One here. Two here. Three here. Four here.\n")
        self.assertEqual(len(got), 1)

    def test_a_block_quote_marker_line_is_not_a_paragraph(self) -> None:
        self.assertEqual(problems("# Start\n\n>\n> One here.\n>\n"), [])

    def test_does_not_count_the_periods_of_abbreviations(self) -> None:
        text = "# Start\n\nUse a tool, e.g. the CLI, i.e. the command, etc. Then wait. Then stop.\n"
        self.assertEqual(problems(text), [])
        got = check_prose.sentences("Use a tool, e.g. the CLI, i.e. the command, etc. Then wait.")
        self.assertEqual(got, ["Use a tool, e.g. the CLI, i.e. the command, etc. Then wait."])

    def test_does_not_count_a_version_or_a_file_name(self) -> None:
        got = check_prose.sentences("Go 1.26 reads config.toml. Use go 1.26.1 here. Stop.")
        self.assertEqual(len(got), 3)

    def test_a_code_span_is_not_a_period(self) -> None:
        text = "# Start\n\nRun `spork.exe. Stop. Go.` now. Then `spork` again. Done.\n"
        self.assertEqual(problems(text), [])

    def test_counts_a_list_item(self) -> None:
        got = problems("# Start\n\n- One here. Two here. Three here. Four here.\n")
        self.assertEqual(got, ["page.md:3: a list item has 4 sentences; the limit is 3"])

    def test_a_list_line_that_ends_with_a_colon_is_one_sentence(self) -> None:
        text = "# Start\n\n- Run one of these:\n  - One here.\n  - Two here.\n"
        self.assertEqual(problems(text), [])

    def test_a_table_row_is_not_a_paragraph(self) -> None:
        row = "| One here. Two here. Three here. Four here. | Five here. |"
        self.assertEqual(problems(f"# Start\n\n| a | b |\n| - | - |\n{row}\n"), [])

    def test_a_verbatim_paragraph_skips_only_the_sentence_limit(self) -> None:
        with tempfile.TemporaryDirectory() as root:
            Path(root, "legal.txt").write_text("One here. Two here.\nThree here. Four here.\n", encoding="utf-8")
            rules = dict(RULES, verbatim_files=["legal.txt"])
            same = "# Start\n\nOne here. Two here.\nThree here.   Four here.\n"
            self.assertEqual(check_prose.check_text("page.md", same, rules, Path(root)), [])
            longer = "# Start\n\nOne here. Two here. Three here. Four here. Five here.\n"
            got = check_prose.check_text("page.md", longer, rules, Path(root))
            self.assertEqual(got, ["page.md:3: a paragraph has 5 sentences; the limit is 3"])
            Path(root, "copied.txt").write_text("Simply here. Two here. Three here. Four here.\n", encoding="utf-8")
            rules = dict(rules, verbatim_files=["legal.txt", "copied.txt"])
            banned = "# Start\n\nSimply here. Two here. Three here. Four here.\n"
            got = check_prose.check_text("page.md", banned, rules, Path(root))
            self.assertEqual(len(got), 1, got)
            self.assertIn("banned phrase", got[0])

    def test_a_heading_is_not_a_paragraph(self) -> None:
        self.assertEqual(problems("# Keep it. keep it. keep it. keep it.\n"), [])

    def test_a_list_item_with_a_colon_and_nested_items_is_checked_on_its_own(self) -> None:
        text = "# Start\n\n- One here. Two here.\n  - Three here. Four here. Five here. Six here.\n"
        got = problems(text)
        self.assertEqual(got, ["page.md:4: a list item has 4 sentences; the limit is 3"])


class SentenceSplitTest(unittest.TestCase):
    def test_a_sentence_needs_a_space_and_an_upper_case_start(self) -> None:
        self.assertEqual(len(check_prose.sentences("Run it. then stop.")), 1)
        self.assertEqual(len(check_prose.sentences("Run it. Then stop.")), 2)

    def test_a_digit_or_a_bold_mark_starts_a_sentence(self) -> None:
        self.assertEqual(len(check_prose.sentences("Run it. 2 times. **Stop** now.")), 3)

    def test_a_link_after_a_period_starts_a_sentence(self) -> None:
        text = "# Start\n\nOne here. Two here. Three here. [four here](four.md) and more.\n"
        self.assertEqual(problems(text), ["page.md:3: a paragraph has 4 sentences; the limit is 3"])
        self.assertEqual(problems("# Start\n\nRead [the guide](guide.md). Then stop.\n"), [])

    def test_a_banned_phrase_across_a_link_edge_fails(self) -> None:
        got = problems("# Start\n\nRead it [in order](a.md) to start.\n")
        self.assertEqual(len(got), 1, got)
        self.assertIn('the banned phrase "in order to"', got[0])

    def test_a_question_and_an_exclamation_end_a_sentence(self) -> None:
        self.assertEqual(len(check_prose.sentences("Why? Because! Yes.")), 3)


class HeadingTest(unittest.TestCase):
    def test_passes_sentence_case(self) -> None:
        self.assertEqual(problems("# Install the program\n"), [])

    def test_fails_a_title_case_word(self) -> None:
        got = problems("# Install The Program\n")
        self.assertEqual(len(got), 2)
        self.assertIn('the word "The" must be lower case', got[0])

    def test_fails_a_first_word_in_lower_case(self) -> None:
        got = problems("# install the program\n")
        self.assertEqual(len(got), 1)
        self.assertIn("starts with an upper-case letter", got[0])

    def test_a_code_span_can_start_a_heading(self) -> None:
        self.assertEqual(problems("# `spork serve` starts the gateway\n"), [])

    def test_a_code_span_can_hold_an_upper_case_word(self) -> None:
        self.assertEqual(problems("# Read the `API` docs\n"), [])

    def test_passes_an_acronym(self) -> None:
        self.assertEqual(problems("# Read the API and the CLI\n"), [])

    def test_passes_a_plural_acronym(self) -> None:
        self.assertEqual(problems("# Run models on GPUs with two APIs and IDs\n"), [])

    def test_fails_a_capital_word_with_a_plural_s(self) -> None:
        got = problems("# Read the Os and the Docs\n")
        self.assertEqual(len(got), 2, got)
        self.assertIn('"Os"', got[0])
        self.assertIn('"Docs"', got[1])

    def test_passes_a_name_from_the_list(self) -> None:
        self.assertEqual(problems("# Run Spork on Basalt\n"), [])
        self.assertEqual(problems("# Use Hugging Face models\n"), [])

    def test_a_name_must_match_the_whole_name(self) -> None:
        got = problems("# Use Hugging Models\n")
        self.assertEqual(len(got), 2)
        self.assertIn('"Hugging"', got[0])
        self.assertIn('"Models"', got[1])

    def test_a_word_after_a_colon_is_exempt(self) -> None:
        self.assertEqual(problems("# Options: Use the flag\n"), [])
        self.assertEqual(problems("# Options: use the flag\n"), [])

    def test_a_proper_name_not_in_the_list_fails(self) -> None:
        self.assertEqual(len(problems("# Run Doctor\n", dict(RULES, heading_names=[]))), 1)
        self.assertEqual(problems("# Run Doctor\n", dict(RULES, heading_names=["Doctor"])), [])

    def test_a_hyphenated_word_must_be_lower_case(self) -> None:
        self.assertEqual(len(problems("# Read the Windows-only notes\n")), 1)


class PageListTest(unittest.TestCase):
    """The page list of check_prose.py, run in a temporary git repository."""

    ALL = [
        "README.md",
        "docs/troubleshooting.md",
        "docs/security.md",
        "docs/api.md",
        "docs/devices.md",
        "docs/guide/install.md",
        "docs/non-affiliation.txt",
    ]

    def repo(self, names: list[str]) -> Path:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        subprocess.run(["git", "init", "-q"], cwd=root, check=True)
        (root / "tools").mkdir()
        shutil.copy(check_prose.RULES, root / "tools" / "prose-rules.json")
        for name in names:
            path = root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("# Page\n\nA short page.\n", encoding="utf-8")
            subprocess.run(["git", "add", "--", name], cwd=root, check=True)
        return root

    def status(self, root: Path) -> tuple[int, str]:
        out = io.StringIO()
        with redirect_stdout(out):
            code = check_prose.run(root)
        return code, out.getvalue()

    def test_zero_pages_fails(self) -> None:
        code, text = self.status(self.repo([]))
        self.assertEqual(code, 1)
        self.assertIn("no tracked page", text)

    def test_a_missing_single_file_entry_fails_and_names_it(self) -> None:
        names = [name for name in self.ALL if name != "docs/api.md"]
        code, text = self.status(self.repo(names))
        self.assertEqual(code, 1)
        self.assertIn("docs/api.md: no tracked file for this entry of the page list", text)

    def test_all_entries_tracked_passes(self) -> None:
        code, text = self.status(self.repo(self.ALL))
        self.assertEqual(code, 0, text)
        self.assertIn("Checked the prose of 6 files", text)

    def test_a_folder_pattern_needs_no_single_file(self) -> None:
        files, problems = check_prose.page_problems(self.repo(["README.md", "docs/troubleshooting.md", "docs/security.md", "docs/api.md", "docs/devices.md"]))
        self.assertEqual(problems, [])
        self.assertEqual(len(files), 5)


class RealRulesTest(unittest.TestCase):
    def test_the_rules_file_parses_and_has_the_keys_the_tool_reads(self) -> None:
        rules = check_prose.load_rules()
        for key in ("banned_phrases", "banned_patterns", "em_dash", "max_sentences", "heading_names"):
            self.assertIn(key, rules)
        self.assertIsInstance(rules["banned_phrases"], list)
        self.assertIsInstance(rules["banned_patterns"], list)
        self.assertIsInstance(rules["em_dash"], bool)
        self.assertIsInstance(rules["max_sentences"], int)
        self.assertIsInstance(rules["heading_names"], list)
        self.assertEqual(rules["heading_names"], sorted(rules["heading_names"]))

    def test_the_banned_patterns_compile(self) -> None:
        for source in check_prose.load_rules()["banned_patterns"]:
            with self.subTest(pattern=source):
                re.compile(source)


if __name__ == "__main__":
    unittest.main()
