# D42: A failed load on demand brings the old model back

Date: 2026-12-19

## Decision

A load on demand that fails before its model is ready brings back the model that its swap unloaded, once. The fleet remembers the failed load in memory for 15 minutes, keyed by the model files, the engine copy and the launch settings; while the record holds, the gateway answers a request for that model at once and starts and stops nothing. A load from the workbench always tries.

## Why

A client that sends the same request again unloaded the working model and started the engine at each try, and left nothing loaded. The record lives in memory only, so a restart of the daemon, a change of the files, the engine or the settings, or a load by the owner gives the model a new try.
