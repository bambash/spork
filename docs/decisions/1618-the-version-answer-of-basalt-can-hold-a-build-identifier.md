# D1618: The version answer of Basalt can hold a build identifier

Date: 2026-12-23

## Decision

The probe of Basalt accepts one line of answer to `--version`: a version, and
optionally one space and a build identifier in round brackets. The stored
version of the copy is the version without the identifier. Any other answer
is still refused.

When Spork removes a version folder that holds a marker, it removes the marker
last, so a folder that still holds files keeps its marker. The next install or
the next start of the daemon then removes what is left. A version folder that
holds nothing is no copy, and an install removes it.

## Why

Basalt 0.11.0 prints `v0.11.0 (14a54d7236)`. Spork compares the version of a
copy with the version of a release. The identifier would make every copy look
out of date.

The archive is checked against the signed manifest before the probe. So the
check of the answer only guards against a wrong program in the folder.

A folder without a marker reads as a copy that a person put there. Spork does
not delete such a folder unless it is empty. Without the marker, a failed
install blocks every later install of the same version.

## Rejected

- Take the first word of any answer. A wrong program could pass.
- Keep the identifier in the version. Every copy would look out of date.
- Delete a folder that has no marker. Spork cannot tell a failed install from
  a copy that a person put there.
