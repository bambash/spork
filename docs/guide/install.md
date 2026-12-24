# Install Spork

This page tells you what Spork needs, how to get it, where it keeps its files, and how to remove it.

## What you need

This table is for RTX Spark with Windows 11 on Arm. For Linux, see
[Linux and WSL2](#linux-and-wsl2).

| Need | What |
|---|---|
| Device | A laptop with the NVIDIA RTX Spark chip. |
| System | Windows 11 on Arm. For a Linux machine, see [Linux and WSL2](#linux-and-wsl2). |
| Driver | NVIDIA driver branch R616 or newer. Older drivers cannot run CUDA on Windows on Arm. |
| Memory | The firmware gives the GPU a fixed share of the memory, and Windows sees only the rest. The page file needs an initial size of at least the GPU share, or loads fail while the GPU still has free memory. Doctor checks both. |
| Disk | Doctor asks for 32 GB free on the disk of the models folder, and 10 GB free on the disk of the Spork home folder for engine installs. |
| Browser | Edge 123, Chrome 123, or Firefox 121, or newer. |
| Account | None. |

[Field notes](../field-notes.md) FN-06, FN-07, and FN-32 explain the memory and driver rules.
[Devices](../devices.md) lists the devices that Spork was tried on. Spork also starts on machines
that are none of these targets, but makes no promise there.

## Get Spork

### Download a release

Each release is on the [Releases page](https://github.com/bambash/spork/releases). The steps in
this section are for Windows on Arm. For Linux, see [Download the program](#download-the-program).

Each release holds these files:

- `spork-windows-arm64.zip`: the program for Windows on Arm.
- `spork-linux-amd64.tar.gz`: the program for Linux x86-64, also under WSL2.
- `spork-linux-arm64.tar.gz`: the program for Linux on Arm64. Version 0.6.0 and older do not have it.
- `SHA256SUMS`: the checksum of each file.

1. Download `spork-windows-arm64.zip` and `SHA256SUMS` from the
   [latest release](https://github.com/bambash/spork/releases/latest) into the same folder.
2. In PowerShell, in that folder, print the checksum of the zip file:

   ```
   Get-FileHash -Algorithm SHA256 spork-windows-arm64.zip
   ```

3. Find the line of the zip file in `SHA256SUMS`, and compare the two checksums. Upper and lower
   case do not matter. If they differ, delete the download and do not run it.
4. Unpack the zip file into a folder of your choice:

   ```
   Expand-Archive .\spork-windows-arm64.zip -DestinationPath spork
   ```

The program is not signed. Windows SmartScreen can warn you the first time that you run it. Run it
only after the checksum matches.

If an antivirus program removes `spork.exe`, see
[Troubleshooting](../troubleshooting.md#an-antivirus-program-removes-sporkexe).

The examples in this guide write `spork`. Run the program by its path, for example
`.\spork\spork.exe`, or add its folder to your `Path`.

### Build from source

1. Install Git, Go 1.26, and Node 24 or newer.
2. Open a PowerShell terminal in the folder where you keep source code.
3. Run these commands:

   ```
   git clone https://github.com/bambash/spork
   cd spork
   powershell -ExecutionPolicy Bypass -File tools\build.ps1
   ```

   The script builds the workbench, then the program. It writes the program to `bin\spork.exe`.

The script also writes the commit and the build date into the program. It builds two packages at
a time, so a machine that has a model loaded keeps its memory.

On a system without PowerShell, run the same build as plain commands:

```
git clone https://github.com/bambash/spork
cd spork/web
npm ci
npm run build
cd ..
go build -o bin/ ./cmd/...
```

## Linux and WSL2

Each release has a program for Linux x86-64. From version 0.7.0, each release also has one for
Linux on Arm64. Both can install and run Basalt.

| System | Archive | Tried on |
|---|---|---|
| Linux x86-64, also under WSL2, with an RTX Blackwell GPU | `spork-linux-amd64.tar.gz` | WSL2 with an NVIDIA GeForce RTX 5080 |
| Linux on Arm64 under WSL2 on an RTX Spark | `spork-linux-arm64.tar.gz`, from version 0.7.0 | Ubuntu 26.04 under WSL2. See [Arm64 under WSL2](#arm64-under-wsl2). |

### Requirements

The program itself needs no system library. The other rows are for Basalt. On Linux, Spork runs
only Basalt and proposes no launch settings.

| Need | Requirement |
|---|---|
| System | Linux x86-64, also under WSL2, or Linux on Arm64 under WSL2. Under WSL2, the NVIDIA driver for WSL. |
| Driver | NVIDIA driver branch R580 or newer. Use a current driver for WSL2. On an RTX Spark, the driver of Windows, branch R616 or newer. |
| System libraries | glibc 2.38 or newer, and a libstdc++ that provides `GLIBCXX_3.4.32`. |
| CUDA | The CUDA 13 cuBLAS libraries, `libcublas.so.13` and `libcublasLt.so.13`. From version 0.7.0, an install of Basalt uses the first of these that has both libraries: the folder that `engines.cublas_dir` names, the cuBLAS of the system, or another copy of Basalt that Spork installed. When none of them has them, the install downloads the libraries from NVIDIA's package `nvidia-cublas` on PyPI, up to 520 MB, after you can read NVIDIA's license notice. No root is needed. On an RTX Spark under WSL2, an install with the download ended with `done` in 69 s ([FN-94](../field-notes.md)). Not tried on Linux x86-64. |
| GPU | An NVIDIA Blackwell GPU. The upstream platform guide names `sm_120` for Linux x86-64 and `sm_121` for Arm64. |
| Python | None to install. Spork downloads `uv`, and `uv` installs a Python from 3.12 through 3.14 for the engine. |

The [upstream platform guide](https://github.com/jesdga95/basalt/blob/v0.10.0/docs/platforms.md#wsl2)
lists the WSL2 driver-library and pinned-memory limitations. Spork does not change the driver,
CUDA installation, or WSL configuration.

### Download the program

These steps are for Linux x86-64. On Linux on Arm64, from version 0.7.0, write
`spork-linux-arm64.tar.gz` in place of `spork-linux-amd64.tar.gz` in each command.

1. In a Linux shell, download the archive and the checksums of the latest release into one folder:

   ```
   curl -fLO https://github.com/bambash/spork/releases/latest/download/spork-linux-amd64.tar.gz
   curl -fLO https://github.com/bambash/spork/releases/latest/download/SHA256SUMS
   ```

2. Check the archive:

   ```
   sha256sum -c --ignore-missing SHA256SUMS
   ```

   The command prints `spork-linux-amd64.tar.gz: OK`. If it prints `FAILED`, delete the download
   and do not run it.
3. Unpack the archive into a new folder:

   ```
   mkdir -p spork
   tar -xzf spork-linux-amd64.tar.gz -C spork
   ```

4. Copy the program to a folder on your `PATH`:

   ```
   install -D -m 755 spork/spork "$HOME/.local/bin/spork"
   ```

   If the shell does not find `spork`, add `$HOME/.local/bin` to your `PATH`.
5. Check the program and the machine:

   ```
   spork version
   spork doctor
   ```

6. Start Spork and open the workbench:

   ```
   spork start
   spork open
   ```

   If no browser opens, `spork open` prints an address. Open it within 60 seconds.

   On a machine without a browser, start Spork with `spork start`, then run `spork engines install basalt`. From version 0.8.0, you can use `spork engines`. See [Download a model from the terminal](first-run.md#download-a-model-from-the-terminal).

The release workflow scans only the Windows program for malware. To check that the workflow of
Spork built a Linux archive, run this command with the [GitHub CLI](https://cli.github.com). Replace
`spork-linux-amd64.tar.gz` with `spork-linux-arm64.tar.gz` for the Arm64 archive, from version 0.7.0.

```
gh attestation verify spork-linux-amd64.tar.gz --repo bambash/spork \
  --signer-workflow bambash/spork/.github/workflows/release.yaml
```

To build the program yourself, use the plain commands in [Build from source](#build-from-source).

### Arm64 under WSL2

This section covers Linux on Arm64 under WSL2 on an RTX Spark. The two trials ran Ubuntu 26.04
under WSL2 on Windows 11 on Arm. Linux on Arm64 without WSL2 was not tried, so Spork makes no
promise there.

From version 0.7.0, a release holds the archive for Linux on Arm64. On an RTX Spark, the archive of
release 0.7.0 passed its checksum and attestation, and it starts under WSL2. An install of Basalt 0.11.0
ends with `done` after 69 s ([FN-94](../field-notes.md)).

In the trials, these parts worked with Basalt 0.10.0:

- An install of Basalt from the **Engines** tab of the **Models** page. In the first trial, the
  install ran all steps and ended with `done`.
- Loads of Qwen4 35B-A3B NVFP4 and Mistral 5 Nano MXFP4 on the GPU.
- A load on the first request for a model, and a swap from Qwen4 to Mistral on demand.

A swap from Mistral to Qwen4 failed under a memory limit of 4,741 MiB on the systemd unit.

The first trial used a build of Spork with changes. That build passed the `LD_LIBRARY_PATH` of the
daemon on to Basalt and followed links to model files. A release never passes that variable on.

From version 0.7.0, Spork sets `LD_LIBRARY_PATH` for Basalt to one folder: `engines.cublas_dir` when
you set it, else the folder `spork-cublas` of the copy when that copy has both libraries. Basalt never
gets the `LD_LIBRARY_PATH` of the person. A release does not follow links to model files.

These parts do not work, or work with a limit:

| Part | Limit | What you can do |
|---|---|---|
| RTX Spark | Versions 0.6.0 and older do not recognize an RTX Spark under WSL2. From version 0.7.0, Doctor checks the libraries of Basalt there. It checks that the files exist and that their folder is safe. It does not load them, so a load can still fail. | Update Spork. |
| Launch settings | Spork proposes no launch settings on this system. Basalt starts with its own defaults. | Enter the settings that you want. Issue [#573](https://github.com/bambash/spork/issues/573) covers a proposal. |
| Memory of WSL2 | Basalt can take more RAM than Windows can spare. Doctor warns when Spork has no memory limit and 45% of the RAM that Linux reports is 8 GiB or more. | Lower the RAM. See [Memory under WSL2](#memory-under-wsl2). |
| cuBLAS | From version 0.7.0, an install of Basalt downloads the cuBLAS libraries when the system has none, up to 520 MB. The pinned package was checked against its sizes and SHA-256 values. On an RTX Spark, a load of Muse Glimmer 1.5 30B NVFP4 from the Linux disk ran with the downloaded libraries in 9.2 s ([FN-95](../field-notes.md)). Not measured: Linux x86-64, and a pack that keeps experts in RAM. | Put both libraries into a folder that no other account can change, and name it with `spork config set engines.cublas_dir <folder>`. See [`engines.cublas_dir`](cli.md#settings). To run the install again with the download, remove the copy of Basalt and install it again. Issue [#574](https://github.com/bambash/spork/issues/574) tracks the remaining measurement. |
| Engines | Spork installs Basalt only. It refuses an install of llama.cpp and vLLM. | Install Basalt. |
| Models on a Windows drive | A load is slow. See [Loads and speeds](#loads-and-speeds). | Keep the models folder on the Linux disk. |
| Linked model files | Spork skips a model file that is a symbolic link. `spork doctor` counts it in an info line, and `GET /api/v1/library/notes` gives the reason `link`. | Copy the file into the models folder. |
| Fit labels | In the first trial, Spork labeled all six packs that were tried as **Tight**, also the two that loaded. | Do not read **Tight** as a sign that a load fails: both packs that loaded read **Tight**. Issue [#573](https://github.com/bambash/spork/issues/573) covers the fit on this system. A Basalt pack still reads **Tight** at best. |
| Ports | With mirrored networking, Windows and Linux share ports. | If Spork also runs on Windows, set other ports in Linux. |

#### Loads and speeds

Keep the models folder on the Linux disk. Qwen4 35B-A3B loaded from a Windows drive in 200.1 s and
220.7 s in the first trial. In the second trial, it loaded from the Linux disk in 29.1 s to 31.1 s.

| Model | Load from a Windows drive | Load from the Linux disk |
|---|---:|---:|
| Qwen4 35B-A3B, NVFP4 | 200.1 s and 220.7 s (first trial) | 29.1 s to 31.1 s (second trial) |
| Mistral 5 Nano, MXFP4 | 363.9 s (first trial) | Not measured |

In the first trial, the conversation speed was 96 and 104 tokens per second for Qwen4, and 72
tokens per second for Mistral, in two runs each. These speeds had other conditions than the
reference speeds of Windows, so they do not measure the cost of WSL2. For the sources, see
[FN-87](../field-notes.md) and [FN-90](../field-notes.md).

#### Memory under WSL2

The memory value of WSL2 is a setting of Windows. Linux takes its RAM from the RAM that Windows has,
and the page cache of Linux counts too.

Spork changes no setting of Windows. Spork proposes no memory value for WSL2. Issue
[#573](https://github.com/bambash/spork/issues/573) covers a proposal for the launch setting
`resident-budget-gib`.

| Setting | What was measured | Field note |
|---|---|---|
| Memory value of 20 GB, no other limit | A load of Qwen4 35B-A3B NVFP4 planned an 8.77 GiB buffer. A watcher script of the trial, not Spork, stopped the load after 20 s while the available RAM of Windows fell (4,079 MiB at the stop). | FN-88 |
| Memory value of 12 GB, no other limit | In two loads, it planned 2.84 GiB and 2.97 GiB and ran. Windows kept at least 4,746 MiB available. | FN-88 |
| `resident-budget-gib` at 2, at 20 GB and at 12 GB | The buffer was 2.00 GiB at both values. At 20 GB, Windows kept only 3,528 MiB available in one load. | FN-88 |
| A buffered copy of 4 GiB inside Linux, at 20 GB | Windows fell to 1,485 MiB free. | FN-89 |
| A buffered copy of 12 GiB inside Linux, at 12 GB | A watcher script of the trial stopped the copy after 9.7 s, with 4.9 GiB written. Windows kept 3,156 MiB available. | FN-89 |
| `autoMemoryReclaim` at `dropcache` | 5,270 MiB of file cache did not go back to Windows in 7 minutes. | FN-89 |

No memory value below 12 GB was tried, and long prompts were not tried, so this guide names no value.

Basalt locks one buffer of up to 45% of the RAM that Linux reports, when no `resident-budget-gib` is set.
On an RTX Spark under WSL2 with no memory limit on Spork, Doctor warns when 45% of the RAM that Linux
reports, the most that the buffer can be, is 8 GiB or more.
To lower the RAM, choose one of these, in this order:

1. Set `resident-budget-gib` in the launch settings of the model.
2. Set a lower `memory` value in `.wslconfig` on Windows.
3. Set `MemoryMax` on the systemd unit that runs Spork. A value that is too low makes a load fail
   ([FN-89](../field-notes.md)).

Spork changes none of these settings. A memory limit on a systemd unit also bounds the page cache of
Spork, and the launch setting does not ([FN-89](../field-notes.md)).

### Reach Spork under WSL2 from another device

By default, WSL2 gives Linux an address that only Windows reaches. Choose one of these ways:

| Way | What you change |
|---|---|
| Forward the ports | A port rule and a firewall rule on Windows, and `network.addresses` in Spork. |
| Mirrored network | The WSL settings. Spork needs no further address. |

#### Forward the ports

In this example, `192.168.1.20` is the address of Windows. Spork runs none of the Windows commands.
You run them yourself.

1. In Linux, run `ip -4 addr show eth0`. The address after `inet`, before the `/`, is the address of
   Linux under the default network of WSL2.
2. In Linux, name the address of Windows. Choose one of these ways:

   - Run `spork config set network.addresses 192.168.1.20`. Use this way when you forward only the
     gateway.
   - On the **Settings** page, open **Gateway and network settings**, and select **Every network address**
     in the **Workbench address** card. Type `192.168.1.20` in **Other addresses of this machine
     (optional)**, and select **Save**. This way also turns on the network for the workbench, so use the
     command instead when you forward only the gateway.

3. Turn on the network for the [gateway](serving.md#use-the-gateway-from-another-machine), the
   [workbench](network.md#turn-on-network-mode), or both. Then run `spork restart`.
4. On Windows, in PowerShell as administrator, forward each port that you use. Replace
   `<linux-address>` with the address of Linux:

   ```
   netsh interface portproxy add v4tov4 listenaddress=192.168.1.20 listenport=7775 connectaddress=<linux-address> connectport=7775
   netsh interface portproxy add v4tov4 listenaddress=192.168.1.20 listenport=8765 connectaddress=<linux-address> connectport=8765
   ```

5. Allow only the ports that you forward in the firewall. This example forwards both ports. The rule
   applies only when Windows marks the network as private:

   ```
   New-NetFirewallRule -DisplayName "Spork" -Direction Inbound -Action Allow -Protocol TCP -LocalPort 7775,8765 -Profile Private
   ```

6. On the other device, run `curl http://192.168.1.20:7775/health`. For the workbench, open
   `https://192.168.1.20:8765/`. Compare the certificate fingerprint with the one in
   [Get the address and the fingerprints](network.md#get-the-address-and-the-fingerprints).

Keep these rules in mind:

- Use the same port on both sides. Spork refuses another port with `forbidden_host`.
- Never use `127.0.0.1` or `localhost` as `connectaddress`. Spork can then take another device for
  this machine.
- The address of Linux can change when WSL restarts. Then remove the forward and add it again.
- To remove a forward, run `netsh interface portproxy delete v4tov4 listenaddress=192.168.1.20 listenport=7775`
  once for each port that you forward.
- To remove the firewall rule, run `Remove-NetFirewallRule -DisplayName "Spork"`.

#### Use the mirrored network

Use this way when you want no forwarded port. Spork needs no further address in this way, so leave
`network.addresses` empty.

1. Use Windows 11 22H2 or newer.
2. Set `networkingMode=mirrored` in the `[wsl2]` section of `.wslconfig`. See the
   [WSL networking guide](https://learn.microsoft.com/windows/wsl/networking).
3. Allow the ports in the Hyper-V firewall.
4. Restart WSL, and then start Spork.
5. Turn on the network for the [gateway](serving.md#use-the-gateway-from-another-machine), the
   [workbench](network.md#turn-on-network-mode), or both. Then run `spork restart`.

### What is measured

These results come from a source build ([FN-49](../field-notes.md)):

- An install of Basalt 0.10.0 on WSL2 with an NVIDIA GeForce RTX 5080 and driver 610.88.
- A start of the engine and a load of a model on the same machine.
- A restart of Spork that takes a running engine back, on the same machine.
- Not yet: Linux without WSL2.

For the results on Linux on Arm64, see [Arm64 under WSL2](#arm64-under-wsl2).

## Where Spork keeps its files

On Windows, Spork keeps its own files in `%LOCALAPPDATA%\Spork`. On Linux, it uses
`$XDG_DATA_HOME/spork` when that variable is set to a full path, and `$HOME/.local/share/spork`
otherwise.

To use another folder, set the environment variable `SPORK_HOME` to its full path.
`spork status` prints the home folder.

| Path in the home folder | What it holds |
|---|---|
| `config.toml` | Your settings. It holds only the settings that differ from the defaults. |
| `run\` | The files of the running daemon, the admin token, the workbench sessions, the workbench password hash, the certificate authority and the workbench certificate for HTTPS on the network, and the files of each engine start. Only your account can read this folder. |
| `state\` | The state of Spork as JSON files: the API keys as salted hashes, the saved launch settings of each model, the downloads, the engine copies, the notifications, and the journals of Doctor and of the integrations. |
| `recipes\` | Created by Spork. It holds nothing yet. |
| `engines\` | The engine copies that Spork installed. |
| `tools\` | The `uv` program and the Pythons that Spork uses for engine installs. |
| `logs\` | The daemon log, one log for each engine start, and the logs of installs. |
| `cache\` | Data that Spork can fetch again, such as release lists. |
| `history\` | The usage history and the benchmark results. |

Your models are not in the home folder. They stay in the model folders that you choose. See
[Models](models.md).

Spork writes outside its home folder in two cases only:

- A download writes a new folder inside the main models folder.
- An integration that you apply changes the settings file of a coding agent, and keeps a copy of
  the old file beside it. See [Coding agents](tools.md).

## Update Spork

Spork looks for a newer release of itself 2 minutes after it starts, and then once a day. A build
from source does not look.

When a newer release is out, Spork shows it in these places:

- A notification with a link to the release page.
- Beside the version: the foot of the navigation, **About this Spork** on the **Home** page, and
  the **About** page.
- The row `Update` of `spork status`, and a second line of `spork version`.

Spork does not install the release. To install it:

1. Download and check the archive of the new release, as [Download a release](#download-a-release)
   says for Windows and [Download the program](#download-the-program) says for Linux.
2. Stop Spork and its engines: `spork stop --engines`. Loaded models stop too.
3. Replace the program:
   - On Windows, unpack the zip file over the folder of the program:

     ```
     Expand-Archive .\spork-windows-arm64.zip -DestinationPath spork -Force
     ```

   - On Linux, unpack the archive and copy the program again, as steps 3 and 4 of
     [Download the program](#download-the-program) say.

4. Start Spork: `spork start`.

Unpacking does not change the home folder, so your settings, engines, and state stay. Your models
are not in the home folder, and they stay too.

To turn the check off, clear **Check for updates once a day** on the **Settings** page, or run
`spork config set updates.check false`. The same switch turns off the check for engine releases.

## Remove Spork

1. Undo each integration that you applied: open the **Integrations** page and select **Undo**. Undo
   puts back the old settings file of the coding agent, and revokes the API key that it made.
2. If an earlier version of Spork applied a Doctor fix, run `spork doctor`. A finding in the
   Spork group names each such fix. Run `spork doctor --undo <id>` for each one.
3. Stop Spork and unload every model:

   ```
   spork stop --engines
   ```

4. Delete the home folder: `%LOCALAPPDATA%\Spork` on Windows, `$XDG_DATA_HOME/spork` on Linux when
   `XDG_DATA_HOME` is a full path, otherwise `$HOME/.local/share/spork`. If `SPORK_HOME` is set,
   delete the folder that it names instead. This deletes your settings, your API keys, the logs, the
   history, and the engine copies that Spork installed.
5. Delete the folder that holds `spork.exe`. On Linux, delete `$HOME/.local/bin/spork` and the
   `spork` folder that you unpacked in step 3 of [Download the program](#download-the-program).
6. Optional: delete your model folders. Spork never deletes them for you.
7. Optional, on Linux: delete the folders that the engine writes outside the home folder of Spork:
   - `~/.cache/basalt`, the engine log of Basalt.
   - `~/.nv/ComputeCache`, the compute cache of CUDA. Other CUDA programs share it.

   Delete a folder only when no other program uses it.

Spork changes no registry key, service, scheduled task, or firewall rule, so there is nothing more
to remove.
