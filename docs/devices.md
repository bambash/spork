# Devices

This page lists the devices on which Spork was tried, and tells you how to add yours.

## Devices that were tried

| Device | GPU | Memory | System | Driver | What was verified | Source | Date |
|---|---|---|---|---|---|---|---|
| ASUS ProArt P16 (H7607BA) | NVIDIA RTX Spark N1X | 128 GB, about 30.5 GB visible to Windows, 96 GB given to the GPU | Windows 11 Pro, build 28000, arm64 | NVIDIA 621.12 | The reference machine. Every note marked "Measured" in the field notes, and the reference speeds with Basalt 0.8.0. | [Field notes](field-notes.md) | 2026-12-18 |
| An x86-64 machine | NVIDIA GeForce RTX 5080 | 16 GB GPU memory | Linux under WSL2, Ubuntu 24.04, x86-64 | NVIDIA 610.88 | A source build. An install of Basalt 0.10.0, a start of the engine, a load of a model, and a restart of Spork that takes a running engine back. | [Field notes, FN-49](field-notes.md) | 2026-12-21 |
| An RTX Spark | NVIDIA RTX Spark N1X | 96 GB given to the GPU, about 30.5 GiB visible to Windows | Linux on Arm64 under WSL2, Ubuntu 26.04, on Windows 11 on Arm | NVIDIA 621.12 | A trial build of Spork from `main`, with changes that a release does not have. Basalt 0.10.0. An install of Basalt, loads of Qwen4 35B-A3B NVFP4 and Mistral 5 Nano MXFP4 on the GPU, and a swap on demand. In the trial, Doctor did not recognize an RTX Spark, and Spork proposed no launch settings. From version 0.7.0, Spork recognizes an RTX Spark under WSL2. See [Arm64 under WSL2](guide/install.md#arm64-under-wsl2). | [Field notes, FN-87 to FN-91](field-notes.md) | 2026-12-23 |
| An RTX Spark | NVIDIA RTX Spark N1X | 96 GB given to the GPU, about 30.5 GiB visible to Windows | Linux on Arm64 under WSL2, Ubuntu 26.04, on Windows 11 on Arm | NVIDIA 621.12 | Spork 0.7.0 from the release. The archive starts, an install of Basalt 0.11.0 with the cuBLAS download, one load of Muse Glimmer 1.5 30B NVFP4 from the Linux disk, and an unload. | [Arm64 under WSL2](guide/install.md#arm64-under-wsl2), [FN-94 to FN-96](field-notes.md) | 2026-12-23 |

Every other device is untested.

## Send a device report

A report from another device shows what works there and what does not. A report where everything
works helps as much as a report of a problem.

1. Load a model, and run a benchmark on the **Bench** page, or run `spork bench MODEL` in a terminal.
2. Make the report in one of these ways:
   - On the **Bench** page, under **Device report**, select the results, and click **Make the report**.
   - Run `spork report`. It prints the report of the newest finished benchmark. To pick other
     results, add `--run ID` once for each result, up to 10.
   - To see the IDs, run `spork bench list`.
3. Read the report. It holds no user name, host name, serial number, or path. Spork sends the
   report nowhere.
   - Spork withholds the user name, the host name, and its short form, when they stand as whole
     words. A name inside a longer word stays in the report, so read the model names and the
     settings before you post it.
   - Spork also withholds an IP address, even inside a longer text.
   - A result from another machine, or from another system or memory, is marked in the **Machine**
     column of the report.
4. Open the form:
   - On the **Bench** page, click **Open the device report form**. The link opens GitHub in your
     browser with the fields filled in. The report text goes to GitHub when the link opens.
   - Or open [a new device report](https://github.com/bambash/spork/issues/new?template=device.yml),
     and paste the report. Nothing goes to GitHub until you submit the form.
5. Fill in **Engines that you tried**, **What worked**, and **What did not work**, and submit the
   form.

To copy the report of `spork report` on Windows, run `spork report | clip`.

## How a report becomes a row

A maintainer reads each report and adds one row to the table of tried devices.

| Column | Comes from the report |
|---|---|
| Device | **Device or GPU** |
| GPU | The GPU in the report text, or **Device or GPU** |
| Memory | **Memory** |
| System | **System version** |
| Driver | **NVIDIA driver version** |
| What was verified | **What worked**, **Benchmark results**, and **What did not work** |
| Source | A link to the issue of the report |
| Date | The date of the report |

A result that the **Machine** column marks as another machine does not count for the row.
