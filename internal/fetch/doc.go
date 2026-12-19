// Package fetch is the one way Spork downloads: engines, models, the catalog
// and its own updates.
//
// A download resumes after a stop and is checked before it gets its final
// name. A release feed is read through a cache, so a check for updates costs
// the publisher little. A signature is checked against a pinned public key.
// An archive is unpacked only inside the folder it was given.
//
// Spork runs what it downloads, so every function here refuses what it
// cannot prove safe: an address without TLS, a file with the wrong hash, a
// signature from another key, an archive entry that leaves its folder. A
// refusal leaves no file at the final path.
//
// The package logs only through the logger of Options. It logs an address
// without its query string and never logs a header value.
package fetch
