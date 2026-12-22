// Package basalt is the engine adapter of Basalt, the primary engine of
// Spork. It knows how a copy of Basalt looks on disk, what a build can do,
// how one start is spelled, when the engine is ready, what its counters mean
// and why it ended. It starts no process that serves and keeps no state.
//
// A copy of Basalt is an install root with the program bin/basalt on Linux
// and bin\basalt.exe on Windows. The program is a launcher: "basalt serve"
// starts a Python server, and the server starts one engine process for each
// loaded model. On Windows the launcher stays, and holds both in a job that
// ends them when it ends. On Linux the launcher replaces itself with the
// Python server, so the first process keeps its ID and its start time, and its
// program name changes (FN-49). On both systems Spork owns the first process
// and never an engine child.
//
// # What a build offers
//
// Capabilities reads the option tables that the build prints with --help and
// serve --help. A build can add options, and a fork does. An option reaches
// a recipe only when this package has sorted it (sorting.go): it is a
// setting of the schema, or Spork sets it itself. Every other option of the
// build is closed: it is refused, left out on purpose, or not sorted yet.
// Inspect counts the options that are not sorted, so a new build shows what
// a later release of Spork has to look at.
//
// # What the server does with a repeated option
//
// The server reads its options with a parser that has abbreviations off. A
// value option that is given twice takes the last value. A repeatable option
// adds up, and a later value cannot undo an earlier one. Plan puts the
// managed arguments last, so a recipe could not move them even if it set
// them. It cannot set them: ManagedKeys and RefusedKeys hold every spelling,
// and an option that is neither a setting nor managed is not offered at all.
package basalt
