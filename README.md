# Spork

**The local inference workshoppe for RTX Spark.** One utensil, every model.

[![Built by Varroa](https://img.shields.io/badge/built_by-Varroa-1f2328)](https://varroa.dev)

Spork is one program that checks your RTX Spark laptop, installs and updates inference
engines, manages your models, and serves them to your coding agents and chat clients. You
use it from a workbench in your browser and from the `spork` command. It runs on your
laptop, needs no account, and sends no telemetry.

> **Status: early development.** Spork has no release yet, and it is not ready for daily
> use. [What is not built yet](#what-is-not-built-yet) lists the gaps.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="site/static/shots/home-dark.png">
  <img src="site/static/shots/home-light.png" alt="The Home page of the Spork workbench: a loaded model at the top, live readings of the GPU and the memory, and the inspection grade.">
</picture>

*The workbench in demo mode. The names and numbers are invented.*

## What it needs

| Need | What |
|---|---|
| Device | A laptop with the NVIDIA RTX Spark chip. Spork also starts on other machines. It then says that the machine is not an RTX Spark, and makes no promises. |
| System | Windows 11 on Arm. |
| Driver | NVIDIA driver branch R616 or newer. Older drivers cannot run CUDA on Windows on Arm. Doctor checks the driver for you. |
| Browser | Edge 123, Chrome 123 or Firefox 121, or newer. The workbench opens in your browser. |
| Account | None. Spork goes online to look for new releases and catalog updates, and you can turn each of these off. It talks to Hugging Face only when you search or download. |

Spork is tested on one RTX Spark laptop. [docs/field-notes.md](docs/field-notes.md)
describes it. Other RTX Spark laptops are untested.

## What Spork does today

### Checks the machine

Doctor inspects the laptop and gives it a grade. Each finding says what Doctor found, why it
matters and what to do next. Doctor checks:

- The GPU memory share, the page file and the free memory of Windows.
- The NVIDIA driver and the Visual C++ runtime that the engines need.
- The free space on the disks that Spork uses, the memory cap of WSL, the Hugging Face
  cache, and other programs on the ports of Spork.

Run `spork doctor`, or open the Doctor page of the workbench.

### Runs the engines

Spork works with three inference engines: Basalt for packs, llama.cpp for GGUF files, and
the Windows on Arm port of vLLM for safetensors checkpoints. It finds the copies that are
already on your disk and reports whether each one works. It installs Basalt releases for
you, checks each download before anything runs, and puts a new version beside the one you
use. The Engines page shows when an engine has a new release.

### Manages your models

One library shows the models in all your model folders: Basalt packs, GGUF files and
safetensors checkpoints. Find more in a curated catalog, or search Hugging Face from the
workbench. A download resumes after a stop and is checked when it ends.

### Serves them

A local gateway speaks the OpenAI and Anthropic APIs and asks for an API key. It loads a
model when a request names it, and unloads the model when it sits idle. The workbench adds
a chat page, benchmarks, live readings of the GPU and the memory, and usage history.

### Sets up your coding agents

Spork sets up Claude Code, Codex and OpenCode in one step. It shows the change first, keeps
a backup, and can undo it. `spork launch claude-code` then starts Claude Code with a model
that Spork serves.

## What is not built yet

- **The guards.** The sleep guard and the throttle guard are not built. An RTX Spark laptop
  can crash when it sleeps with a model in memory (field note FN-01). Until the sleep guard
  exists, do not let the laptop sleep while a model is loaded.
- **Doctor fixes.** Doctor reports and explains. It changes no setting of the machine.
- **The desktop app.** There is no installer, tray icon, native window, start at sign-in or
  self-update. You start Spork from a terminal, and the workbench opens in your browser.
- **First-run setup** in the workbench.
- **Managed installs of llama.cpp and vLLM.** Spork uses the copies that are on your disk.
- **More coding agents and chat clients** than Claude Code, Codex and OpenCode.
- **Conversion** of a model to a Basalt pack.

The [roadmap](docs/roadmap.md) has the plan.

## Get Spork

Spork has no release yet. Releases will appear on the
[Releases page](https://github.com/bambash/spork/releases) of this repository. Until then,
build Spork from source.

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

Try Spork with no GPU first. Demo mode runs a pretend engine with pretend models:

```
bin/spork serve --demo
```

The workbench opens in your browser, signed in. The command also prints the address of the
workbench and of the gateway. Press Ctrl+C to stop the demo.

The demo runs in a new temporary home folder, on ports that the system chooses, and removes
the folder when it stops. It does not read or change your Spork settings, and it does not
touch a Spork daemon that runs or the models that it has loaded.

On an RTX Spark laptop:

```
bin/spork doctor                  # check the machine; works while Spork is stopped
bin/spork start                   # run Spork in the background
bin/spork open                    # open the workbench in your browser
bin/spork keys create my-agent    # make an API key for the gateway; it is shown once
bin/spork status                  # show whether Spork is running
bin/spork stop                    # stop Spork
```

`bin/spork --help` lists every command. `bin/spork config show` prints every setting.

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
  bug form. Add the output of `spork version` and `spork doctor`. Read it first, and replace
  each private path, user name or host name. Never paste a token, an API key or a password.
- **A report from your device**: use the device report form on the same page. A report helps
  even when everything works.
- **A security problem**: do not open a public issue. [SECURITY.md](SECURITY.md) says how to
  report it in private.

## Licence

Spork is under the MIT licence. [LICENSE](LICENSE) holds the text.

## Credits

Spork is built by [Varroa](https://varroa.dev), which runs the `Jenkinsfile` of this
repository.

Spork is built on Go, React, TanStack Query and wouter, among others. The workbench uses
the Fraunces, Atkinson Hyperlegible Next and Atkinson Hyperlegible Mono typefaces under the
SIL Open Font License 1.1. [NOTICE](NOTICE) lists every third-party component in the
program and the workbench, with its licence text. The About page of the workbench shows the
same list, and the source and licence of each engine. Each engine keeps its own licence.

## Names and trademarks

<!-- tools/notices.py copies the statement below from docs/non-affiliation.txt. -->
<!-- non-affiliation:start -->
Spork is an independent open-source project. It is not affiliated with, sponsored by or endorsed by NVIDIA, Microsoft or the makers of the engines that it manages. NVIDIA, RTX, Windows and the other product names that Spork shows are trademarks of their owners. Spork uses them only to say what it works with.
<!-- non-affiliation:end -->
