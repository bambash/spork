# D1573: Spork recognizes an RTX Spark under WSL2

Date: 2026-12-23

## Decision

Adds to D1448 and changes one point of D1570. D1570 says that on 2026-12-23 "Spork did not
recognize the RTX Spark. Doctor skipped the checks that need it, the check of the system libraries
of Basalt among them." From now on Spork recognizes it, under WSL2, by the three signs below.
Doctor runs `machine.identity`, `driver.version`, the driver row of `engine.basalt`, `memory.share`
and `memory.headroom` there. It still skips `runtime.basalt`, the check of the system libraries of
Basalt, until a later change. The other limits of D1570 stay until a decision changes them.
Spork changes no setting of Windows and no driver inside Linux. The fit and the proposal of launch
settings under WSL2 are decided by later decisions. Until then Spork proposes no launch settings
there, and D1570's "Spork proposed no launch settings." holds for that system.

Linux gets the verdict `spark_wsl2`, a new value of the API, when three things are true:

- The processor is Arm64.
- The kernel release has the mark of WSL2.
- The name of the GPU that Spork uses has the words "RTX Spark".

Under WSL2 on Arm64, a GPU with another name, a GPU without a name, and an NVIDIA tool that gave no
answer read `unknown`. A list of the tool with no GPU reads `not_spark`.

Linux on Arm64 without WSL2 never gets the verdict. With a GPU named RTX Spark it reads `unknown`,
and otherwise `not_spark`. The reason says that nobody has tried Spork on such a system, as D1570
does.

The rules of D1448 for Linux x86-64 stay. The verdicts of Windows stay.

On `spark_wsl2`, the oldest driver branch is R616, because the driver is the one of Windows on Arm.
Doctor checks no setting of Windows there. The rules of D56 for the RAM that Windows sees do not run
there.

## Why

WSL2 shows Linux no maker and no model of the device, so the rule of Windows cannot run. Spork takes
WSL2 on Arm64 to run on Windows on Arm, and the verdict relies on that. The name of the GPU tells
an RTX Spark from another NVIDIA GPU in such a machine.

The RAM of the profile is the RAM of the virtual machine. A verdict of its own keeps the checks and
the rules for the RAM of Windows away from it.

## Rejected

- `spark_untested`: a virtual machine with 30 GB of RAM would get the RAM cap that was measured on
  Windows with 30.5 GiB.
- `rtx_linux` for Arm64: its texts and rules are for x86-64 with a GPU that has its own memory.
- Arm64 and WSL2 without the name: an external GPU would make any Windows on Arm machine an RTX
  Spark.
- The size of the memory share as a sign: the owner changes it in the firmware.
