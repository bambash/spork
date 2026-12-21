# Engines

This page explains the inference engines that Spork runs, how Spork finds them, and how it installs
and updates Basalt and vLLM.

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

The **Engines** page shows each engine, the copies that Spork found, and their state: **Found and
working**, **Found, but the probe failed**, or **Not found**.

## Find the copies on your disk

Spork looks for a copy of each engine in two places, in this order:

1. The engine folders that you add on the **Engines** page, under **Engine folders**. Add the install
   folder of a copy, or its `bin` folder.
2. The folders of your `Path` that hold the program of the engine.

To add a folder:

1. Open the **Engines** page.
2. Under **Engine folders**, type the full path of the folder in **Folder to add**, and save.
3. Spork looks in the new folder at once. The copy shows with its version and its health: **Can
   run**, **Can run, with a problem**, or **Cannot run**.

When an engine has more than one copy, one of them is the **Default**. Select **Make default** on
another copy to switch. A model that runs keeps the copy it started with until you load it again.

**Remove from Spork** drops a copy that you added from the list. Spork never deletes the files of a copy that it
did not install.

## Install and update Basalt

Spork installs releases of Basalt for you. It installs a new version beside the version that you
use, so a switch back is a click and not a download.

Spork installs Basalt on an RTX Spark laptop that has no copy of Basalt. The Basalt release holds no cuBLAS
libraries, so Spork gets `cublas64_13.dll` and `cublasLt64_13.dll` in one of two ways:

- If a copy of Basalt that Spork knows has the cuBLAS libraries, Spork copies them from that copy.
  An update needs no download.
- If no copy of Basalt on the laptop has the cuBLAS libraries, Spork downloads them from NVIDIA,
  checks their hashes, and puts them beside the program. The NVIDIA CUDA licence applies to them.

Before you install, the **Engines** page links the NVIDIA licence when the install can download the
libraries.

To install a release:

1. Open the **Engines** page.
2. On Basalt, select **Check for updates**. Spork reads the list of releases.
3. Select **Update Basalt to <version>** to install the release and make it the default. Select
   **Install <version>** to install it and keep the current default.
4. Follow the steps of the install on the page. Spork reads and verifies the release, checks the
   disk and the driver, downloads and checks the archive, unpacks it, gets the cuBLAS libraries,
   makes the Python environment, and runs the Basalt self-check.

If a step fails, Spork removes what it wrote and names the step. An install ends when Spork stops,
and Spork removes what it left at its next start.

Spork also looks for new Basalt releases 2 minutes after it starts, and then once a day. A new
release raises a notification. To turn the daily check off, clear **Check for updates once a day**
on the **Settings** page, or run `spork config set updates.check false`.

## Install `vllm`

vLLM is an advanced engine. Install it when you know what it does, and read the dialog before you
confirm.

### Requirements

- An RTX Spark laptop with Windows on Arm64.
- Free disk space for the **Disk space** figure in the dialog.
- Network access to the hosts that the dialog lists.
- A workbench that signed in on the machine that runs Spork.

### Steps

1. Open the **Engines** page.
2. Under **Releases** on vLLM, select **Check for updates**. Spork reads the list of releases.
3. Select the button of the release. It reads **Install <version>**, or **Update vLLM to <version>**
   when a default copy exists.
4. Read the dialog. It states what the install does.
5. Select **Install** in the dialog to start the install. Select **Cancel** to stop. Cancel sends
   nothing.
6. Follow the steps of the install on the page. The last step runs the check of the engine.

The update notice of vLLM does not install it. Select **View** to open the **Engines** page.

### What the dialog states

| Line | What it means |
|---|---|
| **Download** | About the size of the packages that the install downloads. |
| **Disk space** | About the space of the copy, plus about 32 GB for the cache of the first start of a model. |
| **Time** | About the minutes that the install takes. |
| **Spork downloads from** | The hosts that the install contacts. |
| Third-party code | The install runs code from others. No key that Spork pins signs it. |
| Pinned by version | The Python packages are pinned by version, not by hash. Spork cannot check that a package is the file its publisher released. |
| The check | The check at the end uses the GPU. Spork skips it while a model is loaded. |

The sizes and the time are estimates. The dialog shows them with **about**.

### Where the files go

Spork puts the copy of vLLM, its Python environment, and its download cache inside the Spork home
folder. To remove the copy, select **Remove from Spork** on the copy on the **Engines** page.
Spork deletes the folder that it installed.

### Try again after a failure

1. Read the step and the message on the page. Spork removes what it wrote.
2. Fix the cause. For example, free disk space, or check the network.
3. Select the button of the release again. Spork starts a new install.

If the page says **Confirm the install first.**, select the button again and select **Install** in
the dialog.

## The repository that an engine follows

Each engine follows one repository for its releases. The **Engines** page shows it under
**Repository**. By default these are:

| Engine | Default repository |
|---|---|
| Basalt | `jesdga95/basalt` |
| llama.cpp | `ggml-org/llama.cpp` |
| vLLM | `devjeonghwan/vllm-for-rtx-spark` |

To follow another repository, type `owner/name` for GitHub, or the `https://` address of the
repository on another server that has the release API of Gitea. Leave the field empty to follow
the default. Only a workbench that signed in on the machine that runs Spork can install an engine or change the repository of an engine.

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

## What Spork does not install yet

Spork does not install llama.cpp yet. It uses the copies that are already on your disk.

The repository setting of these engines is kept, but Spork reads no release from it yet. The
[roadmap](../roadmap.md) has the plan.
