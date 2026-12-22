# D63: No engine start during a prep job

Date: 2026-12-20

## Decision

While a prep job is reserved or runs, the fleet starts no engine. An explicit start gets 409 `prep_job_running` with the job as `job`, and a load on demand gets 503 `model_load_failed` with the class `prep_running`; both are refused before anything is stopped. A swap that is under way when the job starts can still end with its old model stopped, and a start that prep refuses still holds the job slot for its checks.

## Why

A conversion can run for an hour, so a queued load would hold a chat client that long, and a refusal names the job so that the owner can wait or cancel it. D20 queues two loads; this row refuses a load that comes during a conversion.
