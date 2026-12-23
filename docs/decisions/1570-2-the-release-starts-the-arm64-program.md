# D1570-2: A release starts the Arm64 program before it publishes

Date: 2026-12-23

## Decision

Adds to D1570 and changes D1446. The build job of a release makes three archives: Windows on Arm64,
Linux x86-64 and Linux on Arm64. A failure for one system publishes none of them.

The build job runs on x86-64, so it cannot start the Arm64 program. A job on a Linux on Arm64
runner unpacks the archive, starts its program and compares the version that it prints. The
attestation and the upload wait for that job. A pull request runs the same step.

What D1446 says about the malware scan holds for the Linux on Arm64 archive too.

## Why

The archive that a person downloads is then the archive that CI started. One build job keeps one
workbench, one bill of materials and one checksum file for all programs.

## Rejected

- Build the Arm64 archive on the Arm64 runner: a second build of the workbench, and a second job
  whose files the checksum file must collect.
- Start the program under an emulator on x86-64: an emulator is not the processor of the user.
- Trust the tests of the pull request: they test the packages, and not the program in the archive.
