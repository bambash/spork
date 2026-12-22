//go:build !windows

package integrations

import (
	"os"
	"testing"
)

// blockJournalSave makes the next save of the journal fail after its read has
// worked. The state folder becomes read only, so the save cannot make its
// temporary file. The folder is made writable again when the test ends.
func blockJournalSave(t *testing.T, j journal) {
	t.Helper()
	dir := j.layout.StateDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}
