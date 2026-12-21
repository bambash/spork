# Testdata

## convert-usage-0.10.0.txt

The usage text of the Basalt converter, version 0.10.0. The prep tests read it.
They check that every flag that a recipe passes is in the usage, and that the
section of each family is there.

| Item | Value |
|---|---|
| Repository | [jesdga95/basalt](https://github.com/jesdga95/basalt) |
| File | `tools/convert/convert.py` |
| Commit | `a4cfc94f798402d9895a55a68fdd3fafcc6ec429`, the pin of 0.10.0 |
| SHA-256 of the whole file | `cc5a16506a3157f37af871528be970f3c0bef326d2cfae78f872d1e73650b557` |
| Hash source | `internal/prep/pins.go`, the entry of `tools/convert/convert.py` |
| Lines copied | 1-22 (usage), 80-92 (dense Qwen3.5), 107-113 (Muse Glimmer 1.5) |

The lines are copied byte for byte. The file is an excerpt. It is not the full
output of `convert.py --help`.

### How the file was made

1. Fetch the file at the pinned commit:

   ```sh
   gh api "repos/jesdga95/basalt/contents/tools/convert/convert.py?ref=a4cfc94f798402d9895a55a68fdd3fafcc6ec429" --jq .content | base64 -d > convert.py
   ```

2. Check that `sha256sum convert.py` gives the hash in the table. Stop when it does not.
3. Copy the lines in the table. Do not run the file.

### When the pin moves

1. Fetch the file at the new commit, with the same command and the new commit.
2. Check the SHA-256 against the new `pins.go` entry.
3. Copy the line ranges again, and update the table and the tests that read the file.
