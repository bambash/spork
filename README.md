# Spork

**The local inference workshoppe for RTX Spark.** One utensil, every model.

Spork is the first tool to install on an RTX Spark laptop. It checks the machine, installs
and updates the inference engines, finds models that fit, serves them to your agents and
chat clients, and keeps the laptop from hurting itself while a model is loaded.

> **Status: early development.** Nothing here is ready for daily use yet. The plan is in
> [docs/roadmap.md](docs/roadmap.md).

## What it will do

- **Doctor**: a health inspection of the machine (memory share, page file, driver, power
  and sleep, storage) with plain explanations and fixes you can undo.
- **Guardrails**: no sleep-state crashes and no throttled engines while a model is loaded.
- **Engines**: Basalt first, with llama.cpp and vLLM. Installed or adopted, verified,
  version-tracked, with rollback.
- **Models**: one library for Basalt packs, GGUF and safetensors, a catalog verified on
  RTX Spark, and Hugging Face downloads that resume and verify.
- **Serve**: an OpenAI and Anthropic compatible gateway with API keys, load on demand and
  idle unload.
- **Workbench**: chat, benchmarks, live vitals, logs and usage history.
- **Integrations**: one-step setup for coding agents, with a backup and an undo.

Spork sends no telemetry. The network traffic it makes is listed in
[docs/design.md](docs/design.md#74-network-traffic).

## Build from source

Requirements: Go 1.26 and Node 24 or newer.

```
cd web && npm ci && npm run build && cd ..
go build -o bin/ ./cmd/...
bin/spork version
bin/spork serve --demo
```

`spork serve --demo` runs Spork in the terminal with a pretend engine and pretend models,
and needs no GPU. Press Ctrl+C to stop it. `spork open` opens the workbench.

On Windows, `tools\build.ps1` does the same with limits that suit a machine with a model
loaded.

## Documents

| Document | Content |
|---|---|
| [docs/design.md](docs/design.md) | Product definition, architecture, decision log |
| [docs/roadmap.md](docs/roadmap.md) | Milestones, issues, order of work |
| [docs/field-notes.md](docs/field-notes.md) | What RTX Spark machines taught us |
| [docs/brand.md](docs/brand.md) | Look and voice |
| [AGENTS.md](AGENTS.md) | Rules for contributors |

## Names

Spork is an independent project. It is not made or endorsed by NVIDIA or by any laptop
maker. RTX Spark, Basalt, llama.cpp, vLLM and other names belong to their owners.
