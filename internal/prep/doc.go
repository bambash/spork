// Package prep runs conversion jobs. A job turns a GGUF model or a safetensors
// checkpoint into a Basalt pack with the converter of the installed Basalt.
//
// A job runs one at a time. It never overwrites a pack and never changes a
// source file. It writes into a work folder of its own, and it publishes the
// pack with hard links only after the pack passes verification.
//
// The package reaches the fleet, the library, the memory sampler, the sleep
// guard and the processes through interfaces. Tests pass fakes for them.
package prep
