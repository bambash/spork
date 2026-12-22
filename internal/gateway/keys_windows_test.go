package gateway_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/bambash/spork/internal/gateway"
)

// A key file that another program holds with no sharing makes a check
// refuse at once, and the check works again when the handle closes.
func TestAHeldKeyFileRefusesAndThenWorks(t *testing.T) {
	dir := t.TempDir()
	k := newKeysIn(dir, nil)
	_, value := mustCreate(t, k, "laptop", gateway.ScopeInference)
	if _, verdict, err := k.Check(value); err != nil || verdict != gateway.KeyMatched {
		t.Fatalf("Check before the hold = %v, %v; want KeyMatched", verdict, err)
	}

	// Changing the size makes the next check read the file again.
	path := filepath.Join(dir, "keys.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// Share mode 0: no other handle may read the file.
	holder, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("hold the file: %v", err)
	}
	if _, verdict, err := k.Check(value); err == nil || verdict == gateway.KeyMatched {
		t.Fatalf("Check of a held file = %v, %v; want an error and no match", verdict, err)
	}

	if err := syscall.CloseHandle(holder); err != nil {
		t.Fatalf("close the holder: %v", err)
	}
	if _, verdict, err := k.Check(value); err != nil || verdict != gateway.KeyMatched {
		t.Errorf("Check after the handle closed = %v, %v; want KeyMatched", verdict, err)
	}
}
