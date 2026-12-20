# Devices

This page lists the devices on which Spork was tried, and tells you how to add yours.

## Devices that were tried

| Device | Memory | Driver | What was verified | Source | Date |
|---|---|---|---|---|---|
| ASUS ProArt P16 (H7607BA), NVIDIA RTX Spark N1X | 128 GB, 96 GB of it given to the GPU | NVIDIA 621.12, Windows 11 Pro on Arm build 28000 | The reference machine. Every note marked "Measured" in the field notes, and the reference speeds with Basalt 0.8.0. | [Field notes](field-notes.md) | 2026-12-18 |

Every other RTX Spark device is untested.

## Send a device report

A report from another device shows what works there and what does not. A report where everything
works helps as much as a report of a problem.

1. Open [a new issue](https://github.com/bambash/spork/issues/new/choose), and choose the form
   **Device report**.
2. Fill in:
   - The laptop model: the maker, the model, and the model number.
   - The memory, and how much of it the GPU gets. The Doctor check `memory.share` shows the share.
   - The NVIDIA driver version. The Doctor check `driver.version` shows it.
   - The Windows edition and build, as `winver` shows them.
   - The output of `spork version`.
   - The engines that you tried, what worked, with the speed in tokens per second, and what did not.
   - The output of `spork doctor`.
3. Read everything that you paste. Replace each private path, user name, and host name. Never paste a
   token, an API key, or a password.

A command that writes such a report for you, `spork report`, is not built yet.
