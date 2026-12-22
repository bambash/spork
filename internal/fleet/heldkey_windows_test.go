package fleet

import (
	"syscall"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// A key file that another program holds with no sharing keeps the engine. The
// start of the daemon waits the store's time for the file, and the test does
// not depend on that length. When the handle closes, the engine is taken over.
func TestAKeyFileHeldWithNoSharingKeepsTheEngine(t *testing.T) {
	first := newHarness(t)
	ready, _ := readyThenClosed(first)

	name, err := syscall.UTF16PtrFromString(keyPath(first, ready.ID))
	if err != nil {
		t.Fatal(err)
	}
	// Share mode 0: no other handle may read, write or delete the file.
	holder, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("hold the key file: %v", err)
	}
	// The handle closes once: Windows can give the same value to a new handle.
	closed := false
	t.Cleanup(func() {
		if !closed {
			syscall.CloseHandle(holder)
		}
	})

	asked := first.procs.questions()
	second := first.restart()
	wantWaiting(t, second, ready.ID, asked)

	closed = true
	if err := syscall.CloseHandle(holder); err != nil {
		t.Fatalf("close the holder: %v", err)
	}
	got := second.untilState(ready.ID, apitypes.InstanceReady)
	if got.PID != ready.PID {
		t.Errorf("the engine after the hold = pid %d, want pid %d", got.PID, ready.PID)
	}
	if n := len(second.procs.stops()); n != 0 {
		t.Errorf("%d stops, want none", n)
	}
}
