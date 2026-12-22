# D1450-2: The Linux facts hold no free text of a person

Date: 2026-12-22

## Decision

For the facts of the system, the device and the processor, Spork reads a closed list of five files
of Linux, each with a size limit. It takes only the values it needs: `NAME` and `VERSION_ID`; the
processor name and the core counts; the product name; the maker; and the numbers of the kernel
release. It never takes a serial number, a UUID, an asset tag, a host name or a user name. It
leaves out a device name that is a placeholder or the name of a virtual machine. It leaves out a
text that holds a path, an address or a hardware address.

Under WSL2, Spork reads no device, because the firmware files there name the virtual machine.

## Why

The profile goes into reports that people publish. A kernel name, a host name or a serial number
can identify one machine or one person. A reader cannot tell a safe text from an unsafe one by
its place in a file. So the reader takes the smallest text that a report needs.

No reader can recognize every text that a person writes into the firmware of a virtual machine or
of a self-built computer. The report still withholds a value that holds the user name or the host
name.

WSL1 reads `wsl2: false`, because its kernel release holds neither mark. A WSL2 system whose kernel
a person renamed also reads `false`. Both are known gaps.

## Rejected

- **The full kernel text.** A person who builds a kernel can put a name in it. The numbers give
  what a report needs.
- **A comparison with the host name and the user name.** The profile does not read them, so it
  cannot compare a text with them. The report compares them itself.
