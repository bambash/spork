# Devices

This page lists the devices on which Spork was tried, and tells you how to add yours.

## Devices that were tried

| Device | Memory | Driver | What was verified | Source | Date |
|---|---|---|---|---|---|
| ASUS ProArt P16 (H7607BA), NVIDIA RTX Spark N1X | 128 GB, 96 GB of it given to the GPU | NVIDIA 621.12, Windows 11 Pro on Arm build 28000 | The reference machine. Every note marked "Measured" in the field notes, and the reference speeds with Basalt 0.8.0. | [Field notes](field-notes.md) | 2026-12-18 |
| NVIDIA GeForce RTX 5080 in an x86-64 machine, under WSL2 | 16 GB of GPU memory | NVIDIA 610.88, WSL2 | A source build. An install of Basalt 0.10.0, a start of the engine, a load of a model, and a restart of Spork that takes a running engine back. | [Field notes, FN-49](field-notes.md) | 2026-12-21 |

Every other device is untested.

## Send a device report

A report from another device shows what works there and what does not. A report where everything
works helps as much as a report of a problem.

1. Load a model, and run a benchmark on the **Bench** page.
2. Make the report in one of these ways:
   - On the **Bench** page, under **Device report**, select the results, and click **Make the report**.
   - Run `spork report`. It prints the report of the newest finished benchmark. To pick other
     results, add `--run ID` once for each result, up to 10.
3. Read the report. It holds no user name, host name, serial number, or path. Spork sends the
   report nowhere.
   - Spork finds the user name and the host name only as whole words. A name inside a longer
     word stays in the report, so read the model names and the settings before you post it.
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
| Device | **Laptop model**, and the GPU in the report text |
| Memory | **Memory** |
| Driver | **NVIDIA driver version** and **Windows version** |
| What was verified | **What worked**, **Benchmark results**, and **What did not work** |
| Source | A link to the issue of the report |
| Date | The date of the report |
