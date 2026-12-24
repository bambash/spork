// Package integrations points other programs, such as coding agents, at the
// gateway. For each tool it knows where the settings file is under the
// user's home folder, how to detect the tool, which values to set, and how
// to test the result.
//
// Spork changes a file of another program only on an explicit apply, after
// a preview of the settings that it writes. The preview gives a token; the
// apply needs it and refuses when the file or the inputs changed since. The
// apply copies the file beside itself, writes the new file in one step and
// records the SHA-256 of what it wrote in state/integrations-journal.json
// under the home directory. Undo puts the copy back only while the file
// still holds what Spork wrote, and removes a file that Spork created.
//
// The editors change text in place. They never decode and encode a whole
// file, so every other setting, the key order, the spacing and the
// comments stay as they were.
//
// An API key value exists only inside one apply, between its creation and
// the write. A preview shows it masked, and shows no other text of the
// settings file: a value that the apply replaces is hidden (D1651). No log
// line, journal entry, event or API answer holds it.
package integrations
