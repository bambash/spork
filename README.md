# Spork

**Run Basalt on RTX Spark and RTX Blackwell.** One utensil, every model.

[![Built by Varroa](https://img.shields.io/badge/built_by-Varroa-1f2328)](https://varroa.dev)

Spork runs the [Basalt](https://github.com/jesdga95/basalt) engine, loads models on demand,
and serves them over the OpenAI and Anthropic APIs. RTX Spark with Windows 11
on Arm is the first target. Spork also runs Basalt on Linux x86-64 with an RTX Blackwell GPU,
including under WSL2.

On an RTX Spark, Spork also runs Basalt on Linux on Arm64 under WSL2. That system has limits: see
[Arm64 under WSL2](docs/guide/install.md#arm64-under-wsl2).

Spork does the following:

- **Load on demand:** Loads a Basalt model on the first request for it.
- **Swap:** Unloads the loaded model, when its replies end within 30 seconds, to make room for the
  requested one. A pinned model stays loaded.
- **Engines:** Installs and updates Basalt. On RTX Spark, Spork also runs
  [llama.cpp](https://github.com/ggml-org/llama.cpp) and
  [vLLM](https://github.com/devjeonghwan/vllm-for-rtx-spark).
- **Models:** Downloads models from Hugging Face.
- **Doctor:** Checks the machine and explains each finding.
- **Coding agents:** Sets up Claude Code, Codex, OpenCode, Pi, OpenClaw, and Hermes Agent.

Spork runs on your machine, needs no account, and sends no telemetry. For the full list, see
[Features](docs/guide/features.md).

> **Alpha release.** Spork is under active development. Things may break in future releases.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="site/static/shots/home-dark.png">
  <img src="site/static/shots/home-light.png" alt="The Home page of the Spork workbench: a loaded model at the top, live readings of the GPU and the memory, and the inspection grade.">
</picture>

*The workbench in demo mode. The names and numbers are invented.*

## Speed

Basalt is the fastest engine measured on RTX Spark. The table shows one request for
Qwen4 35B-A3B on the reference machine.

| Engine | Conversation (tokens/s) | Load time |
|---|---:|---|
| **Basalt**, NVFP4 | **124** | 13 to 16 s |
| **Basalt**, MXFP8 | **98** | 25 to 34 s |
| vLLM, FP8 | 48 | Minutes |

The rows use different quantizations. For every measurement and its conditions, see
[Engine comparison](docs/field-notes.md#engine-comparison).

## Install

Spork has these requirements on each system:

| | RTX Spark | RTX Blackwell GPU, Linux x86-64 | RTX Spark, Linux on Arm64 |
|---|---|---|---|
| System | Windows 11 on Arm | Linux x86-64, including under WSL2 | Linux on Arm64 under WSL2 |
| NVIDIA driver | Branch R616 or newer | Branch R580 or newer | On Windows, branch R616 or newer |
| System libraries | The Visual C++ runtime for Arm64, if Doctor reports that it is missing | glibc 2.38 or newer, `GLIBCXX_3.4.32`, and the CUDA 13 cuBLAS libraries. From version 0.7.0, an install of Basalt downloads the cuBLAS libraries when the system has none. | See [Arm64 under WSL2](docs/guide/install.md#arm64-under-wsl2) |
| Engines | Basalt, llama.cpp, and vLLM | Basalt | Basalt |
| Program | Release zip file | Release archive | Release archive, from version 0.7.0 |
| Tested on | ASUS ProArt P16 (H7607BA) | NVIDIA GeForce RTX 5080, under WSL2 | An RTX Spark, Ubuntu 26.04 under WSL2 |

To add your device to the list of tested devices, see [Devices](docs/devices.md).

Each release also has a program for Linux x86-64, which runs under WSL2 too. From version 0.7.0,
each release also has a program for Linux on Arm64. For the requirements, the install steps, and the
limits, see [Linux and WSL2](docs/guide/install.md#linux-and-wsl2).

To install a release on RTX Spark:

1. Download `spork-windows-arm64.zip` and `SHA256SUMS` from the
   [latest release](https://github.com/bambash/spork/releases/latest) into the same folder.
2. In PowerShell, in that folder, print the checksum of the zip file:

   ```
   Get-FileHash -Algorithm SHA256 spork-windows-arm64.zip
   ```

   The checksum must match the line of the zip file in `SHA256SUMS`. If they differ, delete
   the download and do not run it.
3. Unpack the zip file:

   ```
   Expand-Archive .\spork-windows-arm64.zip -DestinationPath spork
   ```

The program is `spork\spork.exe`. It is not signed, so Windows SmartScreen can warn you the
first time that you run it. For the details and the build from source, see
[Install Spork](docs/guide/install.md).

## Quick start

```
spork serve --demo            # try Spork with pretend models; needs no GPU
spork doctor                  # check the machine; works while Spork is stopped
spork start                   # run Spork in the background
spork open                    # open the workbench in your browser
spork pull                    # choose a model and download it
# make an API key that can load a model on demand; it is shown once
spork keys create my-agent --scope inference+models
spork stop                    # stop Spork
```

> **Do not let the laptop sleep while a model is loaded.** An RTX Spark laptop can crash
> when it sleeps with a model in memory ([field note FN-01](docs/field-notes.md)).

For each step, see [First run](docs/guide/first-run.md).

## Documentation

- [User guide](docs/guide/README.md): install, first run, engines, models, serving, coding
  agents, and commands
- [Troubleshooting](docs/troubleshooting.md)
- [Security model](docs/security.md)
- [API reference](docs/api.md)
- [All documents](docs/README.md)

## Feedback

- **A bug:** [Open an issue](https://github.com/bambash/spork/issues/new/choose) with the
  bug form. Never paste a token, an API key, or a password.
- **A device report:** Use the
  [device report form](https://github.com/bambash/spork/issues/new?template=device.yml). A
  report helps even when everything works.
- **A security problem:** Do not open a public issue. See [SECURITY.md](SECURITY.md).

## License

Spork is under the MIT license. See [LICENSE](LICENSE). [NOTICE](NOTICE) lists every
third-party component with its license text.

Spork is built by [Varroa](https://varroa.dev), which runs the `Jenkinsfile` of this
repository.

## Names and trademarks

<!-- tools/notices.py copies the statement below from docs/non-affiliation.txt. -->
<!-- non-affiliation:start -->
Spork is an independent open-source project. It is not affiliated with, sponsored by or endorsed by NVIDIA, Microsoft or the makers of the engines that it manages. NVIDIA, RTX, Windows and the other product names that Spork shows are trademarks of their owners. Spork uses them only to say what it works with.
<!-- non-affiliation:end -->
