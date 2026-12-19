// Package engine is the contract between Spork and an inference engine. An
// adapter implements Engine for one engine. The fleet, the engine manager,
// the recipes and the gateway work through the contract and never name an
// engine.
//
// The package also holds the rules that every adapter obeys, as helpers that
// the adapters share:
//
//   - The host, the port and the key are managed. Their names are refused
//     as options, and they are the last arguments, so no option can change
//     them (CheckRequest, Args, CheckPlan).
//   - An engine listens on 127.0.0.1 or on ::1 and nowhere else
//     (IsLoopbackHost).
//   - The key is never an argument. It travels in the environment or in a
//     file that only the user can read (KeyFile, LaunchPlan.WriteFiles). A
//     plan and its files mask it when they are shown (Secret, MaskSecrets).
//   - The mask is never a key. A masked secret reveals nothing. A plan that
//     was masked or read back from JSON is a masked copy: it is for reading
//     only, and WriteFiles and CheckPlan refuse it (Secret.IsMasked,
//     LaunchPlan.IsMasked).
//   - An option is a plain name with a plain scalar value. A managed key and
//     a refused key are refused (CheckRequest, CheckOptions).
//   - A switch that a recipe turns off is off in the engine. Where nothing
//     can be written that turns it off, the recipe is refused. So is a
//     recipe that sets a switch together with the option that turns it off
//     (Setting.Off, OptionArgs).
//   - An engine gets a scrubbed environment. A recipe cannot set a variable
//     that the engine reads as an option or as its key (BuildEnv, EnvSpec).
//     No entry of EnvSpec.Refuse takes a system variable away from the
//     engine (SystemEnv).
//
// An adapter calls CheckRequest first in its Plan method and CheckPlan last.
// The package enginetest holds the contract test that every adapter passes.
//
// The package imports only the standard library, so every layer can use it.
package engine
