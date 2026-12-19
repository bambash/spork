// Package fake is the pretend engine. It serves the APIs of a real engine
// with invented text, at a set speed, after a set load time, and it can fail
// in the ways that a real engine fails. Spork uses it for tests, for demos
// and for screenshots, so nothing in the code base needs a GPU or a model
// file to run.
//
// The package has three parts:
//
//   - Server is the HTTP server. A test starts it inside the test process,
//     with httptest and a ManualClock.
//   - Run is the engine process. The hidden command "spork fake-engine" calls
//     it, and so does a test binary that starts itself again.
//   - Adapter is the engine adapter. It plans a start of the Spork program
//     with the hidden command, and reads readiness and metrics.
//
// The reply text depends only on the prompt, so a test knows the reply. The
// package never logs a prompt or a reply.
//
// A test that starts an engine process gives it a maximum lifetime, with
// AdapterOptions.MaxLifetime or ProcessConfig.MaxLifetime. The process then
// ends by itself when the test program was killed and could not end it.
package fake
