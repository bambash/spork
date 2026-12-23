# Install Spork

This page tells you what Spork needs, how to get it, where it keeps its files, and how to remove it.

## What you need

This table is for RTX Spark. For Linux x86-64 with an RTX Blackwell GPU, see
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
that are neither of these two targets, but makes no promise there.

## Get Spork

### Download a release

Each release is on the [Releases page](https://github.com/bambash/spork/releases). The steps in
this section are for Windows on Arm. For Linux, see [Download the program](#download-the-program).

Each release holds these files:

- `spork-windows-arm64.zip`: the program for Windows on Arm.
- `spork-linux-amd64.tar.gz`: the program for Linux x86-64, also under WSL2.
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

Each release has a program for Linux x86-64, which also runs under WSL2. On both, it can install
and run Basalt. The rest of Spork still targets RTX Spark.

### Requirements

The program itself needs no system library. The other rows are for Basalt. On Linux, Spork runs
only Basalt and proposes no launch settings.

| Need | Requirement |
|---|---|
| System | Linux x86-64, also under WSL2. Under WSL2, the NVIDIA driver for WSL. |
| Driver | NVIDIA driver branch R580 or newer. Use a current driver for WSL2. |
| System libraries | glibc 2.38 or newer, and a libstdc++ that provides `GLIBCXX_3.4.32`. |
| CUDA | The CUDA 13 cuBLAS libraries, `libcublas.so.13` and `libcublasLt.so.13`, in the `ldconfig` cache. Spork does not download them and does not pass `LD_LIBRARY_PATH` to Basalt. |
| GPU | An NVIDIA Blackwell GPU. The upstream platform guide names `sm_120` for Linux x86-64. |
| Python | None to install. Spork downloads `uv`, and `uv` installs a Python from 3.12 through 3.14 for the engine. |

The [upstream platform guide](https://github.com/jesdga95/basalt/blob/v0.10.0/docs/platforms.md#wsl2)
lists the WSL2 driver-library and pinned-memory limitations. Spork does not change the driver,
CUDA installation, or WSL configuration.

### Download the program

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

The release workflow scans only the Windows program for malware. To check that the workflow of
Spork built the Linux archive, run this command with the [GitHub CLI](https://cli.github.com):

```
gh attestation verify spork-linux-amd64.tar.gz --repo bambash/spork \
  --signer-workflow bambash/spork/.github/workflows/release.yaml
```

To build the program yourself, use the plain commands in [Build from source](#build-from-source).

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

Spork changes no registry key, service, scheduled task, or firewall rule, so there is nothing more
to remove.
