# D76: The basis of a verdict

Date: 2026-12-21

## Decision

While an instance has not ended, a verdict uses the kept reading, and the answer says so with the basis `before_load`. With no instance, it uses the window of samples, with the basis `current`. With an instance and no kept reading, no label is given, with `no_idle_reading`. While a prep job runs, no label is given. The fit routes read the model list of the library scan, as `GET /api/v1/models` does, the engine copies that this run of the daemon has kept, the vitals samples and the coefficient table. They run no program, open no model file and search no folder. A model whose copy is not kept gets no verdict.

## Why

A person picks the next model while one is loaded, so the labels stay. A list of every model must not probe engines at request time.
