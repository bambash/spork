// Package bench measures the model that is loaded now: the time to the
// first token, the decode speed and the prompt speed, over a fixed suite of
// requests, and keeps each run as one JSON file under history/bench in the
// home directory.
//
// A run sends its requests through the internal handler of the gateway, one
// at a time, with streaming, a fixed max_tokens and temperature 0. It never
// loads or unloads a model: Start refuses when no instance is ready, and a
// run stops when the ready instance changes. One run measures at a time.
//
// The first request is a warm-up that fills the caches of the engine (field
// note FN-52). It is reported apart and does not count in the medians. Decode
// time runs from the first token to the last, so the decode speed counts one
// token fewer than the reply holds (FN-76).
//
// A run keeps no prompt and no reply text: the prompts are fixed texts of
// the suite, and of a reply only the counts and the times are kept.
package bench
