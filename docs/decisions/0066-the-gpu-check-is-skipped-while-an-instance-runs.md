# D66: The GPU check is skipped while an instance runs

Date: 2026-12-21

## Decision

The check of an engine that uses the GPU is skipped while an instance runs, loads or is queued, and the record of the copy says `not_run`. The install ends well without the check. The vLLM channel is the first that needs an idle GPU.

## Why

The check of the port imports the engine and can touch the GPU. The adapter of the port says that the check must not run beside a served model without the owner's consent.
