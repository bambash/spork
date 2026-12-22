# D1448: Doctor on Linux with an RTX GPU

Date: 2026-12-22

## Decision

Changes D88 and adds to D107. Doctor judges Linux x86-64 with an NVIDIA RTX GPU as a machine that Spork runs Basalt on. The machine profile gives it the verdict `rtx_linux`, a new value of the API. The finding is information and does not lower the grade. The driver floor there is R580. Doctor warns about a driver only when the platform guide of Basalt names it. The RTX Spark stays the product target.

## Why

D88 supports Basalt on this kind of machine. Its verdict still said that the machine is not an RTX Spark, so Doctor warned about a supported machine, and its best grade was B.

## Rejected

- A field for the kind of memory instead of a verdict: it does not say whether Spork runs an engine there.
