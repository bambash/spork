# Troubleshooting

This page lists common problems by symptom, with the likely cause and what to do.

An error of Spork ends with a code in brackets, such as `[port_in_use]`. Search this page for the
code.

When nothing here helps, [open an issue](https://github.com/bambash/spork/issues/new/choose)
with the output of `spork version` and `spork doctor`. Read it first, and replace each private path,
user name and host name.

## Doctor reports a problem

Run `spork doctor`, or open the **Doctor** page. Each finding explains itself. These are the common
ones.

| Check | Finding | What to do |
|---|---|---|
| `driver.version` | The driver is older than the branch R616. | Install the newest driver for your device from the NVIDIA app or from the maker of the device, then restart Windows. CUDA does not work on Windows on Arm with an older driver. Under WSL2 on an RTX Spark, do this on Windows. |
| `driver.version` | On Linux, the driver is older than the branch R580 or than 580.95.05. | Install a newer driver from your distribution or from NVIDIA, then restart the machine. Under WSL2, update the driver on Windows. |
| `driver.version` | On Linux, the driver is a 615 driver before 615.71.09. | Update the driver. The [platform guide of Basalt](https://github.com/jesdga95/basalt/blob/v0.10.0/docs/platforms.md#release-archives) says that replies loop with these drivers. |
| `memory.pagefile` | The page file starts smaller than the GPU share, or Windows chooses its size. | Set the page file. See the steps under the table. |
| `memory.headroom` | Windows cannot commit more memory now, or Linux cannot with `vm.overcommit_memory` set to 2. | Close programs that use much memory before you load a model. On Windows, check the page file. |
| `memory.headroom` | Basalt can take more RAM than Windows can spare. This is on an RTX Spark under WSL2 with no memory limit on Spork. | Set `resident-budget-gib` in the launch settings of the model, or set a lower `memory` value in `.wslconfig` on Windows, or set `MemoryMax` on the systemd unit that runs Spork. Doctor does not read the launch settings, so this warning stays after you set `resident-budget-gib`. See [Memory under WSL2](guide/install.md#memory-under-wsl2) and [FN-88](field-notes.md). |
| `memory.share` | Information: the share of the GPU, and what Windows or Linux sees. | A larger share holds larger models and leaves Windows less RAM. Change it in the tool of the maker of the device or in the NVIDIA app, then restart. |
| `env.wsl` | The memory limit of WSL leaves Windows little RAM. | Set `memory` in the `[wsl2]` section of `.wslconfig` in your user folder, then run `wsl --shutdown`. |
| `runtime.vcredist` | The Visual C++ runtime for Arm64 is not installed. | Install it from Microsoft, at the address that the finding names, and run Doctor again. |
| `ports-free` | Another program holds a port of Spork. | See [The port is in use](#the-port-is-in-use). |
| `env.ports` | Information: other programs hold watched ports. | Nothing, unless Spork cannot start. |
| `network.wsl2` | Information: under the default network of WSL2, another device needs a forwarded port on Windows. | With the mirrored network of WSL2, nothing. Otherwise, forward the port on Windows, and name the address of Windows in `network.addresses`. See [Reach Spork under WSL2 from another device](guide/install.md#reach-spork-under-wsl2-from-another-device). |
| `storage.space` | A disk of Spork has little free space. | Free space, or choose a models folder on another disk. |
| `storage.unlisted` | Information: an item in the model folders is not in the model list, such as a link or an incomplete file. | From version 0.7.0, open the **Models** page. It lists each item and its reason. A script can read `GET /api/v1/library/notes`. Copy a linked model into the folder, or add the folder that holds it as a model folder. |
| `storage.wsl2` | A model folder is on a Windows drive under WSL2, and loads from it are slow. Under WSL2 on an RTX Spark, Qwen4 35B-A3B NVFP4 loaded in 200.1 s and 220.7 s from a Windows drive, and in 29.1 s to 31.1 s from the Linux disk ([FN-87](field-notes.md)). Spork moves and blocks nothing. | Copy the models to a folder on the Linux disk, and set it as the model folder. A copy takes the disk space twice until you delete the first one. See [Loads and speeds](guide/install.md#loads-and-speeds). |
| `storage.wsl2` | Information: Spork cannot read the mount table of Linux under WSL2, so it cannot tell whether a model folder is on a Windows drive. | Run Doctor again. If the information stays, check that you can read `/proc/self/mountinfo`. |
| `home-writable` | Spork cannot write to its home folder. | Check the access rights of the folder, or set `SPORK_HOME` to a folder that you can write to. |
| `home-access` | Another account can change files in the home folder, `engines`, or `tools`. | Spork does not start. Run `spork doctor --fix home-private` to make the home folder private. If the fix refuses, set `SPORK_HOME` to a folder that does not exist yet, and install the engines again in the new home. |
| `home-access` | Another account can read files in the home folder, `engines`, or `tools`. | Spork starts, and the secrets stay in the private `run` folder. To make the home private, run `spork doctor --fix home-private`. |
| `fleet-state` | Spork cannot read `state\fleet.json`, or the file is damaged or has another version, or an earlier damaged file is in `state`. | If Spork cannot read the file, see [`state_unreadable`](#spork-does-not-start). If the file is damaged or has another version, the next start moves it aside, and a loaded model keeps running. Restart the computer to free the model's memory, then delete a file that was moved aside. |
| `stores-readable` | Spork cannot read one or more of its files, such as `state\notifications.json`. | See [Spork cannot read one of its files](#spork-cannot-read-one-of-its-files). Spork does not change these files until it can read them. |
| `stores-readable` | Spork moved a damaged file aside, such as `state\notifications.unreadable-<UTC time>.json`. | Spork started that list again from empty. Delete the file that is named when you do not need it. |
| `engine-dirs-access` | Another account can change files in a folder of `engines.dirs`. | Change the access rights of the folder, or remove it from `engines.dirs`. Spork does not change it. |
| `device.wifi` | A network adapter reports a problem. | Restart Windows. On the reference machine the Wi-Fi adapter can stop after many standby cycles. |
| `machine.identity` | Information: a Linux x86-64 machine with an NVIDIA RTX GPU. | Nothing. Basalt needs a Blackwell GPU on this machine. The checks for an RTX Spark are skipped. |
| `machine.identity` | Information: an RTX Spark under WSL2. | Nothing. WSL2 does not show the model of the device. |
| `machine.identity` | Warning: the machine is not an RTX Spark, or Spork cannot tell. | On Linux x86-64, check that `nvidia-smi` lists your RTX GPU. Under WSL2 on an RTX Spark, check that `nvidia-smi` lists the GPU. On another machine, the checks for an RTX Spark are skipped. |
| `machine.identity`, `driver.version`, `engine.basalt`, `engine.llamacpp`, `engine.vllm` | The evidence has the row **GPU facts**, such as "3 minutes old, because the NVIDIA tool did not answer in time". | Nothing, when the machine is busy. Spork uses the facts of the last answer. If the row stays, run `nvidia-smi` in a terminal and check that it answers. |
| `runtime.basalt` | On Linux, the system lacks something that Basalt needs: a cuBLAS library, glibc 2.38, `GLIBCXX_3.4.32`, or a Blackwell GPU. | The row **cuBLAS source** shows which source Basalt uses. If the copy of Basalt has no libraries, remove it on the **Engines** tab and install it again. Or install the cuBLAS package of CUDA 13 and run `sudo ldconfig`. Or set `spork config set engines.cublas_dir <folder>` to a folder that holds both libraries, then restart Spork. For glibc or `GLIBCXX`, use a newer release of your distribution. For the GPU, use a machine with a Blackwell GPU. See [Linux and WSL2](guide/install.md#linux-and-wsl2). |
| `runtime.basalt` | `The folder of engines.cublas_dir cannot be used for Basalt.` or `The cuBLAS folder of this copy of Basalt cannot be used.` The text gives the reason, and it shows no path. | For the setting, correct the folder, or empty the setting with `spork config set engines.cublas_dir ''`, then restart Spork. For a copy, remove it on the **Engines** tab and install it again. |
| `runtime.basalt` | Information: `This system has no cuBLAS libraries yet.`, or `This system lacks <library> for now.` for one of them. | Nothing. The install of Basalt uses the libraries of the system when it has them, and downloads them when it does not. |
| `runtime.basalt` | `Spork could not read everything that Basalt needs from this system.` | Check that `/etc/ld.so.cache` exists and that you can read it. Run `sudo ldconfig`, then run Doctor again. If the warning stays, compare the output of `ldconfig -p` with the needs in [Linux and WSL2](guide/install.md#linux-and-wsl2). |
| `runtime.basalt` | Information: WSL2 limits the RAM that CUDA can pin. | Nothing, unless a load fails. See the [platform guide of Basalt](https://github.com/jesdga95/basalt/blob/v0.10.0/docs/platforms.md#wsl2). |
| `engine.basalt` | No engine is installed. | Open the **Engines** tab of the **Models** page and install Basalt. |
| `engine.basalt` | No engine can run. | Open the **Engines** tab and install the engine again. |
| `engine.basalt`, `engine.llamacpp`, `engine.vllm` | `<Name> <version> cannot run: <file> is missing.` The file is a library, such as `cublas64_13.dll`. | Open the **Engines** tab and install the engine again. The install puts the missing libraries beside the program. |
| `engine.basalt`, `engine.llamacpp`, `engine.vllm` | `<Name> <version> cannot run.` | Open the **Engines** tab and install the engine again. |
| `engine.basalt`, `engine.llamacpp`, `engine.vllm` | An install ends with `[engine_version_installed]`. The message says that the folder holds the version already, but the **Engines** tab lists no such copy. | An install that failed in Spork 0.6.0 or earlier can leave part of its folder. Delete the version folder that the message names, then install the version again. |
| `engine.basalt`, `engine.llamacpp`, `engine.vllm` | `<Name> <version> is installed, and the NVIDIA driver <version> is older than R616.` | Install the newest driver for your device from the NVIDIA app or from the maker of the device, then restart Windows. |
| `engine.vllm` | The launch settings of a vLLM model do not show an option after a change inside the vLLM environment, such as an editable install, a patched package, or an upgraded dependency. | Open the **Engines** tab and select **Check again** on the copy. The next use of vLLM reads the options again. |
| `engine.basalt` | `<Name> <version> is installed, and the NVIDIA driver <version> is older than R580.` | Install a newer driver from your distribution or from NVIDIA, then restart the machine. Under WSL2, update the driver on Windows. |
| `engine.basalt`, `engine.llamacpp`, `engine.vllm` | `<Name> <version> can run. Version <version> is available.` | Information. Open the **Engines** tab to install the update. |

On Linux, Doctor leaves out `memory.pagefile`, `env.wsl`, `env.ports`, `device.wifi`, `runtime.vcredist` and `runtime.webview2`. Doctor runs `runtime.basalt` on Linux only.

To set the page file, follow these steps:

1. Run `sysdm.cpl`. Choose **Advanced**, **Settings** under **Performance**, **Advanced**, then **Change** under **Virtual memory**.
2. Clear **Automatically manage paging file size for all drives**, choose the system drive, choose **Custom size**, and set the initial and the maximum size to at least the size that the finding names.
3. Choose **Set** and **OK**, then restart Windows.

A finding about the WebView2 runtime does not matter while you use the workbench in a browser.

## The laptop crashed while it slept

**Cause.** An RTX Spark laptop can crash when it enters Modern Standby with a model in memory.

- On the reference machine, Windows logged bugcheck `0x19C` and Kernel-Power event 41.
- On battery, the trigger was the idle sleep timeout.
- Closing the lid and pressing the power button also put the laptop to sleep.
- The sleep guard of Spork is not built yet. See field notes FN-01 and FN-03.

**What to do.** Do not let the laptop sleep while a model is loaded.

- Unload every model before you close the lid or leave the laptop: select **Unload** on the Models
  page, or run `spork stop --engines`. `spork stop` alone keeps the models loaded.
- While you serve, set the sleep timeouts in **Settings > System > Power & battery** so that Windows
  does not sleep on idle.

## The screen saver does not start while a model is loaded

**Cause.** An engine can hold the display on while it serves. A power request that requires the
display stops a blank screen saver from starting.

Spork cannot release a request that an engine
holds itself. See field note FN-20.

**What to do.** You can tell Windows to ignore the display request of one program:

1. Open a terminal as administrator.
2. Run `powercfg /requests`. Under `DISPLAY`, find the program that holds the request.
3. Run this command, with the name of that program:

   ```
   powercfg /requestsoverride PROCESS <program>.exe DISPLAY
   ```

To remove the override, run `powercfg /requestsoverride PROCESS <program>.exe` in an administrator
terminal. Spork does not set this for you.

## The model does not load

The **Models** page shows why a load failed, and one next step. Select **See why** on the row of the model. In the panel, open **Details** to see the failure code, the class and the engine log.

On Linux, some codes have other texts. See the second table in this section.

| The page says | What to do | Field note | Code |
|---|---|---|---|
| A library of the engine is built for another processor. | Install the engine again, from a build for Windows on Arm. | | `library_wrong_processor` |
| No model passed the checks of Basalt. Basalt probably does not run the architecture of this model. | Update Basalt, or choose another model. | | `model_not_supported` |
| This llama.cpp does not know the architecture of the model. | Update llama.cpp, or choose another model. | [FN-79](field-notes.md) | `architecture_unknown` |
| The engine copy does not know the architecture of the model, so Spork refused the load before it stopped the running model. | Update the engine on the **Engines** tab of the **Models** page, or choose another model. To try the load anyway, run `spork load` with `--ignore-unsupported`. | [FN-79](field-notes.md) | `model_not_supported` |
| The model was not ready in the time that this engine gets for a load, so Spork ended the engine. | Load the model again, because a large model can take a long time to load. | [FN-65](field-notes.md) | `ready_timeout` |
| The engine cannot read the model file. The file is incomplete or damaged, or this engine does not read its format. | Download the model again, then load it. | [FN-73](field-notes.md) | `model_file` |
| The expert cache probably did not fit in the GPU memory that was free. | Lower the expert cache size (`moe-cache-mib`) in the launch settings, and load again. | | `expert_cache_memory` |
| The model and its context probably did not fit in the GPU memory. Or Windows could not promise the GPU memory, because the page file is too small. | Load it again with a shorter context. | [FN-07](field-notes.md) | `gpu_memory` |
| The weights of the model fill the GPU memory, so no memory is left for the context. A shorter context does not help. | Choose another model. If another program uses the GPU, close it and load the model again. | | `weights_over_gpu_memory` |
| The engine probably tried to page-lock host memory for a table that must stay on the GPU, and the start failed. | Report it on GitHub with the vLLM version. | [FN-63](field-notes.md) | `vllm_host_memory` |
| The driver refused to lock the RAM that the engine asked for. It locks only part of the RAM that Windows sees. | Lower the RAM tier (`resident-budget-gib`) in the launch settings, and load again. | [FN-08](field-notes.md) | `locked_ram` |
| Windows reached its commit limit. The RAM and the page file together are too small for this load. | Read the page file finding. Spork does not change the page file for you. | [FN-07](field-notes.md) | `commit_limit` |
| Basalt kept so much of the model in RAM that the RAM ran out, so it stopped the load. | Set the RAM tier (`resident-budget-gib`) in the launch settings to the value that the engine log names, and load again. | [FN-97](field-notes.md) | `ram_tier_too_large` |
| The free RAM ran out while the engine loaded the model, so the engine stopped the load. | Close programs that use much RAM, and load the model again. If the RAM runs out again, choose a smaller model. | [FN-97](field-notes.md) | `ram_ran_out` |
| Windows probably ran out of free RAM while the engine loaded the model. | Close programs that use much RAM, and load the model again. | | `windows_ram` |
| The vLLM install probably lacks a Python module that this model needs. | Report it on GitHub with the vLLM version and the module that the log names. | [FN-62](field-notes.md) | `python_module_missing` |
| Basalt cannot load its cuBLAS libraries. | Install Basalt again. The install puts the two libraries beside the program. | [FN-32](field-notes.md) | `cublas_missing` |
| The NVIDIA driver is too old for this engine. Windows on Arm needs driver branch R616 or newer. | Update the NVIDIA driver, then load again. | [FN-32](field-notes.md) | `driver_too_old` |
| The NVIDIA driver is probably too old for this engine. Windows on Arm needs driver branch R616 or newer. | If Doctor also marks the driver, update the NVIDIA driver, then load again. | [FN-32](field-notes.md) | `driver_too_old` |
| Basalt probably kept too much of the model in RAM. A large pack needs a cap on the RAM that Basalt keeps. | Set the RAM tier (`resident-budget-gib`) in the launch settings, and load again. If Spork proposes a value there, use it. | [FN-39](field-notes.md) | `basalt_ram_tier` |
| The engine probably ran out of memory while it loaded the model. The log does not say which memory. | Load it again with a shorter context. | | `out_of_memory` |
| A CUDA runtime library is probably missing beside the llama.cpp program. | Install llama.cpp again. The install puts the runtime files beside the program. | [FN-50](field-notes.md) | `cuda_runtime_missing` |
| The engine probably could not load a library that it needs. | Install the engine again. | | `library_missing` |
| The engine refused the launch setting `{setting}`. | Open the launch settings, set `{setting}` back to its default, and load again. | [FN-37](field-notes.md) | `setting_refused` |
| The engine refused a launch setting. | Open the launch settings, remove the settings that you added, and load again. | [FN-37](field-notes.md) | `setting_refused` |
| Another program took the port of the engine while it started. | Load the model again. Spork picks a free port for each load. | | `port_in_use` |
| Every port of the engine port range is in use, so the engine has no port to listen on. | Unload a model, or close the program that holds the engine ports, then load again. | | `no_free_port` |
| The engine stopped suddenly. | Load the model again. If it stops again, report it on GitHub. | | `crash` |
| Spork does not know why the load failed. | Report it on GitHub, after you remove folder names from the log lines. | | `unknown` |

On Linux, the page says this for these codes:

| The page says | What to do | Field note | Code |
|---|---|---|---|
| A library of the engine is built for another processor. | Install the engine again, from a build for the processor of this machine. | | `library_wrong_processor` |
| The model and its context probably did not fit in the GPU memory. | Load it again with a shorter context. | | `gpu_memory` |
| The driver refused to lock the RAM that the engine asked for. Under WSL2, the driver limits the RAM that it locks. | Lower the RAM tier (`resident-budget-gib`) in the launch settings, and load again. | [FN-78](field-notes.md) | `locked_ram` |
| The system reached its commit limit, so the engine did not get the memory that it asked for. | Close programs that use much memory, and read the memory finding in Doctor. Then load the model again. | [FN-78](field-notes.md) | `commit_limit` |
| Linux probably ran out of free RAM while the engine loaded the model. | Close programs that use much RAM, and load the model again. | | `windows_ram` |
| Basalt cannot load its cuBLAS libraries. | Remove this copy of Basalt and install it again. The install downloads the libraries when the system has none. | [FN-49](field-notes.md) | `cublas_missing` |
| The NVIDIA driver is too old for this engine. Linux needs driver branch R580 or newer. | Update the NVIDIA driver, restart the system, then load again. Under WSL2, update it on the host system. | [FN-49](field-notes.md) | `driver_too_old` |
| The NVIDIA driver is probably too old for this engine. Linux needs driver branch R580 or newer. | If `nvidia-smi` shows a driver older than R580, update the NVIDIA driver, then load again. Under WSL2, update it on the host system. | [FN-49](field-notes.md) | `driver_too_old` |
| The engine probably could not load a library that it needs. | Install the engine again. If the load fails again, install the library that the engine log names on your system. | | `library_missing` |

The page names the setting in `{setting}` only when the log names a setting that the start sent.

In **Details**:

- The failure code and the class, in code font, and the message of the failure.
- The last lines of the engine log.
- Dimmed lines. An engine prints them at its start. They are expected, and they are not the cause.

**Report the problem on GitHub** opens an empty form. Spork sends nothing. Copy the lines that you need, remove each folder name, and paste them into the form yourself.

Other facts for the rows above:

- On Windows, the page file finding is `memory.pagefile` in Doctor. The steps to set the page file are under [Doctor reports a problem](#doctor-reports-a-problem).
- On Linux, the memory finding is `memory.headroom` in Doctor. It shows the commit limit only when the system enforces it.
- For `ram_tier_too_large`, open **Details** to read the engine log. The value is the number after `--resident-budget-gib`.
- For `ram_ran_out`, the engine stops a load when less than 1 GiB of RAM is free. On Linux, a memory limit on the service that runs Spork counts too, so you can also raise that limit.
- For `ram_ran_out` with a model that keeps a part of its weights in RAM, you can also set a smaller `resident-budget-gib`.
- For `out_of_memory` and `gpu_memory`, you can also close programs that use much RAM, check `memory.pagefile` in Doctor on Windows, or choose a smaller variant of the model.
- The driver check in Doctor is `driver.version`. The oldest branch is R616 on Windows on Arm, also for WSL2 there, and R580 on other Linux systems.
- For llama.cpp, the CUDA runtime libraries must sit beside `llama-server.exe` ([FN-50](field-notes.md)).
- On Windows on Arm, the two Basalt libraries are `cublas64_13.dll` and `cublasLt64_13.dll`. For a copy that Spork did not install, copy the two files beside its program yourself.
- Basalt needs `libcublas.so.13` and `libcublasLt.so.13` on Linux. From version 0.7.0, an install uses the first of these that has both: the folder of `engines.cublas_dir`, the system, or another copy of Basalt that Spork installed.
- When none has them, the install downloads them from NVIDIA's package `nvidia-cublas` on PyPI, up to 520 MB, after you can read NVIDIA's license notice.
- Basalt never gets the `LD_LIBRARY_PATH` of the person. Spork sets its own value to one folder.
- An install with the download was not tried on any system yet.
- For `port_in_use`, close the program that holds the port, or move the engine range with `engines.port_min` and `engines.port_max`.
- For `crash`, you can also run Doctor.

Other answers:

- **`model_load_failed`** from the gateway: a load on demand failed. The workbench shows why.
  - While nothing changes, Spork answers this at once for 15 minutes and does not try again.
  - With the class `out_of_memory`, the wait is 5 minutes. Close programs that use much memory, and send the request again after the time in `Retry-After`.
  - Load the model on the **Models** page: a load that a person starts always tries.
- **`model_load_failed`** with the class `model_pinned` from the gateway: no load ran, because the loaded model is pinned. Unpin or unload it on the **Models** page.
- **`model_load_failed`** with the class `model_wont_fit` from the gateway: no load ran, because the requested model has the fit label **Will not fit**. The loaded model stays. Follow the step in the message.
- **`model_load_failed`** with the class `model_known_failure` from the gateway: no load ran, because the requested model has a known failure on this kind of GPU memory. The loaded model stays. To use the requested model anyway, load it on the **Models** page.
- **`model_load_failed`** with the class `stop_unconfirmed` from the gateway: no load ran. See
  [An unload is not confirmed](#an-unload-is-not-confirmed).
- **`model_not_on_demand`** from the gateway: the model belongs to an engine that does not load on
  demand. Load it on the **Models** page, or add its engine under **Load on demand**. That control is in **Gateway and network settings** on the **Settings** page, so open that section first.
- **`key_scope`** from the gateway: the key has the scope `inference` and cannot start a load. Load
  the model first, or use a key with the scope `inference+models`.

## The engine fails during a request

From version 0.7.0, an error of the engine during a request has the code `engine_error`, and the model stays loaded. With Basalt, the row of the model then shows **Engine stopped**. With another engine, the row stays **Loaded**.

1. Send the request again. With Basalt, the engine loads the model again first, so the reply takes longer to start.
2. If it fails again, send a shorter prompt.
3. If a short prompt works and a long one fails, update Basalt on the **Engines** tab of the **Models** page, or choose another model.

| The row shows | Meaning |
|---|---|
| **Engine stopped** | The engine does not run. The next request starts it. |
| **Engine starts again** | The engine loads the model again. |
| **Loaded** | The engine answers requests. |

- With Basalt, the **Models** page shows how often the engine failed since the load. It shows what the engine said when the text is plain. Otherwise, it points to the engine log.
- With Basalt, `spork ps` shows `ready (engine stopped)` or `ready (engine starts again)`.
- With Basalt v0.10.0, Mistral 5 Nano MXFP4 ends a request with a prompt of 500 words in an error, on a WSL2 machine with an RTX 5080 (16 GB of GPU memory) ([FN-86](field-notes.md)). With Basalt v0.11.0 on the same machine, prompts of 500 and 5,000 words work ([FN-104](field-notes.md)).

## An unload is not confirmed

**Cause.** Spork stopped a model but could not confirm that its engine ended. The engine can still
hold GPU memory, so Spork loads no model.

**What to do.**

1. Run `spork ps`. It shows the model whose unload is not confirmed, and that model is the one to unload.
2. Unload that model with `spork unload MODEL`, where MODEL is the model ID that `spork ps` shows.
   If that fails, read the message. `spork ps` shows the process IDs that may still run.
3. Check that each process is the engine, and end it, as
   [A process was left running](#a-process-was-left-running) says.
4. Unload the model again. Spork then confirms that the engine ended, and loads work.

Spork ends only a process that it can prove is its own.

## A process was left running

**Cause.** Spork started again and found a process that it could not prove to be its engine,
so it did not stop it. The process can still hold GPU memory.

**What to do.**

1. Find the process ID and the program name in the message. The **Models** page and `spork ps` show
   the message.
2. Check that the process is the engine:
   - On Linux, run `ps -ww -o args= -p PID`, where `PID` is the process ID. The `-ww` option
     prints the whole command line. For Basalt on Linux, the output contains `serve.server`.
   - On Windows, open the **Details** tab of Task Manager, and read the **Command line**
     column for the process ID. Task Manager does not show that column until you add it.
     Right-click a column heading, select **Select columns**, and select **Command line**.
3. End the process:
   - On Windows, select the process ID in the **Details** tab, and select **End task**.
   - On Linux, run `kill PID`, where `PID` is the process ID.

When one of several processes ends, the message names the ones that still run. The message goes
away when the last one ends. Until then:

- You can load another model, when enough memory is free.
- You can delete the model or the engine copy that the process uses. On Linux, the disk space
  comes back when the process ends.
- On Windows, a file that the process holds stays on the disk, and Spork names the file or the
  folder. End the process, then delete again.

## A loaded model stays in the state starting

**Symptom.** After Spork starts again, a model that was loaded stays in the state **Starting**.
The text under it says that Spork cannot read the key file of the engine.

**Cause.** Another program holds the file, or your account cannot read it. The engine keeps
running, and Spork sends it no requests.

1. Wait a minute. Spork reads the file again every 2 seconds, and the model is then ready
   without a new load.
2. If the state stays, close the program that holds the file, such as a backup or antivirus
   program.
3. Check that your account can read `fleet.key` in the folder of the instance, under
   `run\instances` in the home folder.

To stop waiting, unload the model and load it again. Do not delete the file: Spork then stops
the engine.

On Linux, **Unload** and a deleted key file both leave the engine of a model that has no boot ID in
its record running, and Spork lists it as left running; it can still hold memory, so end it as the
section **A process was left running** says.

## A model is missing from the list

Spork leaves out a GGUF model that it cannot serve. The daemon log, `logs\daemon.log` in the home
folder, says why. Every warning gives `path`, the file that Spork read.

| Warning | Cause | Log attributes | What to do |
|---|---|---|---|
| `a file of a split GGUF set is missing, so the model is left out` | A model in several files has a missing file, or fewer or more files than its set states. | `files` and `found` when the number differs. `file`, `files` and `name` for a missing file. | Download the missing file into the same folder. The model appears when you open the **Models** page again. |
| `a file of a split GGUF set cannot be read, so the model is left out` | A file of the set is present, but Spork cannot read it. | `file`, `files`, `name` and `error`. The `error` gives the reason. | Download the file again. The model appears when you open the **Models** page again. |
| `a GGUF file is cut short, so the model is left out` | A file is smaller than its tensor table states. | `file`, `files`, `name`, `disk_bytes` and `stated_bytes`, in bytes. | Let the download finish, or download the file again. The model appears when you open the **Models** page again. |

## A download stops

| Code | Cause | What to do |
|---|---|---|
| `hub_no_models_folder` | No main models folder is set. | Choose it on the **Models** page. |
| `hub_no_space` or `no_space` | The disk of the models folder has too little space. Spork keeps 2 GB free. | Make room, then select **Retry**. The files that arrived stay. |
| `hash_mismatch` | A file did not have the size or the SHA-256 that the Hub states. Spork deleted it. | Select **Retry**. It downloads the deleted file again. |
| `hub_failed`, `hub_offline` | The network or the Hub failed. | Select **Retry** when the network works. The download goes on where it stopped. |
| `hub_failed` | Spork could not read its record of the part that arrived. Another program may hold the record. The files stay. | Wait a minute, then select **Retry**. The download goes on where it stopped. |
| `hub_gated` | The repo needs an account that accepted its terms. | Accept the terms on the Hugging Face website, and sign in with the Hugging Face command-line tool. |
| `hub_rate_limited` | The Hub asks Spork to wait. | Wait, then try again. |
| `hub_folder_refused` | The folder of the download exists already, or is not one that Spork made. | Retry the download that made the folder, or move the folder away. |

## The port is in use

**Cause.** `spork start`, `spork serve`, or a change of the gateway address in the workbench fails
with `[port_in_use]`. Another program holds the control port (8765) or the gateway port (7775).
`spork doctor` names the setting in the check `ports-free`, and, on Windows, the program in the check `env.ports`.

**What the message says.** The message names the program that holds the port:

- The file name of the program and its process ID, for example `node.exe (process ID 4120)`.
- **Probably by.** The program holds the port on the IPv6 address `[::]`. Windows does not say
  whether that socket also takes IPv4 connections. Spork cannot tell whether the program holds the
  address that you chose.
- **The System process (process ID 4).** Windows holds the port. See the next section.

**What to do.**

- If the message names an older Spork that did not stop, run `spork status`, then `spork stop`.
- If the message names another program, close that program.
- Or move Spork to another port:

  ```
  spork config set gateway.port 7776
  ```

- To try once with ports that the system chooses, run `spork serve --control-port 0 --gateway-port 0`.

**When Windows holds the port.** The message names the System process, or it says that Windows keeps
the port. Windows does not let you stop the System process, so do not try.

1. Run this command in a command prompt to list the port ranges that Windows reserves. It changes
   nothing.

   ```
   netsh interface ipv4 show excludedportrange protocol=tcp
   ```

2. Choose a port that is outside the reserved ranges.
3. Set the port:

   ```
   spork config set gateway.port 7776
   ```

If the error is `[already_running]`, a Spork of the same home folder runs already. Run
`spork status`.

## Spork does not answer

**Cause.** A command ends with exit code 4 and says that Spork does not answer at the moment. The
machine is busy, most often with the load of a model, which can make Windows page for many seconds.

**What to do.** Wait, then run `spork status` again. Spork starts nothing while it waits.

## Spork does not start

- **`[invalid_config]`**: a setting has a problem. Run `spork config show`: the problems follow the
  settings, each with its code. Correct each one with `spork config set`, or in the file that
  `spork config path` names.
- **`[home_not_resolved]`**: `SPORK_HOME` is not a full path, or `LOCALAPPDATA` is not set. Set
  `SPORK_HOME` to a full path.
- **`[home_unwritable]`**: Spork cannot create its folders. Check the access rights, or set
  `SPORK_HOME` to another folder.
- **`[home_unprotected]`**: Spork cannot make its `run` folder private to your account, so other
  accounts might read the admin token. The folder is a link, another account owns it, or its volume
  keeps no access lists, such as a FAT volume. Set `SPORK_HOME` to a folder on an NTFS volume that
  your account owns.
- **`[home_open]`**: another account can change files in the home folder, `engines`, or `tools`, and
  Spork runs programs from them. Run `spork doctor --check home-access` to see which folder.
  Run `spork doctor --fix home-private` to make the home folder private, or set `SPORK_HOME` to
  a folder that does not exist yet, and Spork creates it private to your account.
- **`[state_unreadable]`**: Spork cannot read `state\fleet.json` in the home folder, which names
  the loaded model, or `run\admin.token` in the home folder, which holds the admin token. Another
  program holds the file, or your account cannot read it.
  - The code also appears when `state\fleet.json` is damaged and Spork cannot move it aside.
    Spork cannot take over a model from a damaged file. After the next start moves the file aside,
    restart the computer to free the model's memory.
  - Wait a minute, then run `spork start` again. A loaded model keeps running, and Spork takes
    it over.
  - If the error comes back, close the program that holds the file, such as a backup or
    antivirus program, or check the access rights of the file.
  - Do not delete `state\fleet.json`. Spork cannot find a running model without it.
  - Run `spork doctor --check fleet-state` to see what the check finds for the file.
  - For `run\admin.token`, run `spork doctor --check stores-readable` to see what the check finds
    for the token file. Do not delete the token file. A new token ends every session, and a
    program that uses the old token stops working.
- When `spork start` fails, it prints what the daemon wrote, and the path of the start log,
  `logs\daemon-start.log`. The daemon log is `logs\daemon.log` in the home folder.

## Spork cannot read one of its files

**Symptom.** The workbench or a command answers `state_unreadable` and names a file, such as
`state\engines.json`.

**Cause.** Another program holds the file, or your account cannot read it. Spork does not change
the file until it can read it.

A model does not load while Spork cannot read the saved launch settings of the model, in
`state\model-settings.json`. The model stays as it is, and nothing stops.

While `state\downloads.json` cannot be read, the downloads wait and a model cannot be deleted. Spork reads the file again every 2 seconds.

While `state\prep.json` cannot be read, **Prep** on the **Models** page shows this error, and no conversion can start. Spork reads the file again every 2 seconds. Select **Try again** to see the list.

1. Wait a minute, then do the action again. Spork reads the file again by itself.
2. If the error comes back, close the program that holds the file, such as a backup or antivirus
   program.
3. Check that your account can read the file.
4. Run `spork doctor --check stores-readable`. The finding names up to 20 files that cannot be read, and it counts the rest. The check also reads `run\admin.token` and `run\password.json`, and it shows no content of either.

While Spork cannot read a day of the usage history, a view that includes the day shows this error. **Clear usage** deletes that day too.

If another program holds the file, the day stays. The **Usage** page then names the file, and Spork deletes each other day that it can.

If Spork cannot read the folder of the usage history, every day stays, and the **Usage** page says so. The request log is empty. Check that your account can read the `history` folder in the home folder of Spork, then select **Clear usage** again.

While `run\password.json` cannot be read, a workbench on another device, a sign-in with the
password, and a login code from another device get this code. No session ends. The workbench on
the machine that runs Spork still works.

Do not delete the file.

## An antivirus program removes `spork.exe`

**Symptoms.**

- `spork.exe` disappears from its folder, or Spork stops with no error.
- Microsoft Defender shows **Threats found**, and **Protection history** lists `spork.exe`.

**Cause.** Microsoft Defender decided that the file is malware, and moved it to quarantine. The
release is not signed, and [the Go FAQ](https://go.dev/doc/faq) says that antivirus programs often
flag Go programs by mistake. A detection name that ends in `!ml` comes from a machine-learning
model.

Do not turn off the protection, and do not exclude a folder from it. Do these steps in this order.

### Check the download

1. Open **Windows Security**, then **Virus & threat protection**, then **Protection history**.
   Select the entry, and write down the detection name.
2. Compare the SHA-256 of `spork-windows-arm64.zip` with its line in `SHA256SUMS`, as
   [Download a release](guide/install.md#download-a-release) says. If the zip file is gone too,
   download both files again from the
   [Releases page](https://github.com/bambash/spork/releases).
3. Continue only if the checksums match. If they differ, delete the download, and leave the file in
   quarantine.

| Result | What it means |
|---|---|
| The checksums match | You have the file that the release holds. It does not prove that the file is harmless. |
| The checksums differ | The download is damaged, or it is not the file of the release. |
| You built `spork.exe` yourself | No published checksum exists for your build. |

If you built `spork.exe` from source, skip these steps, and follow [Report the detection](#report-the-detection) with the build command and the version of Go instead.

To check also that the release workflow of Spork built the zip file, run this command with the
[GitHub CLI](https://cli.github.com):

```
gh attestation verify spork-windows-arm64.zip --repo bambash/spork \
  --signer-workflow bambash/spork/.github/workflows/release.yaml
```

### Get the program back

1. In **Windows Security**, open **Virus & threat protection**. Under **Virus & threat protection
   updates**, select **Protection updates**, then **Check for updates**. Newer definitions can
   correct a false detection.
2. Unpack the zip file that you checked again:

   ```
   Expand-Archive .\spork-windows-arm64.zip -DestinationPath spork -Force
   ```

3. Run `spork start`. Your settings, engines, and models are in other folders, so they are still
   there.

If Defender removes the file again, [report it](#report-the-detection), and wait for the answer or
for the next release.

If the checksums match, and you accept the risk that the detection is right, you can restore the
file before the answer:

1. Open **Protection history**, and select the entry of `spork.exe`.
2. Check that the entry names the file in the folder where you unpacked the zip file.
3. Select **Actions**, then **Restore**.

Microsoft describes these steps in
[Restore quarantined files](https://learn.microsoft.com/en-us/defender-endpoint/restore-quarantined-files-microsoft-defender-antivirus).

### Report the detection

1. Send the zip file to Microsoft at the
   [file submission page](https://www.microsoft.com/wdsi/filesubmission), as a file that was
   detected by mistake. The page needs a Microsoft account, and it shows the answer.
2. [Open an issue](https://github.com/bambash/spork/issues/new/choose) for Spork. Give the version
   of Spork, the detection name, the SHA-256 of the zip file, and the security intelligence version
   from **Protection updates**. Leave out folder names and your user name.

Windows SmartScreen is another check. It shows **Windows protected your PC** before the first start,
and it does not remove the file. See [Install Spork](guide/install.md#download-a-release).

## The browser warns about the certificate

**Cause.** The device does not trust the authority yet. This is the case on the first visit from a
device. Other causes:

- The device accepted the warning for an older workbench certificate.
- The address that you open is not one that the certificate names. The certificate names `127.0.0.1`
  and the IPv4 addresses of the laptop in the [ranges of the security model](security.md#the-certificate-of-the-workbench).

**What to do.**

1. Open the workbench by its IP address, such as `https://192.168.1.20:8765/`. A host name gets
   `forbidden_host`.
2. Open the certificate details of the warning page. Compare the SHA-256 fingerprint of the
   certificate with the **Workbench certificate** fingerprint from `spork cert show`. If they differ,
   stop.
3. Install the authority on the device. See
   [Use the workbench from another device](guide/network.md#install-the-authority).

## Spork answers forbidden_host to another device

**Cause.** The `Host` header names an address that the listener does not hold. The two listeners
hold different addresses:

- The gateway holds the address of each listener, and `[::1]` when a listener uses IPv6. On `0.0.0.0`,
  it also holds `127.0.0.1`, `localhost`, and each other address of the machine, a public one too.
  On any network address, it also holds each address in `network.addresses`.
- The workbench, at the **Network** address, holds `127.0.0.1`, the IPv4 addresses of the machine
  in the [ranges of the security model](security.md#the-certificate-of-the-workbench), and the
  addresses in `network.addresses`. It refuses a public address.

Both listeners refuse a host name. The cause is one of these:

| Cause | What to do |
|---|---|
| The address is a host name, such as `workbench-host`. | Use an IP address. |
| The address is public, and the workbench is the listener. | Use the **Network** address from `spork status`. |
| The address forwards to the machine, and it is not in `network.addresses`. | Add it. See [Reach Spork under WSL2 from another device](guide/install.md#reach-spork-under-wsl2-from-another-device). |
| The port is not the port that Spork holds. | Use the port that `spork status` shows. |
| You changed `network.addresses`, and Spork did not restart. | Run `spork restart`. |

**What to do.**

- For the gateway, use the address in **Base URL for clients**. Open it with `spork status`.
- For the workbench, open the **Network** address from `spork status`.

## The workbench answers https_required

**Cause.** A device sent a plain HTTP request that is not a page load. Spork answers a page load
over plain HTTP from another device with a redirect to HTTPS. Any other plain request, such as a
sign-in or an API call, gets `https_required`.

This code also appears when the certificate is not ready.

**What to do.** Use `https://` with the same address and port. Spork refuses the plain request, but
it has already crossed the network. Never send a password or a token over plain HTTP.

A script must use HTTPS too, and trust the certificate of the authority:

```
curl --cacert spork-ca.crt https://192.168.1.20:8765/api/v1/ping
```

## A device warns again after an install

**Cause.** The warning returns in one of these cases:

- The device accepted the warning, not the authority. The warning returns when the workbench
  certificate changes.
- Spork made the authority again. It does this when one of its two files is missing, a file cannot
  be read, the key does not match the certificate, the certificate lacks its limits, or the
  certificate is not yet valid or ends within 397 days.

The workbench shows the notice **The certificate authority of Spork is new**. The daemon log has a
warning with the reason.

**What to do.** If the notice appears, run `spork cert export spork-ca.crt`, install the file on the
device, and remove the old authority from the same place. If the `run` folder may have been copied,
see [If the `run` folder was copied](security.md#if-the-run-folder-was-copied).

## A device refuses the certificate after the install

Some devices refuse a certificate even after you install the authority. Check these in order:

1. **The address.** Open the **Network** address from `spork status`. It is an IPv4 address of the
   laptop in one of the ranges that the [security model](security.md#the-certificate-of-the-workbench)
   lists, and the certificate names it. Run `spork cert show` and check the **Addresses** row.
2. **The date and time.** The clock of the device is right. A device with a wrong clock sees the
   certificate as not yet valid, or as ended.
3. **The fingerprint.** If the device shows a fingerprint for the authority, it matches the one under
   **Certificate authority of Spork** in `spork cert show`. Another fingerprint means that you
   installed another file.
4. **The TLS version.** The device supports TLS 1.3. Spork accepts only TLS 1.3. A browser or a
   system without TLS 1.3 cannot connect.

If the device still refuses after these checks, you can accept the warning for this device. Compare
the workbench certificate fingerprint first. Do not continue past the warning when the fingerprints
differ.

## Other devices cannot connect because Spork has no certificate

**Cause.** Spork could not make or read its certificate. The workbench still listens on the network,
but it refuses other devices with `https_required`. This machine still reaches the workbench.

The workbench shows the notice **The workbench cannot use HTTPS on the network**. The daemon log has
the error **the certificate of the workbench could not be made or read**.

**What to do.**

1. Read the error in `logs\daemon.log`.
2. Check that `run\` is a folder that your account owns, and that `run\ca.pem` and `run\ca.key` are
   files, not folders.
3. Run `spork restart`.

## The workbench asks to sign in again

The workbench shows **This browser is not signed in**, **Your session ended**, or **This sign-in link
did not work**. Run `spork open` on the machine that runs Spork. It opens the workbench signed in.

The workbench asks to sign in again once, for a tab that was open during the update to this version.

A session ends:

- 30 days after its last use, and at the latest 90 days after you signed in.
- When you sign out.
- When Spork did not stop cleanly the last time, such as after a crash or a power loss.
- When Spork makes a new admin token, such as after you deleted the `run` folder.
- For a device on the network: when somebody sets or clears the workbench password.
- For a device on the network that signed in over plain HTTP: at the first start after the update
  to HTTPS. That device signs in again over `https://`.

The session belongs to the address of the workbench. A browser that opens another address or port,
such as after a change of `control.port`, has no session there. Spork answers a page load at
`localhost` by sending the browser to `127.0.0.1`.

For the `https` address, see [Use the workbench from another device](guide/network.md#sign-in).

A sign-in link works once, and for 60 seconds. If it did not work, run `spork open` again.

## An agent cannot reach the gateway

Check these in order:

1. **Spork runs, and a model is loaded.** Run `spork status`. The gateway answers
   `no_model_running` while no model is loaded.
2. **The address.**
   - OpenAI clients use `http://127.0.0.1:7775/v1`.
   - Anthropic clients, such as Claude Code, use `http://127.0.0.1:7775` without `/v1`.
   - After a change of the gateway address, apply the setup on the **Integrations** page again.
3. **The key.** `invalid_api_key` (401) means that keys exist and the request has none, or a wrong
   or revoked one.
   - Once any key exists, every program needs one.
   - Codex, OpenCode, Pi, and OpenClaw read the key from `SPORK_API_KEY`: set it, or start them with `spork launch`.
4. **The scope.** `key_scope` (403) means that a key with the scope `inference` asked for the model
   list or for a load. Create a key with `--scope inference+models`.
5. **The model name.** `model_not_found` (404) means that no loaded model has the name in the
   `model` field. `GET /v1/models` lists the names.
   - `model_ambiguous` (409) means that two models have the name. Send one of the model IDs in the message.
6. **From another machine.** `forbidden_host` (403) means that the client used a host name, or an
   address that Spork does not accept: use the IP address of the machine. Under WSL2 with a
   forwarded port, add the address of Windows to `network.addresses`; see
   [Spork answers forbidden_host to another device](#spork-answers-forbidden_host-to-another-device).
   Check also that the gateway listens on a network address, that a key exists, and that the Windows
   firewall allows the port.
7. **From a web page.** `forbidden_origin` (403): the gateway takes no request from a web page. Call
   it from a program.
8. **The body.** `unsupported_media_type` (415): send `Content-Type: application/json`.

[The API reference](api.md#errors) lists every error of the gateway.
