# D1460: RTX Spark first, Linux x86-64 second

Date: 2026-12-22

## Decision

Changes D88. This decision replaces what D88 says about the product target, and nothing else in D88. Spork has two targets, in this order:

1. RTX Spark with Windows 11 on Arm.
2. Linux x86-64 with an RTX Blackwell GPU, also under WSL2. Spork runs only Basalt there.

Linux on Arm64 is not a target. A text that names both targets names RTX Spark first. The line and the title of the site name RTX Blackwell with no system beside it. Every other text that says what runs names Linux x86-64. The winget manifest is an exception, because winget serves Windows on Arm only. The feature that the texts lead with is load on demand: a request names a model, and Spork loads it in Basalt. An exchange of the loaded model is a swap.

## Why

A source build of Spork installs Basalt, loads a model and serves it on Linux x86-64 under WSL2 with an RTX 5080 (FN-49). The gateway loads and swaps models by the same rules on both systems. A text that names RTX Spark alone tells the owner of such a machine that Spork is not for it. Nothing is measured on Linux on Arm64, so no text may suggest it.

## Rejected

- RTX Spark as the only target: the text then contradicts what the program does.
- Every machine with a Blackwell GPU as a target: that takes in Linux on Arm64 and Windows on x86-64, where no build of Spork is tested.
- The system beside RTX Blackwell in the line too: the line gets too long for the hero and for the share picture. The facts line under the hero names the systems.
