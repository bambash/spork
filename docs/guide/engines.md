# Engines

This page explains the inference engines that Spork runs, how Spork finds them, and how it installs
and updates Basalt, llama.cpp, and vLLM.

## What an engine is

An engine is the program that loads a model onto the GPU and generates text. Spork starts and stops the engine, and the gateway passes your requests to it.

Each loaded model runs in its own engine
process. The engine listens on `127.0.0.1` with a port from the engine range, 7781 to 7799 by
default, and takes requests only with a key that Spork gives it.

## The engines that Spork knows

| Engine | Model format | ID in settings |
|---|---|---|
| [Basalt](https://github.com/jesdga95/basalt) | Basalt packs | `basalt` |
| [llama.cpp](https://github.com/ggml-org/llama.cpp) | GGUF files | `llamacpp` |
| [vLLM](https://github.com/devjeonghwan/vllm-for-rtx-spark), the Windows on Arm64 port | safetensors checkpoints | `vllm` |

The **Engines** tab of the **Models** page shows each engine, the copies that Spork found, and their state: **Found and
working**, **Found, but it does not run**, or **Not found**.

## Parts of the tab

| Part of the tab | What it holds |
|---|---|
| **Recommended engine** | Basalt, with its state, its version, and one action button. |
| **Other engines** | llama.cpp and vLLM. Select an engine to open its card in place. |
| **Details and sources** | In each card. The folder, the copies, the repository, and the other releases. |
| **Engine folders** | At the end of the page. The folders that Spork searches for copies. |

**Details and sources** and **Engine folders** stay closed until you open them. A problem inside a closed
part opens it. The count on its button shows how many problems it holds.

## Use the terminal

From version 0.8.0, run these commands in a terminal while Spork runs. The flags and the exit codes are in
[Manage engines from the terminal](cli.md#manage-engines-from-the-terminal).

| Task | Command |
|---|---|
| See the engines and their copies | `spork engines list` |
| Install a release | `spork engines install basalt 0.10.0` |
| Install the newest release | `spork engines install basalt` |
| Install the newest release and make it the default | `spork engines update basalt` |
| Make a copy the default | `spork engines default basalt 0.10.0` |
| Check a copy again | `spork engines check basalt 0.10.0` |
| Cancel the install that runs | `spork engines cancel basalt` |
| Remove a copy from Spork | `spork engines rm basalt 0.9.0` |

## Find the copies on your disk

Spork looks for a copy of each engine in two places, in this order:

1. The engine folders that you add on the **Engines** tab of the **Models** page, under **Engine folders**. Add the install
   folder of a copy, or its `bin` folder.
2. The folders of your `Path` that hold the program of the engine.

To add a folder:

1. Open the **Engines** tab.
2. Open **Engine folders**. Type the full path of the folder in **Folder to add**, and save.
3. Spork looks in the new folder at once. The copy shows with its version and its health: **Can
   run**, **Can run, with a problem**, or **Cannot run**.

When an engine has more than one copy, one of them is the **Default**. Open **Details and sources**, and
select **Make default** on another copy to switch. A model that runs keeps the copy it started with until you load it again.

To remove a copy, open **Details and sources** and select **Remove from Spork** on that copy:

- A copy that you added leaves Spork. Its files stay on the disk.
- A copy that Spork installed leaves Spork, and Spork deletes its folder.
- The default copy that Spork installed has no **Remove from Spork** button while it can run. If
  another copy can run, make it the default first. Otherwise, install or add another copy, and make
  that copy the default first.
- A copy that cannot run can be removed, also when it is the only one. To use the engine again,
  install a release or add a folder. To install the same version again, remove its copy first.

## Install and update Basalt

Spork installs releases of Basalt for you. It installs a new version beside the version that you
use, so a switch back is a click and not a download.

Spork can install Basalt on a machine that has no copy of it. The Basalt release holds no cuBLAS
libraries, so on Windows Spork gets `cublas64_13.dll` and `cublasLt64_13.dll` in one of two ways:

- If a copy of Basalt that Spork knows has the cuBLAS libraries, Spork copies them from that copy.
  An update needs no download.
- If no copy of Basalt on the laptop has the cuBLAS libraries, Spork downloads them from NVIDIA,
  checks their hashes, and puts them beside the program. The NVIDIA CUDA licence applies to them.

Before you install, the **Engines** tab of the **Models** page links the NVIDIA licence when the install can download the
libraries.

On Linux, Basalt gets the cuBLAS libraries from the first of these that has them:

- The folder that you set in `engines.cublas_dir`.
- The system, when its loader cache lists both `libcublas.so.13` and `libcublasLt.so.13`.
- Another copy of Basalt that Spork installed.
- The download of `nvidia-cublas` 13.11.0.59 from PyPI. It is 516 MB on Arm64 and 401 MB on x86-64.
  The NVIDIA CUDA license applies to it.

Spork downloads the package only during an install that you start. For the requirements, see
[Linux and WSL2](install.md#linux-and-wsl2).

To install a release:

1. Open the **Engines** tab.
2. On Basalt, select **Check for releases**. Spork reads the list of releases. After a check, the button
   reads **Check for updates**.
3. Select **Update Basalt to <version>** to install the release and make it the default. Select
   **Install Basalt <version>** to install it and keep the current default.
4. Follow the steps of the install on the page. Spork reads and verifies the release, checks the
   disk and the driver, downloads and checks the archive, unpacks it, gets the cuBLAS libraries,
   makes the Python environment, and runs the Basalt self-check.

If a step fails, Spork removes what it wrote and names the step. An install ends when Spork stops,
and Spork removes what it left at its next start.

From the terminal, run `spork engines install basalt` or `spork engines update basalt`.

Spork also looks for new Basalt releases 2 minutes after it starts, and then once a day. A new
release raises a notification. To turn the daily check off, clear **Check for updates once a day**
on the **Settings** page, or run `spork config set updates.check false`.

## Install and update llama.cpp

Spork installs llama.cpp from one of two builds, each from its own repository. You choose the build in the
**Repository** part of **Details and sources** on llama.cpp.

| | Upstream | Unsloth |
|---|---|---|
| Repository | `ggml-org/llama.cpp` | `unslothai/llama.cpp` |
| Release names | A build number, such as `b13563` | A build number, then `-mix-` and a commit |
| Archives for Windows on Arm | The program archive and a CUDA runtime archive | The program archive only |
| What the install checks | Each archive has a digest in the release list, and the download matches it | The checksum file `llama-prebuilt-sha256.json` names the release and the repository, and holds the SHA-256 of the archive |
| Where the checksum comes from | GitHub, not the publisher. GitHub computed the digest when the file was uploaded | The publisher's manifest in the same release |
| What the checksum proves | The download is complete. It does not prove who built the files | The download is complete. It does not prove who published it |
| Signed | No. Spork holds no key for llama.cpp | No |

When the checksum file also has a digest in the release list, the two must agree. Otherwise the install
ends with the code `manifest_mismatch`.

Neither build is signed. Spork installs a release only from a repository that you accepted. See
[The repository that an engine follows](#the-repository-that-an-engine-follows).

To install a release:

1. Open the **Engines** tab of the **Models** page, and open llama.cpp under **Other engines**.
2. Open **Details and sources**. In the **Repository** part, under **Build**, select **Upstream: ggml-org/llama.cpp** or
   **Unsloth: unslothai/llama.cpp**.
3. Select **Save repository**.
4. If the page says that the repository is not accepted, open **Details and sources**, select
   **Accept unverified installs**, read the dialog, and select **Accept**.
5. Select **Check for releases**. Spork reads the list of releases. After a check, the button reads
   **Check for updates**.
6. Select **Install llama.cpp <version>** to install the release and keep the current default. Select
   **Update llama.cpp to <version>** to install it and make it the default.
7. Read the dialog **Install a release that Spork cannot verify?**, and select the same button in it.
8. Follow the steps of the install on the page. The steps are: read and verify the release, check the
   disk and the driver, download the archive, unpack and check the files, get the libraries beside the
   program, move the copy to its folder, run the engine's own check, add the copy to Spork, and make it
   the default when you chose **Update llama.cpp to <version>**.

Spork runs the program with `--version` during the install. It starts no server and loads no model.

### What the install puts beside the program

The program is `llama-server.exe`. Spork puts it in the folder `engines\llamacpp\<version>`, with the
files of its archives beside it:

- The upstream build adds the CUDA runtime files from its runtime archive: `cudart64_*.dll`,
  `cublas64_*.dll`, and `cublasLt64_*.dll`. A copy from a measured install holds `cudart64_13.dll`,
  `cublas64_13.dll`, and `cublasLt64_13.dll`.
- The Unsloth build puts the files that it needs in its program archive. Spork downloads no second archive.

Spork requires these files beside the program. A PATH entry does not count.

- `ggml-cuda.dll`
- One file of each pattern: `cudart64_*.dll`, `cublas64_*.dll`, and `cublasLt64_*.dll`

When a file is missing, Spork removes what it wrote. The install then ends with the code
`runtime_library_missing`. Choose another release, or report the problem to the publisher.

For the upstream build, the **Engines** tab of the **Models** page shows a notice about the CUDA runtime files, with a
**Read the licence** link. NVIDIA's licence applies to those files.

### Switch the build

To switch to the other build, repeat the steps above with the other build. Copies of the other build stay
installed, and you can use them.

To switch back to a copy, open **Details and sources** and select **Make default** on that copy. A model
that runs keeps the copy that it started with until you load it again.

## Install `vllm`

vLLM is an advanced engine. Install it when you know what it does, and read the dialog before you
confirm.

### Requirements

- An RTX Spark laptop with Windows on Arm64.
- Free disk space for the **Disk space** figure in the dialog, and for the cache of a model's first start.
- Network access to the hosts that the dialog lists.
- The command line on the machine that runs Spork, or a workbench that signed in there or over HTTPS.

### Steps

1. Open the **Engines** tab of the **Models** page, and open vLLM under **Other engines**.
2. Select **Check for releases**. Spork reads the list of releases. After a check, the button reads
   **Check for updates**.
3. If the page says that the repository is not accepted, open **Details and sources**, select
   **Accept unverified installs**, read the dialog, and select **Accept**. The install button turns on
   without a reload.
4. Select the button of the release. It reads **Install vLLM <version>**, or **Update vLLM to <version>**
   when a default copy exists.
5. Read the dialog. It states what the install does.
6. Select **Install** in the dialog to start the install. Select **Cancel** to stop. Cancel sends
   nothing.
7. Follow the steps of the install on the page. The last step runs the check of the engine.

The update notice of vLLM does not install it. Select **View** to open vLLM on the **Engines** tab.

Every release of vLLM is unverified, so its install button is off until you accept the repository.
See [The repository that an engine follows](#the-repository-that-an-engine-follows).

### What the dialog states

| Line | What it means |
|---|---|
| **Download** | About the size of the packages that the install downloads. |
| **Disk space** | About the space of the copy. |
| **Time** | About the minutes that the install takes. |
| **Spork downloads from** | The hosts that the install contacts. |
| Third-party code | The install runs code from others. No key that Spork pins signs it. |
| Pinned by version | The Python packages are pinned by version, not by hash. Spork cannot check that a package is the file its publisher released. |
| The check | The check at the end uses the GPU. Spork skips it while a model is loaded. |

The sizes and the time are estimates. The dialog shows them with **about**.

### Where the files go

Spork puts the copy of vLLM, its Python environment, and its download cache inside the Spork home
folder. To remove the copy, open **Details and sources** on the **Engines** tab of the **Models** page, and select **Remove from Spork**
on the copy.
Spork deletes the folder that it installed.

The first start of a model builds a disk cache of about 29 GB for that model. The
[field notes](../field-notes.md) hold the measurement.

### Try again after a failure

1. Read the step and the message on the page. Spork removes what it wrote.
2. Fix the cause. For example, free disk space, or check the network.
3. Select the button of the release again. Spork starts a new install.

If the page says **Confirm the install first.**, select the button again and select **Install** in
the dialog.

## The repository that an engine follows

Each engine follows one repository for its releases. The **Engines** tab of the **Models** page shows it under
**Repository**. By default these are:

| Engine | Default repository |
|---|---|
| Basalt | `jesdga95/basalt` |
| llama.cpp | `ggml-org/llama.cpp` |
| vLLM | `devjeonghwan/vllm-for-rtx-spark` |

To follow another repository, type `owner/name` for GitHub, or the `https://` address of the
repository on another server that has the release API of Gitea. Leave the field empty to follow
the default. Only the command line, or a workbench that signed in on the machine that runs Spork or over HTTPS, can install an engine or change the repository of an engine.

The page shows the trust of the repository:

| Trust | What it means |
|---|---|
| **Verified** | Spork checks each release with a signing key that is built into Spork. Today this is Basalt from its default repository. |
| **Accepted, not verified** | Spork cannot verify the releases. It checks only that a download is complete, with a checksum from the same release. You accepted installs from this repository. |
| **Not accepted** | Spork cannot verify the releases, and installs none of them until you accept the repository. |

To accept a repository, select **Accept unverified installs**, read the dialog, and select
**Accept**. Installing a release runs its code on your machine, so accept only a repository that
you trust.

The acceptance holds for that repository only. When you change the repository, Spork asks
again. **Take back the acceptance** ends it.

From its default repository, Basalt always needs a valid signature. Spork never installs a release
that has no checksum file.
