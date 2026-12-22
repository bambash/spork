# D1450: The machine profile names the kind of memory

Date: 2026-12-22

## Decision

`memory_kind` of the machine profile is the one place that says `unified`, `discrete` or
`unknown`. A part that needs the kind of memory, such as Doctor, the fit rule, the benchmark or the
report, reads this field and does not derive it.

The rule is `memoryKindOf`. It uses the system, the architecture, the Linux part and the list of
GPUs. It never uses the verdict or a device name. The first row that matches wins:

| # | Condition | Value |
|---|---|---|
| 1 | No GPU that reports a memory size | `unknown` |
| 2 | `amd64` on Windows or Linux | `discrete` (inference) |
| 3 | `arm64` and another GPU that reports a memory size | `unknown` |
| 4 | `arm64` on Windows | `unified` |
| 5 | `arm64` on Linux under WSL2 | `unified` (inference) |
| 6 | Anything else | `unknown` |

Row 2 and row 5 are inferences. Spork did not measure them. Row 2 is the rule for an x86-64
machine with an NVIDIA GPU, and no such machine with unified memory is known. Row 5 is the rule
for WSL2 on Windows on Arm. It follows row 4, because WSL2 there runs on the same machine. No
WSL2 system on Windows on Arm has been measured yet.

Row 3: the selected GPU can be an external one. The profile cannot tell the two.

A Linux Arm64 machine that does not run under WSL2 reads `unknown`, also when its memory is
unified. The owner decides whether such a machine is a target.

## Why

Four parts need the same answer: Doctor, the fit rule, the benchmark and the report. A wrong
`unified` tells a user that a GPU shares memory that it does not share. `unknown` is the honest
value for a machine that the rule cannot judge.

The rule does not follow the verdict. The verdict can change when its checks change, and the kind
of memory must not change with it. A run from one version must then still match a run from the
next.

## Rejected

- **A list of GPU names.** A new device reads `unknown` until someone adds its name. The list
  goes out of date with each device.
- **The verdict as the input.** The verdict says whether the machine is an RTX Spark, and its
  checks can change. The kind of memory would change with them, so two runs of one machine could
  record different kinds.
