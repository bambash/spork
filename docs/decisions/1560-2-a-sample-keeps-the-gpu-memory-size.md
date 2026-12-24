# D1560-2: A sample keeps the GPU memory size

Date: 2026-12-24

## Decision

Adds to D75 and D1560. While the NVIDIA tool of the vitals prints no line, a sample holds the name
and the memory size of the GPU from the last lines. The memory in use, the use, the temperature and
the power are null.

The two facts also stay when the tool ends, until it prints again. They are dropped when the machine
has no such tool, and when the tool lists no GPU with a memory size. The sample itself is new, so
D75 still holds: only its GPU memory size can be older.

## Why

The fit takes the size of the GPU memory from the samples. The window of samples starts again when a
model ends (D90). A load that started while the tool was silent kept a reading without that size, and
the state file kept it too (D1517), so the labels missed a value until the model ended.

The samples hold no driver version. So an end of this tool, which starts again after 30 seconds, is
no reason to drop the facts.

## Rejected

- **The size from the machine profile.** The sampler would then depend on a second run of the tool.
- **The last live values.** An old number of the memory in use says something false about now.
