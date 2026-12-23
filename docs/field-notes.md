# RTX Spark field notes

These notes record what local models taught us on an RTX Spark laptop and what Spork does
about each lesson. Each note has an ID so code, checks and issues can reference it.

Each note names its evidence:

- **Measured**: seen and measured on the reference machine.
- **Upstream**: stated in the documentation of the engine or of Windows.
- **Reported**: reported by reviewers or other owners. Not measured here.

**Reference machine**: ASUS ProArt P16 (H7607BA), NVIDIA RTX Spark N1X (20 CPU cores, one
Blackwell GPU, one NPU), 128 GB of memory with 96 GB given to the GPU, Windows 11 Pro on
Arm (build 28000), NVIDIA driver 621.12. Other RTX Spark devices are untested until
someone runs the checks on them. Add the device and the date when you confirm a note on
another machine.

## Machine and Windows

| ID | Lesson | Evidence | What Spork does |
|---|---|---|---|
| FN-01 | The laptop crashes when it enters Modern Standby with a model in memory: bugcheck `0x19C` (`WIN32K_POWER_WATCHDOG_TIMEOUT`), logged as Kernel-Power 41 with connected standby in progress. The trigger on battery was the idle sleep timeout. | Measured, more than once | Sleep guard (design 3.2). |
| FN-02 | Holding the display awake all the time would also stop the screen saver, which an OLED panel needs. Holding it only in the last 45 seconds before the display would turn off is enough. | Measured | The sleep guard's display rule. |
| FN-03 | Closing the lid and pressing the power button are not stopped by a power request. | Measured | Lid and suspend policy. The UI says so before the user relies on it. |
| FN-04 | S3 sleep does not exist on this platform. The only sleep is Modern Standby. | Measured | Spork never relies on S3 sleep and never offers it. |
| FN-05 | Windows power throttling (EcoQoS) runs an engine's CPU-side decode loop at about a third of its speed: 16 tokens per second instead of 45 to 50. It applies to background processes and to every process the engine starts later. | Measured | Throttle guard on the whole process tree, repeated while the engine lives. |
| FN-06 | The firmware gives the GPU a fixed share of memory. Windows sees only the rest: about 30.5 GB of 128 GB with a 96 GB share. A change needs a restart. The setting lives in the OEM tool (MyASUS on the reference machine) or in the NVIDIA app. | Measured; other devices Reported | Machine identity reads the share from the driver. Doctor check `memory.share` explains the trade and names the tool. |
| FN-07 | Windows charges GPU allocations and page-locked RAM to the commit limit (RAM plus page file). With a 96 GB share the page file needs at least 98,304 MB initial size, or loads fail with free GPU memory. | Upstream (vLLM port, Basalt) and Measured | Doctor check `memory.pagefile`. The fit model includes commit. |
| FN-08 | The driver refuses to page-lock more than part of Windows RAM. With 30.5 GB visible, locking 12.7 GB failed and 8.3 GB worked. | Measured | Fit model limit "locked RAM". Recipe rules cap the RAM tier by the RAM that Windows sees (FN-46, design 6.1). |
| FN-09 | Free Windows RAM matters even when every weight is on the GPU. When available RAM fell to the engine's floor, prompt speed dropped from about 6,300 to 790 tokens per second. | Measured | Home shows RAM headroom against the engine's floor. Doctor names the largest RAM users. |
| FN-10 | WSL takes its memory from Windows RAM, not from the GPU share. A 20 GB cap in `.wslconfig` can leave Windows with almost nothing while a model is loaded. | Measured | Doctor check `env.wsl`. |
| FN-11 | `nvidia-smi` lists two devices: the GPU, then the NPU with empty fields. | Measured | Telemetry takes the GPU by name and never by position. |
| FN-12 | "Shut down" with Fast Startup is not a cold start. Some stuck power states clear only after a real restart. | Measured; Reported | No check: Doctor does not report on power settings (design D51). |
| FN-13 | The Windows power mode changes GPU throughput. One owner measured 54.7 against 66.4 TFLOPS. | Reported | No check: Doctor does not report on power settings (design D51). |
| FN-14 | The Wi-Fi adapter of the reference machine can stop with device error code 10 after many standby cycles. A restart fixes it. | Measured (this device only) | Doctor check `device.wifi`, shown only when the adapter reports a problem. |
| FN-15 | Python on Windows writes to a legacy code page by default, and engine logs hold progress-bar characters. | Measured | Spork sets UTF-8 for every Python child and splits log lines on carriage returns too. |
| FN-16 | A process that was just stopped can hold its files for a moment. | Measured | Deletes after a stop are retried. |
| FN-17 | Symbolic links need Developer Mode or administrator rights. | Measured | Spork never needs links. Downloads are plain folders. |
| FN-18 | Stopping the antivirus changed no benchmark. | Measured | Spork never suggests turning protection off. |
| FN-19 | A display-attached GPU can hit the driver timeout (TDR) under long kernels. | Upstream (Basalt) | Doctor information only. |
| FN-20 | A power request that requires the display stops a blank screen saver from starting. A request that requires only the system does not stop it. | Measured | The sleep guard (design 3.2) holds a system request while a model is loaded, and a display request only as FN-02 says. An engine can hold the display request itself, and Spork cannot release that request. |
| FN-21 | A machine reading can hold memory that is gone by the time of a load. Before a Basalt load, the kept reading showed 79 GiB committed of a 126.5 GiB commit limit and 8 GiB of available RAM. The pack then loaded with 55.1 GiB of weights and an 8 GiB RAM tier, which FN-07 also charges to commit. The same pack had loaded and unloaded three times, and the daemon had restarted twice, within a few minutes before the read. A later read explains it. After an unload the commit charge fell from 92.7 GiB to 35.1 GiB within 3 s, and the sample at the moment of the stop still held the engine's memory. A reading that counts the samples of the first seconds after a stop therefore holds the ended engine. A load after 90 s without an engine kept a reading of 35.0 GiB. | Measured (December 2026, reference machine) | The fit model leaves out the samples of the first 6 s after an engine ends (design D90). The commit charge of a Basalt load is a soft term (design D85, D90). |
| FN-78 | Linux does not enforce `CommitLimit` in the overcommit modes 0 (the default) and 1. Under WSL2, `/proc/meminfo` shows the virtual machine: by default half of the RAM of Windows, and a swap file of a quarter of it. The free space of the Linux disk is that of a virtual disk of up to 1 TB, also when the Windows drive has less. NVIDIA states that pinned memory is limited under WSL2 and gives no number. | Upstream (Linux kernel, Microsoft, and NVIDIA documentation) | Spork reads `MemAvailable` and `statfs`. The fit model runs no commit or page-file rule on Linux unless the limit is enforced (design 5.2). |

