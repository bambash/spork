# D1448: Doctor on Linux with an RTX GPU

Date: 2026-12-22

## Decision

Changes D88 and adds to D107. Doctor gives Linux x86-64 with an NVIDIA RTX GPU the verdict `rtx_linux`, a new value of the API. The targets are those of D1460. Basalt needs a Blackwell GPU on such a machine, and this decision does not check the GPU generation. The finding of the verdict is information and does not lower the grade. The driver rules of Linux come from the platform guide of Basalt. A driver older than R580 fails. Without WSL2, a driver before 580.95.05 and a 615 driver before 615.71.09 warn. Under WSL2, only the branch counts. A version that Spork cannot read warns.

## Why

D88 supports Basalt on Linux x86-64, also under WSL2. The old verdict still said that such a machine is not an RTX Spark, so Doctor warned about it, and its best grade was B.

## Rejected

- A field for the kind of memory instead of a verdict: it does not say whether Spork runs an engine there.
