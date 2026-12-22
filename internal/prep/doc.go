// Package prep runs conversion jobs. A job turns a GGUF model or a safetensors
// checkpoint into a Basalt pack with the converter of the installed Basalt.
//
// A job runs one at a time. It never overwrites a pack and never changes a
// source file. It writes into a work folder of its own, and it publishes the
// pack with hard links only after the pack passes verification.
//
// The converter runs in a process group of its own. When it ends, or when the job is
// canceled, the job ends what the group still holds before it reads the pack or
// removes the work folder. A process that cannot be ended fails the job, and it counts
// as a running conversion while the system reports it alive.
//
// The package reaches the fleet, the library, the memory sampler, the sleep
// guard and the processes through interfaces. Tests pass fakes for them.
package prep
