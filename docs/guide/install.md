# Install Spork

This page tells you what Spork needs, how to get it, where it keeps its files, and how to remove it.

## What you need

| Need | What |
|---|---|
| Device | A laptop with the NVIDIA RTX Spark chip. Spork also starts on other machines. Doctor then says that the machine is not an RTX Spark, and skips the checks that are for an RTX Spark only. |
| System | Windows 11 on Arm. |
| Driver | NVIDIA driver branch R616 or newer. Older drivers cannot run CUDA on Windows on Arm. |
| Memory | The firmware gives the GPU a fixed share of the memory, and Windows sees only the rest. The page file needs an initial size of at least the GPU share, or loads fail while the GPU still has free memory. Doctor checks both. |
| Disk | Doctor asks for 32 GB free on the disk of the models folder, and 10 GB free on the disk of the Spork home folder for engine installs. |
| Browser | Edge 123, Chrome 123, or Firefox 121, or newer. |
| Account | None. |

[Field notes](../field-notes.md) FN-06, FN-07, and FN-32 explain the memory and driver rules.
Spork is tested on one RTX Spark laptop. [Devices](../devices.md) lists it.

## Get Spork

### Download a release

Each release is on the [Releases page](https://github.com/bambash/spork/releases). A release
holds the program as the zip file `spork-windows-arm64.zip`, and a file named `SHA256SUMS` with
the checksum of each file.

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

On a system without PowerShell, the [README](../../README.md#build-from-source) lists the same
build as plain commands.

## Where Spork keeps its files

Spork keeps its own files in one home folder: `%LOCALAPPDATA%\Spork`. To use another folder, set
the environment variable `SPORK_HOME` to its full path. `spork status` prints the home folder.

| Path in the home folder | What it holds |
|---|---|
| `config.toml` | Your settings. It holds only the settings that differ from the defaults. |
| `run\` | The files of the running daemon, the admin token, the workbench sessions, the workbench password hash, and the files of each engine start. Only your account can read this folder. |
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

## Remove Spork

1. Undo each integration that you applied: open the **Integrations** page and select **Undo**. Undo
   puts back the old settings file of the coding agent, and revokes the API key that it made.
2. If an earlier version of Spork applied a Doctor fix, run `spork doctor`. A finding in the
   Spork group names each such fix. Run `spork doctor --undo <id>` for each one.
3. Stop Spork and unload every model:

   ```
   spork stop --engines
   ```

4. Delete the home folder, `%LOCALAPPDATA%\Spork`, or the folder that `SPORK_HOME` names. This
   deletes your settings, your API keys, the logs, the history, and the engine copies that Spork
   installed.
5. Delete the folder that holds `spork.exe`.
6. Optional: delete your model folders. Spork never deletes them for you.

Spork changes no registry key, service, scheduled task, or firewall rule, so there is nothing more
to remove.
