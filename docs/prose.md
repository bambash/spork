# Prose rules

These rules cover every word that a reader of Spork sees: the site, the README, the user
documents, and the text of issues and pull requests. They are the owner's rules.

Two checks enforce the rules that a program can test. `tools/check_prose.py` reads the
README and the user documents. `site/check.mjs` reads the built site. Both read their
limits and word lists from `tools/prose-rules.json`. CI runs both on every pull request.

## Change a rule

- Only the owner changes a rule, a limit, or a list in `tools/prose-rules.json`.
- When text fails a check, change the text. Do not loosen the check.
- A pull request that changes `tools/prose-rules.json`, `tools/check_prose.py`, or the
  prose rules of `site/check.mjs` says so in its first line, and names the owner's request.

## Rules for every page

| Rule | Instead |
|---|---|
| Write for a developer who scans. | Commands, numbers, tables, and short lists. |
| No sentence restates its heading. | Start with the content. |
| No sales language and no filler. | State what the program does. The banned phrases are in `tools/prose-rules.json`. |
| No "not only X, but Y" and no "X is not just Y". | Say Y. |
| No hedging about work that is not done. | One sentence carries the status: Spork is an alpha release, and things may break in future releases. |
| No list of future work in public copy. | The tracker holds future work. |
| No speed without its numbers. | Give the numbers and link to their conditions. |
| No em dash. | A period, a comma, or a colon. |
| No joke in a rule, an error, a requirement, or an install step. | Plain words. |
| No line that names an AI tool as an author. | This holds for commits and pull requests too. |

Spelling is American. Lists use the serial comma. Headings use sentence case.

## Rules for the site

[brand.md](brand.md) section 6 holds the look of the site. These rules hold its words.

- A section heading is a plain noun: **Benchmarks**, **Features**, **Install**, **Docs**.
- A feature point is a fragment of at most nine words. It has no condition word: "unless",
  "when", "if", "after", "until", "while", "once". It does not end with a period.
  Conditions go in the guide.
- A remark about a command is a comment in its code block.
- The home page holds at most 100 words of running text. Running text is the text of the
  paragraphs outside code blocks, tables, and lists.
- The home page has no flavoured line.

## Rules for the README and the user documents

The user documents are the guide, the troubleshooting page, the security model, the API
page, and the device list under `docs/`. They and the README follow the
[Google developer documentation style guide](https://developers.google.com/style) and
nothing else.

- Prefer a list or a table to a paragraph.
- A paragraph or a list item has at most three sentences.
- The name of a page or a button is bold. A command, a setting, or a file name is in code
  font.
- No brand voice. The line under the title of the README is the one exception.
- The non-affiliation statement is copied word for word from `docs/non-affiliation.txt`, so the sentence limit does not apply to it.

## What the checks test

| Rule | Check | Files |
|---|---|---|
| Banned phrases | `tools/check_prose.py` | README, user documents |
| No em dash | `tools/check_prose.py` | README, user documents |
| At most three sentences in a paragraph or a list item | `tools/check_prose.py` | README, user documents |
| Sentence-case headings | `tools/check_prose.py` | README, user documents |
| Banned phrases and no em dash | `site/check.mjs` | Built site |
| Feature point: nine words, no condition word, no final period | `site/check.mjs` | Built site |
| At most 100 words of running text on the home page | `site/check.mjs` | Built site |

A reviewer checks the rules that no program can test: a sentence that restates its
heading, hedging, and a claim without its numbers.
