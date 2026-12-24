# D1535: The device report withholds more keys and variables

Date: 2026-12-24

## Decision

Changes the key rule of D1515. Adds to D1451 and D1515.

**Variables and home folders.** The cleaner also withholds a value that holds `!NAME!`,
`%ProgramFiles(x86)%`, or the home folder of a named user, such as `~name/models`. The name in each
form starts with a letter or `_` and holds no space.

**Keys without a known prefix.** The rule of D1515 for a run of 24 or more letters and digits stays.
Such a run is also a key when it holds small letters, big letters, and a digit, and has at least 13
groups of one kind of character for each 25 characters. The same test reads a run of 32 or more
characters that can also hold `+` and `/`.

**Keys with a known prefix.** The prefix also counts after `_` or `-`. It counts after a letter or a
digit too, except for `sk-`, `spork_`, `AKIA`, and `eyJ`. The exact form of a gateway key counts
everywhere.

**The mark in the form.** A form with a field that holds `(withheld)` explains the mark once, after
the benchmark results or after the Doctor findings. The explanation counts toward the limit of the
address. When the address is too long, the short form explains the mark too.

**A number in a launch setting** is written without an exponent. A count of 1048576 is written as
`1048576`, not `1.048576e+06`.

**These keys still pass outside the launch settings:**

- A key of letters of one case, such as hexadecimal or base32. It has the form of a checksum.
- A key without a known prefix and without a digit. A run of letters of both cases and no digit
  passes at any length.
- A key without a known prefix and with fewer than 24 letters and digits in a row. Standard base64
  passes under 32 characters when `+` or `/` splits it that way.
- A part of the longer random keys, because they look like a name by chance. The table gives the share.
- A key in base64url without a known prefix, when `-` or `_` splits it: 29.9% of the keys of 32
  bytes, and 11.5% of 48 bytes. The table gives the shares.
- A key with a known prefix and fewer than 16 letters and digits in a row after the prefix. The whole
  rule passes 3.5% of such keys, with a base64url body of 32 bytes. The exact form of a gateway key
  has no such gap.
- A key with the prefix `sk-`, `spork_`, `AKIA`, or `eyJ` straight after a letter or a digit, when no
  other rule catches it.

In a launch setting, a key passes when each run has fewer than 16 letters and digits, or only letters.
A variable passes when its name starts with a digit or holds a space.

## Why

The report goes to a public page. The rule of D1515 let many random keys pass, because random text
often has few groups of digits or six small letters in a row. Random text changes its kind of
character more often than a name does.

Share of random texts that pass, from a test with a fixed seed. Each line has 10,000 texts. The
D1515 column is the rule of digit groups alone. Each model name of the test table shows under both
rules.

| Text | D1515 | D1535 |
|---|---|---|
| base62, 24 characters | 33.9% | 10.0% |
| base62, 32 characters | 18.4% | 5.1% |
| base62, 40 characters | 13.7% | 3.2% |
| base62, 64 characters | 17.7% | 2.5% |
| base64 of 32 bytes | 40.4% | 2.5% |
| base64 of 48 bytes | 23.4% | 1.0% |
| base64url of 32 bytes, no padding | 39.6% | 29.9% |
| base64url of 48 bytes, no padding | 23.2% | 11.5% |
| prefix `hf_` and a base64url body of 32 bytes | 39.8% | 3.5% |

## Rejected

- **A limit of 12 groups for each 24 characters.** It withholds three model names of the test table:
  `DeepSeekR1DistillQwen32B`, `QwenNextCoderMoEFP8BaseGPU`, and `DeepSeekV3MoEForCausalLMFP8`.
- **Runs that join at `-` and `_`.** Model names use both as separators, and a long name then looks
  random.
- **Every prefix after a letter.** The end of "disk-" is `sk-`, so a long word after it would be
  withheld.
- **A longer address for the form.** The limit keeps a margin for GitHub and for browsers.
