# D1715: The report gives the age of kept GPU facts

Date: 2026-12-24

## Decision

Adds to D1451. When the GPU facts of a finding come from an earlier read (D1560), the Doctor part of
the device report gives their age after the summary, in one sentence. The age is the one that the
evidence of the finding holds, from the time when Doctor ran. The Markdown and the form field
`doctor` hold the same text. The rest of the evidence and the explanation stay out.

The rule holds for every finding with that row of evidence, also when its summary names no driver
version. The summary and the age go through the cleaner as one text, so a version never stays when
its age is withheld. A finding with the facts of its own Doctor run is written as before.

The facts table and the runs still state no kept driver version (D1699).

## Why

The summary of the driver check, or of an engine check, can name the driver version. The driver can
be updated after the earlier read, so a reader must see that the version is not a new one.

In a finding, the version is the reason for the status: a driver that is older than a branch. Without
the version, a maintainer cannot check the finding. The facts table is different: a row can say that
the version was not read.

The evidence of the finding already holds the age. So the rule needs no new field, and it does not
depend on the words of a summary.

## Rejected

- **The summary without the version.** The report would have to find the version in a text, or each
  check would need a second summary and the finding a new field.
- **The finding left out.** The report would hide a check that failed, while the grade still counts it.
- **The time of the facts in the profile of the report.** The report uses the last run of Doctor,
  which can have used another read of the machine.
- **The age only for the driver check and the engine checks.** A list of checks would miss a new
  check that names the version.
