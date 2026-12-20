# Spork

**The local inference workshoppe for RTX Spark.** One utensil, every model.

[![Built by Varroa](https://img.shields.io/badge/built_by-Varroa-1f2328)](https://varroa.dev)

**Spork is the first thing to install on a new RTX Spark laptop.** It checks the machine,
installs and maintains the [Basalt](https://github.com/jesdga95/basalt) engine, downloads
models straight from Hugging Face, and loads a model the moment a request names it. Your
coding agents and chat clients talk to one local address. You use Spork from a workbench in
your browser and from the `spork` command. It needs no account and sends no telemetry.

> **Spork is an alpha release.** It is under active development, and things may break in
> future releases.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="site/static/shots/home-dark.png">
  <img src="site/static/shots/home-light.png" alt="The Home page of the Spork workbench: a loaded model at the top, live readings of the GPU and the memory, and the inspection grade.">
</picture>

*The workbench in demo mode. The names and numbers are invented.*

## Why Spork

An RTX Spark laptop runs large models fast, but only when the driver, the memory share, the
page file and the engine are right. We did that work on real hardware and wrote down what
we learned in the [field notes](docs/field-notes.md). Spork is those lessons as a program,
so you start from the setup that works.

### Basalt, set up and kept up for you

Basalt is the engine to run on RTX Spark. It is the fastest engine that we measured for the
model families it supports. On the reference machine it runs Qwen4 35B-A3B at 124 tokens
per second in conversation, and loads the 19.6 GiB pack in 13 to 16 seconds. The
[reference speeds](docs/field-notes.md#reference-speeds) hold the measurements.

Spork takes over the setup and the upkeep of Basalt:

- **Install and update from the Engines page.** Spork downloads the release, checks its
  signature and its checksum, builds the Python environment that Basalt needs, and runs
  the self-check of the engine before it offers the copy. It never touches the Python of
  your system. For now, the first install on a laptop needs the two cuBLAS libraries from
  a copy of Basalt that is already there
  ([issue 4](https://github.com/bambash/spork/issues/4)).
- **Versions side by side.** A new release goes beside the one you use, and you choose
  when it becomes the default. The Engines page says when a release is out.
- **The full context from the start.** A Basalt model starts with the whole context
  length of the model. The cache of Basalt grows with the conversation, so the full
  context costs no memory up front.
- **Speed you can see.** The workbench shows the speed of each reply and keeps your
  benchmark runs.

### Models that load themselves

Point a client at the gateway and name a model. Spork does the rest.

- **One address, two APIs.** The gateway speaks the OpenAI API and the Anthropic API, and
  asks for an API key.
- **A request loads its model.** When a request names a model that is not loaded, Spork
  loads it. The request waits, and a streaming client stays connected while it waits.
- **Room is made for you.** Spork unloads the model that was running, unless you pinned
  it or it is in the middle of a reply.
- **Idle models leave.** Set an idle time, and a model that sits unused frees the GPU.

So you switch models from your agent: change the model name, and the next request brings
that model up. Load on demand is on from the start for Basalt models. The setting
`gateway.on_demand_engines` adds the other engines.

### Hugging Face, direct

Spork talks to the Hugging Face Hub itself. You need no Python and no other download
tool.

- **Search from the workbench.** The Discover page searches the Hub by format (Basalt
  packs, GGUF, safetensors) and by task.
- **Pick a model, not a file.** Spork reads a repo and sorts its files into choices: one
  for each pack, quantisation or checkpoint, with a split set kept whole.
- **Downloads that finish.** A download checks the free space first, resumes after a
  stop, and is verified against the SHA-256 that the Hub publishes.
- **Your token stays yours.** Spork reads the Hugging Face token from its standard
  places. It never prints or logs the token.

The model then appears in your library, ready to load. A curated catalog lists models that
are known to work on RTX Spark. Spork contacts the Hub only when you search or download.

### And the rest

- **Doctor** inspects the laptop and gives it a grade: the GPU memory share, the page
  file, the driver, the disks and more. Each finding says what it found, why it matters
  and what to do next. Run `spork doctor`, or open the Doctor page.
- **Three engines.** Beside Basalt, Spork runs llama.cpp for GGUF files and the Windows on
  Arm port of vLLM for safetensors checkpoints. It finds the copies that are on your disk
  and reports whether each one works.
- **One library** shows the models in all your model folders, whatever their format.
- **Coding agents in one step.** Spork sets up Claude Code, Codex and OpenCode. It shows
  the change first, keeps a backup, and can undo it. `spork launch claude-code` then
  starts Claude Code with a model that Spork serves.
- **The workbench** adds a chat page, benchmarks, live readings of the GPU and the memory,
  and usage history.

## What it needs

| Need | What |
|---|---|
| Device | A laptop with the NVIDIA RTX Spark chip. Spork also starts on other machines. It then says that the machine is not an RTX Spark, and makes no promises. |
| System | Windows 11 on Arm. |
| Driver | NVIDIA driver branch R616 or newer. Older drivers cannot run CUDA on Windows on Arm. Doctor checks the driver for you. |
| Browser | Edge 123, Chrome 123 or Firefox 121, or newer. The workbench opens in your browser. |
| Account | None. By itself, Spork goes online only to look for new engine releases, once a day, and the setting `updates.check` turns that off. It talks to Hugging Face only when you search or download. |

## Tell us how it runs on your laptop

Spork has run on one device so far: the ASUS ProArt P16 (H7607BA), the reference machine of
the [field notes](docs/field-notes.md). Every other RTX Spark laptop is untested until an
owner reports on it.

If you have an RTX Spark laptop, you can change that:

1. Run `spork doctor`, and load a model.
2. Run a benchmark on the Bench page of the workbench.
3. Send a [device report](https://github.com/bambash/spork/issues/new?template=device.yml)
   with the laptop model, the memory, the driver, and the speeds that you measured.

A report where everything works helps as much as a report of a problem. The reports become
the support list of RTX Spark laptops: which devices run Spork, with which driver, and how
fast.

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

Then run `bin/spork open` in a second terminal. The workbench opens in your browser. Press
Ctrl+C in the first terminal to stop Spork.

On an RTX Spark laptop:

```
bin/spork doctor                  # check the machine; works while Spork is stopped
bin/spork start                   # run Spork in the background
bin/spork open                    # open the workbench in your browser
bin/spork keys create my-agent    # make an API key for the gateway; it is shown once
bin/spork status                  # show whether Spork is running
bin/spork stop                    # stop Spork
```

> **Do not let the laptop sleep while a model is loaded.** An RTX Spark laptop can crash
> when it sleeps with a model in memory ([field note FN-01](docs/field-notes.md)).

`bin/spork --help` lists every command. `bin/spork config show` prints every setting.

Spork sends no telemetry. [docs/design.md](docs/design.md#74-network-traffic) lists every
connection that it makes.

## Documents

| Document | Content |
|---|---|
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
