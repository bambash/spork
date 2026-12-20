# Spork

**The local inference workshoppe for RTX Spark.** One utensil, every model.

Spork checks your RTX Spark laptop, installs and updates inference engines, finds models
that fit, and serves them to your agents and chat clients. It also keeps the laptop safe
while a model runs. One utensil, two jobs. That is the trick.

> **Status: early development.** Spork is not ready for daily use yet. See the
> [roadmap](docs/roadmap.md) for the plan.

## What Spork will do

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

You need Go 1.26 and Node 24 or newer.

```
cd web && npm ci && npm run build && cd ..
go build -o bin/ ./cmd/...
bin/spork version
bin/spork serve --demo
```

`spork serve --demo` starts Spork with a pretend engine and pretend models. You need no GPU.
Press Ctrl+C to stop it. Run `spork open` to open the workbench.

On Windows, `tools\build.ps1` runs the same build with limits for a laptop that already
has a model loaded.

## Documents

| Document | Content |
|---|---|
| [docs/design.md](docs/design.md) | Product definition, architecture, decision log |
| [docs/roadmap.md](docs/roadmap.md) | Milestones, issues, order of work |
| [docs/field-notes.md](docs/field-notes.md) | What RTX Spark machines taught us |
| [docs/brand.md](docs/brand.md) | Look and voice |
| [AGENTS.md](AGENTS.md) | Rules for contributors |

## Names

Spork is independent. It is not made or endorsed by NVIDIA or a laptop maker. RTX Spark,
Basalt, llama.cpp, vLLM and other names belong to their owners.
