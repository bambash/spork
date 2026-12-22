# D55: The cuBLAS download for Basalt

Date: 2026-12-20

## Decision

When no known copy has the cuBLAS libraries of Basalt, the install downloads them from NVIDIA's CUDA redistributables: one `libcublas` archive per platform, pinned by its address, size and SHA-256 from NVIDIA's manifest, for the CUDA release that the Basalt archive names. Only the two libraries and NVIDIA's licence file leave the archive, each checked by its own size and SHA-256. A known copy stays the first choice. Only Windows on Arm is pinned. The Engines page says, before an install starts, that the install can download NVIDIA software under NVIDIA's licence, and links it; there is no checkbox.

## Why

Spork must install Basalt on a laptop with nothing on it (FN-32). NVIDIA publishes the archive with a SHA-256, and Basalt's own install notes name this source. The laptop downloads the files from NVIDIA, so Spork does not redistribute them. The owner learns of NVIDIA's terms before the download, without a step that stops a one-click install.
