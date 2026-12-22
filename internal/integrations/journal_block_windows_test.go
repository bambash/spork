package integrations

import (
	"os"
	"testing"
)

// blockJournalSave makes the next save of the journal fail after its read has
// worked. An open handle without the delete share mode stops the rename that
// the save makes over the journal file. The handle is closed when the test
// ends.
func blockJournalSave(t *testing.T, j journal) {
	t.Helper()
	f, err := os.Open(j.path())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
}
