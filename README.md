# Spork

**The local inference workshoppe for RTX Spark.** One utensil, every model.

[![Built by Varroa](https://img.shields.io/badge/built_by-Varroa-1f2328)](https://varroa.dev)

Spork is the first thing to install on a new RTX Spark laptop. Spork does the following:

- Checks that the laptop is set up to run large models.
- Installs and updates the [Basalt](https://github.com/jesdga95/basalt) engine, and runs
  [llama.cpp](https://github.com/ggml-org/llama.cpp) and
  [vLLM](https://github.com/devjeonghwan/vllm-for-rtx-spark).
- Downloads models from Hugging Face.
- Loads a model when a request names it, and serves it over the OpenAI and Anthropic APIs.
- Sets up Claude Code, Codex, OpenCode, Pi, OpenClaw, and Hermes Agent.

Spork runs on your laptop, needs no account, and sends no telemetry. For the full list, see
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

Spork needs a laptop with the NVIDIA RTX Spark chip, Windows 11 on Arm, and NVIDIA driver
branch R616 or later. It has run on one device: the ASUS ProArt P16 (H7607BA). To add your
laptop to the support list, see [Devices](docs/devices.md).

A source build can also manage Basalt on Linux x86-64 with WSL2. See [Basalt on Linux and WSL2](docs/guide/install.md#basalt-on-linux-and-wsl2) for its requirements. The full product target remains RTX Spark.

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
spork keys create my-agent    # make an API key for the gateway; it is shown once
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
