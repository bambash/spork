// Package llamacpp is the engine adapter for llama.cpp: the llama-server
// program that serves GGUF models.
//
// The adapter knows how a copy of llama.cpp looks on disk, what a build can
// do, how one start is spelled, when the server is ready, what its counters
// mean and why it ended. It starts no process that serves and keeps no state.
//
// # Options are sorted, not discovered
//
// llama-server gains options every few weeks, and some of them open a
// listener, download a file, run tools or hand a local file to a caller. The
// contract lets a recipe set every option that the build prints and that is
// neither managed nor refused. The adapter therefore reads the help text of
// the build (ParseHelp), and offers only the options that its own table has
// sorted (Sorting). An option that the table does not know stays closed, and
// the count of such options is a fact of the build (Survey). A release of
// Spork sorts a new option.
//
// # The key and the environment
//
// The key travels in LLAMA_API_KEY and never in an argument. Every option of
// the server has an environment twin, so the adapter refuses LLAMA_API_KEY
// and every name that starts with LLAMA_ARG_ in a recipe, and the plan's
// environment carries no variable of the Spork process besides the system
// variables.
package llamacpp
