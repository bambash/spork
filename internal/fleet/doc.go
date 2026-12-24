// Package fleet runs the engine processes of the daemon. It starts one model
// on one engine, watches the engine until the model is ready, reports every
// change of the state as an event, and stops the engine.
//
// An instance is one engine process that serves one model. The fleet runs
// one instance at a time. An instance that has ended stays in the list for a
// while, so a person can read why a load failed.
//
// The states of an instance:
//
//	starting -> loading -> ready -> stopping -> stopped
//	any of the first three -> failed
//
// The public form of an instance is apitypes.Instance. The methods of the
// Manager return it and the events carry it, so there is one shape for every
// reader. A snapshot never holds the engine key.
//
// The fleet reaches an engine through the registry of adapters only. It
// starts and stops a process through the process manager only. Time,
// randomness and the question whether a port is free come from Deps, so a
// test controls them.
//
// # The engine key
//
// Every start makes a new key. The key lives in an engine.Secret in the
// memory of the daemon, in the files that the plan of the adapter writes
// into the instance folder, and in the key file of the fleet there, which
// admits the owner only. A daemon that starts again reads that file to reach
// a ready engine: an adapter can give the key to its engine by the
// environment alone. The key is in no argument, no log of Spork, no event,
// no snapshot and not in the state file. An engine can print its own
// settings into its log, so the fleet masks the key in every log line that
// it gives out.
//
// # Take-over
//
// A ready engine outlives the daemon. A daemon that starts takes it over
// when the record of the state file is of a ready instance, the process with
// the saved process ID and creation time runs the saved program, the adapter
// exists, the key file reads, and the engine answers as ready on the saved
// port. Where the record does not prove the process, the server on the port
// must also refuse a request without the key of the instance and take the same
// request with it. The fleet sends that request with no key first, and sends
// the key only after the refusal. Without a proof and without that answer, the
// fleet leaves the process running and marks the instance with the code
// left_running. A proven engine that fails a later check is stopped, and so is
// a proven engine that had not finished its load, except an engine whose
// program was not read: that one is left running.
// A key file that exists and cannot be read keeps the engine: the instance
// waits in the state starting and tries the file again every 2 seconds.
// Close leaves a ready engine running and stops an engine that is still
// loading.
//
// The record also names the processes that the engine started. When the
// first process ended while no daemon ran, the fleet ends those that it can
// prove. See endTree.
//
// # Idle unload and pins
//
// The policy of the fleet holds one idle time for every model and the list
// of pinned models, and the state file keeps it. The watcher of a ready
// instance stops it once it has answered no gateway request for the idle
// time; a request in flight counts as a use. A pinned model is never
// stopped for idleness, and Swap never evicts it. A person can still stop
// it. An instance that the fleet stopped by itself names the reason in its
// snapshot.
//
// # A load on demand that fails
//
// Swap stops the ready model in the place of the new one. Swap reserves the
// start of the new model before it stops the old one, so no prep job can
// start between the two. When the new load fails before its model is ready,
// the fleet starts the stopped model again
// with the launch settings that it ran with: once, and only when no other
// start took the place in between. A load on demand whose engine ended
// before the model was ready marks the model: while the model files, the
// engine copy and the launch settings stay the same, and for markAge at most,
// or memoryMarkAge when the load ran out of memory, Swap and CheckLoad refuse
// a load on demand of the same model and recipe with a *LoadError, and start
// and stop nothing. A mark is kept for
// each pair of model and recipe. A load on demand whose start the engine
// adapter refuses before a process starts marks the model too. The marks
// live in memory only. A start from the workbench always tries, and a load
// that becomes ready clears the mark of its model and recipe.
//
// # Locks
//
// One mutex guards the table of instances. It is never held across a call to
// an adapter, to the process manager, to the publisher or to a file. One
// goroutine for each instance, the watcher, owns the engine process: it
// alone asks the engine how far it is, sees the process end, and stops it.
package fleet
