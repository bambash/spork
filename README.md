# Spork

**The local inference workshoppe for RTX Spark.** One utensil, every model.

[![Built by Varroa](https://img.shields.io/badge/built_by-Varroa-1f2328)](https://varroa.dev)

Spork is the first thing to install on a new RTX Spark laptop. Spork does the following:

- Checks that the laptop is set up to run large models.
- Installs and updates the [Basalt](https://github.com/jesdga95/basalt) engine.
- Downloads models from Hugging Face.
- Loads a model when a request names it, and serves it over the OpenAI and Anthropic APIs.

Spork runs on your laptop, needs no account, and sends no telemetry.

> **Alpha release.** Spork is under active development. Things may break in future releases.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="site/static/shots/home-dark.png">
  <img src="site/static/shots/home-light.png" alt="The Home page of the Spork workbench: a loaded model at the top, live readings of the GPU and the memory, and the inspection grade.">
</picture>

*The workbench in demo mode. The names and numbers are invented.*

## Features

### Built for Basalt

Basalt is the fastest engine measured on RTX Spark. The table shows the speed of one
request on the reference machine.

| Model | Engine | Conversation (tokens/s) | Prompt (tokens/s) | Load time |
|---|---|---:|---:|---|
| Qwen4 35B-A3B | **Basalt**, NVFP4 | **124** | 6,300 to 7,400 | 13 to 16 s |
| Qwen4 35B-A3B | **Basalt**, MXFP8 | **98** | 4,500 to 5,400 | 25 to 34 s |
| Qwen4 35B-A3B | [vLLM](https://github.com/devjeonghwan/vllm-for-rtx-spark), FP8 | 48 | 2,500 to 3,800 | Minutes |
| DeepSeek V4.1 Flash, IQ1_M | **Basalt** | **25** | 880 | 20 s |
| DeepSeek V4.1 Flash, IQ1_M | [llama.cpp](https://github.com/ggml-org/llama.cpp) | 15 to 18.5 | 40 to 96 | 32 to 56 s |

The Qwen4 rows use different quantizations. For the conditions of each measurement, see
[Engine comparison](docs/field-notes.md#engine-comparison).

Spork sets up and maintains Basalt:

- Installs and updates Basalt from the **Engines** page.
- Verifies the signature and the checksum of each release.
- Builds the Python environment that Basalt needs. Spork never changes your system Python.
- Keeps versions side by side. You choose the default version.
- Starts each model with its full context length.

### Models

Name a model in a request, and Spork loads it.

- **Auto-loading:** A request for a model that isn't loaded starts the load. The request
  waits.
- **Hot swapping:** Spork unloads the running model to make room, unless that model is
  pinned or is answering a request. To switch models from a coding agent, change the model
  name.
- **Idle unload:** An idle model unloads after the idle time that you set.
- **One gateway:** The gateway serves the OpenAI API and the Anthropic API at one local
  address. It requires an API key.

Auto-loading is on by default for Basalt models. To add other engines, set
`gateway.on_demand_engines`.

### Hugging Face

Spork uses the Hugging Face Hub API directly. You don't need Python or another download
tool.

- Search the Hub from the **Discover** page, by format and by task.
- Choose a pack, a quantization, or a checkpoint. Spork selects the files.
- A download checks the free space, resumes after a stop, and is verified against the
  SHA-256 that the Hub publishes.
- Spork reads your Hugging Face token from its standard location. Spork never prints or
  logs the token.

### More features

- **Doctor:** Grades the laptop and explains each finding. Run `spork doctor`.
- **Engines:** Runs the copies of [llama.cpp](https://github.com/ggml-org/llama.cpp) (GGUF) and
  [vLLM for RTX Spark](https://github.com/devjeonghwan/vllm-for-rtx-spark) (safetensors) that are on
  your disk.
- **Library:** Lists the models in all your model folders.
- **Coding agents:** Sets up Claude Code, Codex, OpenCode, Pi, OpenClaw, and Hermes Agent in one step, with a backup and an undo.
- **Workbench:** Chat, benchmarks, live GPU and memory readings, and usage history.

## Requirements

| Requirement | Details |
|---|---|
| Device | A laptop with the NVIDIA RTX Spark chip. On another machine, Spork starts and says that the machine isn't an RTX Spark. |
| System | Windows 11 on Arm. |
| Driver | NVIDIA driver branch R616 or later. Doctor checks the driver. |
| Browser | Edge 123, Chrome 123, or Firefox 121, or later. |
| Account | None. Spork goes online by itself only to check for new releases of the engines and of Spork, once a day. To turn off the check, set `updates.check`. Spork contacts Hugging Face only when you search or download. |

## Report your device

Spork has run on one device: the ASUS ProArt P16 (H7607BA). To add your RTX Spark laptop to
the support list:

1. Run `spork doctor`.
2. Load a model, and run a benchmark on the **Bench** page.
3. Open a [device report](https://github.com/bambash/spork/issues/new?template=device.yml)
   with the laptop model, the memory, the driver, and the measured speeds.

A report where everything works is as useful as a report of a problem.

## Get Spork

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
first time that you run it. [Install Spork](docs/guide/install.md) has the details.

### Build from source

You need Git, Go 1.26 and Node 24 or newer. In a terminal:

```
git clone https://github.com/bambash/spork
cd spork/web
npm ci
npm run build
cd ..
go build -o bin/ ./cmd/...
```

On Windows, `powershell -ExecutionPolicy Bypass -File tools\build.ps1` runs the same build.
It also writes the commit and the build date into the program, and it builds two packages at
a time, so a laptop that has a model loaded keeps its memory.

## First run

The examples write `spork`. Run the program by its path, for example `.\spork\spork.exe`, or
add its folder to your `Path`. A build from source writes the program to `bin\spork.exe`.

Try Spork with no GPU first. Demo mode runs a pretend engine with pretend models:

```
spork serve --demo
```

The workbench opens in your browser, signed in. The command also prints the address of the
workbench and of the gateway. Press Ctrl+C to stop the demo.

The demo runs in a new temporary home folder, on ports that the system chooses, and removes
the folder when it stops. It does not read or change your Spork settings, and it does not
touch a Spork daemon that runs or the models that it has loaded.

On an RTX Spark laptop:

```
spork doctor                  # check the machine; works while Spork is stopped
spork start                   # run Spork in the background
spork open                    # open the workbench in your browser
spork keys create my-agent    # make an API key for the gateway; it is shown once
spork status                  # show whether Spork is running
spork stop                    # stop Spork
```

> **Do not let the laptop sleep while a model is loaded.** An RTX Spark laptop can crash
> when it sleeps with a model in memory ([field note FN-01](docs/field-notes.md)).

`spork --help` lists every command. `spork config show` prints every setting.

Spork sends no telemetry. [docs/design.md](docs/design.md#74-network-traffic) lists every
connection that it makes.

## Documents

| Document | Content |
|---|---|
| [docs/guide/README.md](docs/guide/README.md) | The user guide: install, first run, engines, models, serving, coding agents, commands |
| [docs/troubleshooting.md](docs/troubleshooting.md) | What to do when something goes wrong |
| [docs/security.md](docs/security.md) | The security model: what listens where, what Spork keeps, what it sends out |
| [docs/api.md](docs/api.md) | The gateway API, and the control API |
| [docs/devices.md](docs/devices.md) | The devices that Spork was tried on, and how to report yours |
| [docs/design.md](docs/design.md) | Product definition, architecture, security model, decision log |
| [docs/roadmap.md](docs/roadmap.md) | Milestones, issues, order of work |
| [docs/field-notes.md](docs/field-notes.md) | What RTX Spark machines taught us |
| [docs/brand.md](docs/brand.md) | Look and voice |
| [docs/releasing.md](docs/releasing.md) | CI, releases and the repository settings |
| [CONTRIBUTING.md](CONTRIBUTING.md) | How to build, test and send a change |
| [AGENTS.md](AGENTS.md) | The full rules for contributors, people and agents |
| [SECURITY.md](SECURITY.md) | How to report a vulnerability |

## Report a problem

- **A bug**: [open an issue](https://github.com/bambash/spork/issues/new/choose) with the
  bug form.
  - Add the output of `spork version` and `spork doctor`.
  - Read it first, and replace each private path, user name or host name.
  - Never paste a token, an API key or a password.
- **A report from your device**: use the device report form on the same page. A report helps
  even when everything works.
- **A security problem**: do not open a public issue. [SECURITY.md](SECURITY.md) says how to
  report it in private.

## License

Spork is under the MIT license. [LICENSE](LICENSE) holds the text.

## Credits

Spork is built by [Varroa](https://varroa.dev), which runs the `Jenkinsfile` of this
repository.

Spork is built on Go, React, TanStack Query and wouter, among others. The workbench uses
the Fraunces, Atkinson Hyperlegible Next and Atkinson Hyperlegible Mono typefaces under the
SIL Open Font License 1.1.

[NOTICE](NOTICE) lists every third-party component in the
program and the workbench, with its licence text. The About page of the workbench shows the
same list, and the source and licence of each engine. Each engine keeps its own licence.

## Names and trademarks

<!-- tools/notices.py copies the statement below from docs/non-affiliation.txt. -->
<!-- non-affiliation:start -->
Spork is an independent open-source project. It is not affiliated with, sponsored by or endorsed by NVIDIA, Microsoft or the makers of the engines that it manages. NVIDIA, RTX, Windows and the other product names that Spork shows are trademarks of their owners. Spork uses them only to say what it works with.
<!-- non-affiliation:end -->