## Basalt

Repository: [jesdga95/basalt](https://github.com/jesdga95/basalt).

| ID | Lesson | Evidence | What Spork does |
|---|---|---|---|
| FN-30 | `basalt serve` is three processes: a launcher, a Python server, and one engine per loaded model. The launcher's job object stops the others when it ends. | Upstream; Measured | The adapter owns and stops the launcher. The throttle guard covers the tree. |
| FN-31 | `/health` answers 200 before the load starts. Ready means `loaded` is true and `loading` is false. | Upstream; Measured | The adapter's readiness rule. Spork starts the server with `--health-loading 503`. |
| FN-32 | The release archive holds no cuBLAS libraries and no Python environment. It needs `cublas64_13.dll` and `cublasLt64_13.dll` beside the binary, and `uv sync`. Windows on Arm needs driver branch R616 or newer, whatever the manifest's minimum says. | Upstream; Measured | Managed install performs each step and runs the engine's `doctor`. It copies the two libraries from a healthy copy that Spork knows. When no copy has them, it downloads the `libcublas` archive that Spork pins from NVIDIA's CUDA redistributables (FN-45) and takes only the two libraries and NVIDIA's licence file from it. Doctor check `engine.basalt` names a missing library and a driver older than R616. |
| FN-33 | The server takes its key from an argument or a file. Behind a gateway every request looks local, so the server would read any local file named as an image. | Upstream | Key by file only. `--image-remote-only` always. |
| FN-34 | Metrics need the key, and the Prometheus form needs `?format=prometheus`. | Upstream; Measured | The adapter's metrics reader. |
| FN-35 | Idle sleep and parking a model in RAM work on Linux only. | Upstream | Spork's own idle unload. On Linux the settings form offers `idle-sleep`. It hides the settings that park a model, because one engine process serves one model. |
| FN-36 | Two models cannot share one GPU. A second model means a swap. | Upstream | Basalt instances are exclusive in admission. |
| FN-37 | A start refused for its settings exits with code 78 and must not be retried. `basalt config check --json` validates settings without a start. | Upstream | Failure classification. Recipe validation before a start. |
| FN-38 | `--gpu-plan` gives a memory plan without a load, but it opens a CUDA context. | Upstream | Used for fit only when the GPU is free. |
| FN-39 | Recipes that work with a 96 GB share: Qwen4 35B-A3B (NVFP4 or MXFP8) with `max-context 1048576`, `kv int8`, `resident-budget-gib 8`; DeepSeek V4.1 Flash IQ1_M with `vram-reserve-mib 2048`, `resident-budget-gib 8`. Without the RAM cap the larger packs fail to load. | Measured | The cap on the experts in RAM is a recipe rule by split (FN-46). The values that belong to one model wait for catalog rules. |
| FN-40 | A pack converted locally has no tuned drafter and decodes slower than the published pack. | Upstream | Prep says so before a conversion. The catalog prefers published packs. |
| FN-41 | The converter ships only in the source tree. `--force` overwrites a pack and `--stream-shards` deletes the source files. | Upstream | Prep never passes either flag and never overwrites a pack. |
| FN-42 | Forks add flags that the official binary refuses. | Measured | The adapter reads the build's own flag table and offers only what the build accepts. |
| FN-43 | The server has no embeddings route. | Upstream | The gateway reports capabilities per model. |
| FN-44 | A release has a signed manifest `release.json` (minisign) whose trusted comment is `basalt v<version>`. The archive unpacks to one top folder `basalt-v<version>-<platform>` with `bin`, `serve`, `pyproject.toml` and `uv.lock`, and no `.venv`. A virtual environment that `uv` makes holds absolute paths, so it does not survive a move of its folder. | Upstream | The managed install checks the comment and the version against the release asked for, checks the layout, and makes the environment in the final folder. |
| FN-45 | NVIDIA's CUDA redistributables have a `windows-arm64` `libcublas` archive from CUDA 13.4.1 on. It holds `bin/arm64/cublas64_13.dll` and `bin/arm64/cublasLt64_13.dll` under one top folder, and NVIDIA's licence as `LICENSE`. The manifest `redistrib_<cuda>.json` states its address, size and SHA-256. The signed manifest of Basalt names the CUDA release of each archive (`cuda_version`), 13.5.0 for windows-arm64 in v0.10.0. | Upstream | The managed install pins the archive of that CUDA release and downloads it only when no known copy has the libraries. |
| FN-46 | The cap on the experts in RAM (`resident-budget-gib`) that lets a pack load depends on the RAM that Windows sees. With 96 GB to the GPU (30.49 GiB visible): the DeepSeek V4.1 Flash IQ1_M pack, larger than the share, failed with no cap, 16 and 12 GiB, and loaded with 8 GiB; the Qwen4 35B-A3B MXFP8 pack (61.9 GB), which fits the share, failed with no cap (out of memory) and loaded with 8 GiB. With 80 GB to the GPU (46.49 GiB visible): the DeepSeek pack failed with no cap and with 20 GiB, and loaded with 16 GiB and with 10 GiB (10 GiB was slower: 20.3 against 22.7 tokens per second in conversation); the Qwen4 MXFP8 pack loaded with no cap. The engine's own limit, 45 % of Windows RAM, is above values that failed (12 GiB under 13.7 GiB). Basalt 0.8.0, December 2026. Not measured: 64 GB or less to the GPU, a share between 80 and 96 GB, 112 GB or more. | Measured | Recipe rules `basalt-resident-budget-ram30` (8 GiB, every pack) and `basalt-resident-budget-ram46` (16 GiB, a pack larger than the share) propose the cap at these two splits only (design 6.1). |
| FN-47 | With `kv-pool on`, the default, the KV pool grows as conversations grow and shrinks as they end. `kv-pool full` and a token count hold a floor from the start, and a start whose floor does not fit is refused. A pack of 55.1 GiB that states 1,048,576 tokens loaded in about 19 s, three times in a row, with that context, `resident-budget-gib 8`, and no `kv` or `kv-pool`. The fit model's estimate of its full-context cache was 126 GiB, above the 96 GiB share. After the load the GPU held 54.9 to 57.9 GiB, against 3.9 GiB with no engine, so the pool right after a load is under 3 GiB. The commit charge went up by 54.5 to 57.5 GiB, and the available RAM fell by 2.7 GiB. | Upstream (`basalt serve --help`, 0.8.0); Measured (December 2026, reference machine) | With `kv-pool` unset or `on`, the fit model counts the full-context cache as a soft term (design D85). |
| FN-48 | With `resident-budget-gib 8`, a pack of 55.1 GiB whose weights fit on the 96 GiB share put 1.5 GiB of weights in RAM and 50.5 GiB on the GPU. The engine log of the load reads `auto ram-experts=0.0GB pool=19`, `placed ram 1.5GiB` and `loaded 52.0GiB cuda0=50.5GiB ram=1.5GiB`. The available RAM fell by 2.7 GiB at the load, from 10.8 GiB to 8.1 GiB. The help says that the cap holds the experts that the GPU does not hold. The log does not say what the 1.5 GiB holds, and one load does not show whether it changes with the pack. | Measured (December 2026, reference machine); Upstream (`basalt --help`, 0.8.0) | The fit model counts the RAM tier of a Basalt load with a cap as the weights that the placement leaves off the GPU, at least 1.5 GiB as an estimate and at most the cap, in the Windows RAM and commit limits. The locked-RAM limit counts the cap (design D87). |
| FN-49 | Basalt v0.10.0 publishes `linux-x64` and documents WSL2. It needs glibc 2.38, `GLIBCXX_3.4.32`, driver branch R580 or newer, and the cuBLAS libraries of the system, `libcublas.so.13` and `libcublasLt.so.13`. WSL2 has driver-library and pinned-memory limitations. The `linux-x64` archive of v0.10.0 holds 287 regular files under one top folder, with no link and no folder entry: 102.6 MB packed, 252.8 MiB unpacked, and `bin/basalt` alone is 242.3 MiB. Its `pyproject.toml` asks for Python 3.12 through 3.14. The uv 0.14.0 archive for Linux x86-64 holds `uv` and `uvx` in one top folder, and its SHA-256 is the one that Spork pins. Under WSL2, `nvidia-smi` is in `/usr/lib/wsl/lib`, and a shell that is not a login shell does not have that folder on its path. An install of v0.10.0 by a source build of Spork ended well in 8 seconds on WSL2 with Ubuntu 24.04 (glibc 2.39), an RTX 5080, driver 610.88 and cuBLAS 13.4.1 from the CUDA toolkit of the system. The engine's `doctor` reported the driver (CUDA 13.3), the GPU, cuBLAS at its path in the toolkit, RAM, Python 3.14.11 and a free port, each `ok`. Its `--json` answer holds one object. Its `checks` field lists one entry per check, with an `id`, a `status` and a `message`. The IDs are `driver`, `gpu`, `cublas`, `ram`, `python` and `port`. The status is `ok`, `warn` or `fail`. With the cuBLAS libraries hidden from the process, the doctor ended with code 1. Its `cublas` check had the status `fail`, and its message named `libcublasLt.so.13`. Spork loaded a Basalt pack of about 10 GB of GPU memory on the RTX 5080 (16 GB) in 23.0 s, and a chat request through the gateway got an answer. Before D91, after a restart of the daemon, Spork did not take the running engine back. It logged that the saved process runs another program, marked the instance stopped, and left the engine running. While the instance showed as stopped, the engine still held about 10 GB of GPU memory. The memory was freed when a person ended the engine by hand. On Linux, `basalt serve` replaces itself with `.venv/bin/python -m serve.server` through `exec`, so the process ID and the start time stay and the program name becomes `python`. The engine is a child of that process. On Windows the launcher stays and waits. Since D91, Spork takes such an engine back when the saved boot ID is equal to the one of now. On WSL2 with Ubuntu 24.04 and an RTX 5080, after a restart of the daemon, the instance was `ready` with the same instance ID, port and start time. The first process had the name `python`, and the saved program was `basalt`. The boot ID in the state file was equal to the one of the system. One chat request through the gateway answered, and an unload then ended the process and freed its GPU memory. Not measured: an install where cuBLAS is absent from the system, Linux without WSL2, and a restart of the system. | Upstream (source of v0.10.0); Measured (the two archives, read and not run; one install, one load and one restart test on WSL2, December 2026; one take-over test of a running engine on WSL2, by the maintainer) | Spork selects the tar.gz asset and uses `bin/basalt` and `.venv/bin/python`. It downloads no cuBLAS on Linux: the engine's own `doctor` checks that the loader finds the libraries. When that `doctor` fails, the status of its `cublas` check decides between `cublas_not_found` and `doctor_failed`. Spork proves the first process by its process ID, start time and boot ID, and not by its program name (D91). Spork does not pass `LD_LIBRARY_PATH` to Basalt, so they must be in the `ldconfig` cache. Spork looks for `nvidia-smi` on the path and then in the WSL2 folder. The unpack refuses a link, so an archive with one fails the install. |
| FN-80 | A chat request with `reasoning_effort` set to `none` turns thinking off (v0.8.0 and v0.10.0). `mistral5` and `museglimmer` read `none` as `low`, so they still think. `inkling2` has a `none` level of its own and still writes a short thinking block. The model row lists `none` for `museglimmer` and `inkling2`, and that list alone is no proof. | Upstream | The adapter compares the prompts that `/apply-template` renders with and without the field, and with `low`. Chat shows the **Thinking** switch only when the field acts. |
| FN-85 | On a WSL2 machine with an RTX 5080 (16 GB of GPU memory), Qwen4 35B-A3B NVFP4 (32.0 GB) loads in 23 to 25 s and runs at 239 to 244 tokens per second in the conversation case (v0.10.0, two runs). Muse Glimmer 1.5 30B NVFP4 (18.0 GB) does not load at any context. | Measured | The catalog shows the speed with its device. |
| FN-86 | On a WSL2 machine with an RTX 5080 (16 GB of GPU memory), with Basalt v0.10.0, two official packs read a part of their weights from the disk. Qwen3.8 Flash-Next NVFP4-DQ6_K (a file of 122.6 GiB) loads in 130.8 s. The engine reports a model of 67.8 GiB against 34.7 GiB of free GPU memory and RAM: 9.0 GiB go to the GPU, 18.4 GiB to RAM, and 35.3 GiB of experts stay on the disk. It runs at 9 to 12 tokens per second in the conversation case, and the first token takes 9.3 to 9.6 s. Mistral 5 Nano MXFP4 (a file of 55.1 GiB) loads in 33.3 s, with 4.3 GiB on the GPU, 28.9 GiB in RAM and 18.8 GiB of experts on the disk. It runs at 50 to 73 tokens per second with short prompts. A prompt of 500 words ends with `an illegal memory access was encountered`, also with `kv=int8` and with a context of 32,768 tokens. | Measured (December 2026) | The catalog records the failure of Mistral 5 Nano for a GPU with memory of its own (D1517-2). The failure stays until a measurement of a later Basalt shows it gone. The catalog holds the conversation speed of both packs for a GPU with memory of its own. |

## llama.cpp

Repository: [ggml-org/llama.cpp](https://github.com/ggml-org/llama.cpp).

| ID | Lesson | Evidence | What Spork does |
|---|---|---|---|
| FN-50 | The CUDA runtime libraries must sit beside `llama-server.exe`. | Reported (NVIDIA guide); Measured | The install puts the CUDA runtime files beside the program and checks them. A missing file ends the install with `runtime_library_missing`. Doctor check `engine.llamacpp` names a missing runtime library. A load without the libraries fails with `missing_library`. |
| FN-51 | A MoE model larger than memory runs with the Unsloth build's GPU expert cache: `cache-ram 0`, `load-mode mmap`, `lazy-mode on`, `cpu-moe`, and an expert cache of the GPU share minus a reserve (15,000 MiB for 1-bit, 18,000 MiB for 2-bit). Without `LLAMA_MOE_CACHE_DEVICE=0` the load ran out of memory. | Measured | Catalog rules that need the build's capability. The reserve is relative, so a recipe survives a change of the share. |
| FN-52 | Speed climbs over the first requests as the expert cache fills: 8.5 to 15.8 tokens per second. | Measured | Bench runs a warm-up and says so. |
| FN-53 | `llama-server` has no config file. Every setting is an argument, and each argument has an environment twin (`LLAMA_ARG_*`). | Upstream | Recipes render to arguments. The key goes in `LLAMA_API_KEY`. The twins are refused in a recipe's environment. |
| FN-54 | Its counters move only when a request ends, and it has no request counter. The context length is under `meta.n_ctx`. | Measured | The metrics normaliser. Speeds show the last finished request. |
| FN-55 | The startup memory probe prints an alarming line that is expected. | Reported (NVIDIA guide) | Spork dims these lines in the log and does not count them as a cause. The adapter sets them aside when it classes a failed start. |
| FN-56 | A live install of the upstream build, release `b13563`, from an empty folder took 12 s. The copy reports version `b13563-cf11ccf42` and health `ok`. It holds `llama-server.exe`, and `cublas64_13.dll`, `cublasLt64_13.dll` and `cudart64_13.dll` beside it. Not measured: the Unsloth build, a model load with the copy, and an install from the **Engines** tab. | Measured (December 2026, reference machine) | The managed install of the upstream build checks both archives, puts the runtime files beside the program, and runs the program with `--version` only. |
| FN-81 | A chat request with `reasoning_effort` set to `none` turns thinking off when the chat template has a switch (b13171 and b13504). The Unsloth build of b13171 was not read. | Upstream | The same check as Basalt (FN-80). A template that only prints the effort as a word, with no rule for `none`, has no switch: the `none` prompt is the `low` prompt with one `low` changed to `none`. Chat shows the **Thinking** switch only when the field acts. |

## vLLM (Windows Arm64 port)

Repository: [devjeonghwan/vllm-for-rtx-spark](https://github.com/devjeonghwan/vllm-for-rtx-spark).

| ID | Lesson | Evidence | What Spork does |
|---|---|---|---|
| FN-60 | Only one API server process works. | Measured | `api-server-count: 1` is managed. |
| FN-61 | Most models need `attention-backend: TRITON_ATTN`. | Measured | The vLLM adapter sets it when a start names no backend. |
| FN-62 | The FP8 linear kernel needs a module the wheel lacks. FP8-at-load and ModelOpt checkpoints need `VLLM_DISABLED_KERNELS=B12xTensorFP8ScaledMMLinearKernel`. | Measured | Catalog rule (environment). |
| FN-63 | The n-gram embedding table must stay on the GPU. In RAM it is page-locked and the start fails. | Measured | Catalog rule. |
| FN-64 | The port builds a disk cache of about 29 GB per checkpoint and leaves old ones behind. | Measured | Spork does not manage this cache yet, and Doctor has no check of it. |
| FN-65 | Loads can take most of an hour. A manager that gives up before the engine's own timeout kills a healthy load. | Measured | The readiness timeout is never shorter than the engine's. |
| FN-66 | The port's install script fails on Windows PowerShell 5.1. | Measured | Managed install performs the steps itself. |
| FN-67 | Without a fixed KV cache size the engine takes the whole GPU. With one, two small models can share. | Measured | Admission: exclusive or budgeted. |
| FN-82 | A chat request with `reasoning_effort` set to `none` sets `enable_thinking` to false for the chat template (0.32.0). No route renders a chat request with that field. | Upstream | Chat shows no **Thinking** switch for a vLLM model. |
| FN-83 | A streamed chat request with `return_progress: true` makes the engine send `prompt_progress` (`total`, `cache`, `processed`, `time_ms`) in the chunks before the first token. Basalt sends it from v0.5.0 and llama.cpp from 2025-09-06. No such field was found in the source of the vLLM port. | Upstream | Each adapter takes the feature from an option that is newer than the field: `health-loading` for Basalt, which is absent in v0.7.0, and `cache-ram` for llama.cpp. The page asks for the reports only for an instance that has the feature, and shows them only as the engine reports them. |

## Serving in general

| ID | Lesson | Evidence | What Spork does |
|---|---|---|---|
| FN-70 | Two loads at once, or one load too many, crash a model that is already serving. | Measured | One load at a time, a queue, a generous overhead per instance. |
| FN-71 | Closing the connection to the engine stops the generation. | Measured | The gateway passes a client disconnect through. |
| FN-72 | A conversion reads the whole model from disk and can take hours. It slows a model that is serving and needs free RAM. | Measured | Prep runs one job at a time, holds the sleep guard, and refuses to start when RAM is short. On Linux the need is not measured, so prep shows a notice and starts. |
| FN-73 | An interrupted Hub update leaves the cache pointing at a snapshot with missing files. | Measured | The library picks the newest complete snapshot. |
| FN-74 | A unit test once stopped a real server. | Measured | Tests cannot reach real engines, the real home directory or real power settings. |
| FN-75 | Dividing per-request counters by wall time gives false spikes. | Measured | Speed is tokens over the engine's own decode time, and shows the last finished request. |
| FN-76 | Decode time runs from the first token to the last, so it covers one token fewer per request. | Measured | The speed formula subtracts one token per request. |
| FN-77 | A speculative decoding draft head runs only beside another model, so it cannot serve alone. A GGUF draft names an architecture in the llama.cpp architecture table. A checkpoint draft names a class in the vLLM speculative decoding table. A file name, a size or a folder shows nothing. | Upstream: llama.cpp and vLLM source, read on 2026-12-21 | The library gives a file the kind `draft` only when its architecture is in those lists. |
| FN-79 | An engine copy keeps the architecture names that it knows as text in its program files. Each name ends in a NUL byte. The `llama.dll` of llama.cpp b13595 and b13504 (Windows Arm64, CPU archive) holds all 192 and all 191 names of the source table `LLM_ARCH_NAMES` of those tags. b13595 adds `quark`. An Unsloth build, b13171-mix (same archive type), holds 187 of the 191 names of b13504. `aion`, `clef2`, `cohere_asr_v2` and `bienenelfe1` are absent there. The Basalt program (`basalt.exe` for 0.8.0, 0.9.0 and 0.10.0 on Windows Arm64, and `basalt` for 0.9.0 on Linux x64) equals the source table `src/models/registry_table.cpp` of its tag. `mistral5` is absent in 0.8.0. `museglimmer` is present only in 0.10.0. `llama`, `qwen3moe` and `phi3` are absent in all of them. | Measured (public release files, read and not run, December 2026); Upstream (source) | Spork reads the files and runs nothing. A name that is absent means that the copy cannot load the model. A name that is present proves nothing, so Spork never says that a copy can run a model. Not measured: a CUDA archive of llama.cpp. FN-84 has the Linux build and the scan time. vLLM has no such table, so Spork says nothing for it. |
| FN-84 | The llama.cpp b13595 release for Linux (x64 and arm64) holds its architecture names in `libllama.so.1.2.0`, and `libllama.so` links to it. `llama-server` and `libllama-server-impl.so` hold none. On x64 the linker stores `qwen2` and `bert` only as the ends of longer texts. No copy that was read splits its names across files. A scan of the Basalt 0.10.0 program (230 MB) takes about 0.48 s with a warm file cache. A read of that file without the file cache takes 0.08 s to 0.09 s, and 0.03 s with it, so a scan with a cold file cache takes under 0.6 s. That number is a sum: no single scan with a cold cache was timed. | Measured (December 2026, reference machine; public release files, read and not run); Upstream (source) | Spork trusts the files only when one file holds every anchor as a text of its own. A new name costs one more scan. Spork does not find a Linux copy of llama.cpp yet: it looks for `llama-server.exe` only, so the check has nothing to read there. |

## Reference speeds

Measured on the reference machine with Basalt 0.8.0. Tokens per second for a
conversation, a structured task and prose, then prompt processing.

| Model and pack | Conversation | Structured | Prose | Prompt |
|---|---:|---:|---:|---:|
| Qwen4 35B-A3B, NVFP4 | 124 | 297 | 94 | 6,300 to 7,400 |
| Qwen4 35B-A3B, MXFP8 | 98 | 207 | 79 | 4,500 to 5,400 |
| DeepSeek V4.1 Flash, IQ1_M (larger than memory) | 25 | 54 | 23 | 880 |

The Qwen4 NVFP4 pack (19.6 GiB on the GPU) loads in 13 to 16 seconds from an NVMe disk.

## Engine comparison

Measured on the reference machine in December 2026. Each number is the speed of one
request, in tokens per second.

| Model | Engine | Conversation | Prompt | Load time |
|---|---|---:|---:|---|
| Qwen4 35B-A3B | Basalt 0.8.0, NVFP4 | 124 | 6,300 to 7,400 | 13 to 16 s |
| Qwen4 35B-A3B | Basalt 0.8.0, MXFP8 | 98 | 4,500 to 5,400 | 25 to 34 s |
| Qwen4 35B-A3B | vLLM 0.32.0 (Windows Arm64 port), FP8 | 48 | 2,500 to 3,800 | Minutes |
| DeepSeek V4.1 Flash, IQ1_M | Basalt 0.8.0 | 25 | 880 | 20 s |
| DeepSeek V4.1 Flash, IQ1_M | llama.cpp (Unsloth build, GPU expert cache) | 15 to 18.5 | 40 to 96 | 32 to 56 s |

Conditions:

- The DeepSeek rows use the same weights. The Basalt pack was converted from the GGUF
  files. The model is larger than memory on both engines. Both conversation speeds use 96 GB for
  the GPU. The llama.cpp prompt speed and load time were measured with 80 GB for the GPU.
- The Qwen4 rows use different quantisations, so the weights differ. MXFP8 is the closest
  match to FP8.
- The Basalt numbers come from single benchmark runs with drafting on. With drafting off,
  Basalt runs Qwen4 at 70 (NVFP4) and 61 (MXFP8) tokens per second in conversation.
- The vLLM number is the median of real requests with a one-token draft head, not a
  benchmark run. The vLLM load time was not measured.
- No measurement compares the quality of the output.
- No measurement covers Qwen4 on llama.cpp, DeepSeek on vLLM, or vLLM with batching.
