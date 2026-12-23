# D1575: A linked pack is skipped and named

Date: 2026-12-23

## Decision

Spork skips a linked model, and it says so. The owner's words are "skip it,
and say so".

The rule covers an entry of a model folder, or of one of its subfolders, that
is a symbolic link, a junction, or a cloud-drive item that the system reports
as a redirect. Spork names such an entry when its name has a model extension
(`.basalt` or `.gguf`). Without a model extension, Spork names it only at the
first two levels, and only when its name is not a companion file (`.json`,
`.jinja`, `.md`, `.txt`, `.safetensors` or `.part`) and does not start with
`.`. Nothing below a folder whose name starts with `.` is named.

For such an entry, Spork does not list, load, measure or delete the model, and
it does not look at the target of the link. `GET /api/v1/library/notes` names
the entry with a reason. It scans the model folders at each call, as
`GET /api/v1/models` does. It names at most 50 items, each by its path inside
its model folder, and it gives the count of all of them. It never gives the
target of a link. `spork doctor` counts the items as information, and it
prints counts, not names.

The rule does not change three things:

- A model folder of the settings can itself be a link. Spork reads it.
- A file inside a checkpoint folder can be a link. The checkpoint reader
  follows it, as before, and the checkpoint is listed.
- A later part of a Basalt pack, or a later file of a GGUF set, can be a link.
  The reader follows it. When the model is listed, Spork names no such link.
  When the model is incomplete, Spork names such a link with its reason, and it
  looks at the target to see whether the part is there.

A hard link is a plain file, and Spork lists it as one.

## Why

The owner chose this rule on 2026-12-23. A followed link needs a rule for the
delete, for a size that counts twice, for a target that changes, and for a
target on a drive that is gone. Before this decision, Spork left out a linked
model without a word.

## Rejected

- Follow a link to a file. A followed link needs the rules that the Decision
  does not give.
- Read the target to say more. A target on a share that is gone holds the
  scan.
- A field in the list of models. Every client of the list would carry it.
