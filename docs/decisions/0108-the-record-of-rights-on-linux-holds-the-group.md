# D108: The record of rights on Linux holds the group

Date: 2026-12-22

## Decision

Adds to D98. The record of the rights on Linux holds the group. A file whose group or access list cannot be kept stays owner only, unless the group makes no difference. Spork sets the rights only on the file that it wrote: a link, or a file with other content, is not changed.

## Why

The rename gives the file the group of the writer. A change by path can reach another file.
