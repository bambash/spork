# D1514: Setup shows the GPU size as sold

Date: 2026-12-23

## Decision

In Setup, the sentence about a download that is larger than the GPU memory names
the size of the card as it is sold. The size is the reported bytes divided by 2^30,
rounded to the nearest whole number, with the unit GB. A card that reports 16,303 MiB
reads 16 GB.

The sentence shows only when the download is larger than that sold size, and its size
text differs from the sold text. Otherwise the pick has the words of a tight pick,
`setup.model.fit.tight`. Shared or unknown GPU memory also keeps those words.

This is an exception to the rule in [brand.md](../brand.md) section 2 that a size equals
what Task Manager shows. Every other size in the workbench keeps that rule.

## Why

A person knows the card as 16 GB. The sentence "larger than the 15.9 GB of GPU memory"
reads as a fault beside the card's name, and a download of 15.94 GB that reads "15.9 GB"
is not larger than a 16 GB card.

## Rejected

- Show the reported size, 15.9 GB. The sentence then names a number that the owner does
  not see on the card.
- Round every size in the workbench. The other sizes are file sizes, and a file size
  must match what Task Manager and Explorer show.
