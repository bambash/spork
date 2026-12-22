# D1381-3: A group signal goes through a descriptor

Date: 2026-12-22

## Decision

Adds to D25 and D81. Spork signals a Linux process group through a descriptor of its first
process, which it opens before the identity check. A kernel older than 6.9 has no such call,
and Spork then checks and signals in two steps. A kernel with no process descriptors does the
same. A descriptor that cannot be opened for another reason gives an error and no signal.

## Why

The descriptor names the process that was checked. The signal goes to the group of that
process, also when the ID has passed to another group after the check.

On an older kernel, the kernel keeps the ID while the group has a member. So only the end of
the whole group opens the gap.

## Rejected

- One signal to each member through its own descriptor on older kernels. A member that starts
  another process during the pass is missed, and that process can keep GPU memory. That is
  more likely than the gap.
- No group signal on older kernels. Processes that left the tree would keep running.
