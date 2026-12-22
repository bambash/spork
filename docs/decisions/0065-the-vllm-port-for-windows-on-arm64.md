# D65: The vLLM port for Windows on Arm64

Date: 2026-12-21

## Decision

Spork installs the Windows on Arm64 port of vLLM from a release of the repository that `engines.repos.vllm` names. The archive and the wheel are checked against the SHA-256 digests that the release API gives for each asset, and a release without them is not installed. The wheel inside the archive must have the digest of its wheel asset. The requirement files of the archive may hold only pinned names and the NVIDIA flash-attn wheel by its hash, and Spork checks them before any `uv` command runs. Spork passes the two indexes itself (NVIDIA's for the vendor packages, PyPI for the rest), installs binary wheels only, and never runs a script from the archive. The packages of the environment are pinned by version, not by hash: `uv` checks the hash that each index gives.

## Why

The port signs nothing and ships no checksum file (FN-66). A digest from the release API proves that the download is the one that the repository published. An index, a build script or a requirement line from the archive would let the archive choose what runs.
