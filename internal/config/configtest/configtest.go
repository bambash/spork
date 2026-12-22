// Package configtest holds what the tests of several packages share about the
// home folder of Spork.
package configtest

import (
	"os"
	"testing"
)

// Home returns a new temporary folder that a test can use as the home of
// Spork. The folder exists and is empty, and it is removed when the test ends.
//
// The mode is set outright: t.TempDir applies the file mode mask of the
// process, and a mask such as 0002 gives a folder that the group can change.
// Layout.Ensure refuses such a home. On Windows the call changes nothing: the
// folder takes the access list of the temporary folder.
func Home(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("make the temporary home private: %v", err)
	}
	return dir
}
