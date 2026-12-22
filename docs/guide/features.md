# Features

This page lists what Spork does. Each section links to the page of the guide that has the
steps.

## Load on demand

Name a model in a request, and Spork loads it.

- **Load:** A request for a model that isn't loaded starts the load. The request waits.
- **Swap:** When another model is loaded and its replies end within 30 seconds, Spork unloads it
  and loads the model that the request names. A pinned model is never swapped out. To switch models
  from a coding agent, change the model name.
- **Idle unload:** An idle model unloads after the idle time that you set.
- **One gateway:** The gateway serves the OpenAI API and the Anthropic API at one local
  address. Once an API key exists, every request except the health check needs a key. A key needs
  the scope `inference+models` to start a load.

Load on demand is on by default for Basalt models. To add other engines, set
`gateway.on_demand_engines`.

For the steps, see [Serving](serving.md).

## Built for Basalt

[Basalt](https://github.com/jesdga95/basalt) is the fastest engine measured on RTX Spark.
The table shows the speed of one request on the reference machine.

| Model | Engine | Conversation (tokens/s) | Prompt (tokens/s) | Load time |
|---|---|---:|---:|---|
| Qwen4 35B-A3B | **Basalt**, NVFP4 | **124** | 6,300 to 7,400 | 13 to 16 s |
| Qwen4 35B-A3B | **Basalt**, MXFP8 | **98** | 4,500 to 5,400 | 25 to 34 s |
| Qwen4 35B-A3B | [vLLM](https://github.com/devjeonghwan/vllm-for-rtx-spark), FP8 | 48 | 2,500 to 3,800 | Minutes |
| DeepSeek V4.1 Flash, IQ1_M | **Basalt** | **25** | 880 | 20 s |
| DeepSeek V4.1 Flash, IQ1_M | [llama.cpp](https://github.com/ggml-org/llama.cpp) | 15 to 18.5 | 40 to 96 | 32 to 56 s |

The Qwen4 rows use different quantizations. For the conditions of each measurement, see
[Engine comparison](../field-notes.md#engine-comparison).

Spork sets up and maintains Basalt:

- Installs and updates Basalt from the **Engines** tab of the **Models** page.
- Verifies the signature and the checksum of each release.
- Builds the Python environment that Basalt needs. Spork never changes your system Python.
- Keeps versions side by side. You choose the default version.
- Starts each model with its full context length.

For the steps, see [Engines](engines.md).

## Hugging Face

Spork uses the Hugging Face Hub API directly. You don't need Python or another download
tool.

- Search the Hub from the **Discover** tab of the **Models** page, by format and by task.
- Choose a pack, a quantization, or a checkpoint. Spork selects the files.
- A download checks the free space, resumes after a stop, and is verified against the
  SHA-256 that the Hub publishes.
- Spork reads your Hugging Face token from its standard location. Spork never prints or
  logs the token.

For the steps, see [Models](models.md).

## More features

- **Doctor:** Grades the machine and explains each finding. Run `spork doctor`.
- **Engines:** On RTX Spark, runs the copies of [llama.cpp](https://github.com/ggml-org/llama.cpp) (GGUF)
  and [vLLM for RTX Spark](https://github.com/devjeonghwan/vllm-for-rtx-spark)
  (safetensors) that are on your disk.
- **Library:** Lists the models in all your model folders.
- **Coding agents:** Sets up Claude Code, Codex, OpenCode, Pi, OpenClaw, and Hermes Agent
  in one step, with a backup and an undo. See [Coding agents](tools.md).
- **Workbench:** Chat, benchmarks, live GPU and memory readings, and usage history.
- **Another device:** Opens the workbench over HTTPS from another device on your network.
  See [Use the workbench from another device](network.md).

## Network use

Spork needs no account and sends no telemetry.

- Spork checks for new releases of the engines and of Spork once a day. To turn off the
  check, set `updates.check`.
- Spork contacts Hugging Face when you search, when you open a repo (also from an address), or when you download.
- [Network traffic](../design.md#74-network-traffic) lists every connection that Spork
  makes.
