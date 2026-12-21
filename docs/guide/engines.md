# Engines

This page explains the inference engines that Spork runs, how Spork finds them, and how it installs
and updates Basalt and llama.cpp.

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

## Install and update llama.cpp

Spork installs llama.cpp from one of two builds. Each build comes from its own repository. You choose
the build on the **Engines** page, under **Repository**.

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

1. Open the **Engines** page.
2. In the **Repository** part of llama.cpp, under **Build**, select **Upstream: ggml-org/llama.cpp** or
   **Unsloth: unslothai/llama.cpp**.
3. Select **Save repository**.
4. If the page says that the repository is not accepted, select **Accept unverified installs**.
   Read the dialog, and select **Accept**.
5. Select **Check for updates**. Spork reads the list of releases.
6. Select **Install <version>** to install the release and keep the current default. Select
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

For the upstream build, the **Engines** page shows a notice about the CUDA runtime files, with a
**Read the licence** link. NVIDIA's licence applies to those files.

### Switch the build

To switch to the other build, repeat the steps above with the other build. Copies of the other build stay
installed, and you can use them.

To switch back to a copy, select **Make default** on that copy. A model that runs keeps the copy that
it started with until you load it again.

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

Spork does not install vLLM. It uses the copies that are already on your disk.

The repository setting of vLLM is kept, but Spork reads no release from it yet. The
[roadmap](../roadmap.md) has the plan.
