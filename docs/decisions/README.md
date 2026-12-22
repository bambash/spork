# Decisions

This folder holds the decisions behind Spork, one file per decision. The list of files is
the index: each name holds the number and a short title. There is no other list to update.

- A number such as D104 names the file that starts with `0104-`.
- A section number in a decision, such as section 6.2, is a section of
  [design.md](../design.md).
- A later decision can add to or replace an earlier one. To find it, search this folder
  for the number of the earlier one: `git grep -nw D104 docs/decisions`.

## Add a decision

Add a file for every decision that a future contributor could reasonably question.

1. Take the number: 1000 plus the number of the issue. Issue 386 gives `D1386`.
2. If the issue already has a decision, add `-2`, `-3`, and so on: `D1386-2`. When several
   pull requests work on one issue, agree on the numbers in the issue first.
3. Name the file with the number and a short title in lower case:
   `1386-short-title.md` or `1386-2-short-title.md`.
4. Write the file in this form. Leave out **Rejected** when there was no other option.

   ```
   # D1386: Short title

   Date: 2026-12-22

   ## Decision

   Adds to D104. What Spork does, in the present tense.

   ## Why

   The reason.

   ## Rejected

   - The other option: why not.
   ```

5. Refer to the decision by its number, such as `(D1386)`, in documents and comments.
6. Run `python3 tools/check_links.py docs/decisions/*.md docs/design.md`.

Do not edit the decision or the reason of an old file. To change a decision, add a file
that starts with `Replaces D104.`, `Changes D104.`, or `Adds to D104.`

Decisions D1 to D128 come from a table that was numbered by hand. A number that has no
file holds no decision. In those files, the rejected options are part of the decision or of
the reason.

CI checks the name and the parts of each file, that no number has two files, and that
every number in a document or a Go comment has a file.
