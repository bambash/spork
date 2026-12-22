package daemon

import (
	"errors"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/winsys"
)

// otherBootRunFile writes a run file that names the process of this test, with a
// boot ID that is not the boot ID of this run of the system. The boot ID is invented.
func otherBootRunFile(t *testing.T, opts Options) {
	t.Helper()
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	self, err := proc.New(nil).Self()
	if err != nil {
		t.Fatal(err)
	}
	info := client.RunInfo{PID: self.PID, Created: self.Created, Boot: "invented-boot-of-an-earlier-run", ControlAddr: "127.0.0.1:1"}
	if err := client.WriteRunInfo(opts.Layout, info); err != nil {
		t.Fatal(err)
	}
}

// TestARunFileOfAnotherBootDoesNotBlockAStart: the process of the run file runs, but
// it belongs to an earlier run of the system. A second start with the lock free works.
func TestARunFileOfAnotherBootDoesNotBlockAStart(t *testing.T) {
	opts := testOptions(t)
	otherBootRunFile(t, opts)
	if _, err := client.ReadRunInfo(opts.Layout); !errors.Is(err, client.ErrNotRunning) {
		t.Fatalf("ReadRunInfo = %v, want ErrNotRunning for a run file of another boot", err)
	}
	if _, err := client.New(opts.Layout); !errors.Is(err, client.ErrNotRunning) {
		t.Fatalf("client.New = %v, want ErrNotRunning", err)
	}

	d := start(t, opts)
	if d.info.ControlAddr == "127.0.0.1:1" {
		t.Errorf("the run file holds the address of the run file of another boot")
	}
	if err := d.stop(t); err != nil {
		t.Fatalf("Run after the cancel: %v", err)
	}
}

// TestAHeldLockOfAnotherBootNamesNoAddress: while another daemon holds the lock, the
// refusal names no address that a run file of another boot gives.
func TestAHeldLockOfAnotherBootNamesNoAddress(t *testing.T) {
	opts := testOptions(t)
	otherBootRunFile(t, opts)
	unlock, err := winsys.LockFile(opts.Layout.DaemonLock())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unlock() }()

	err = run(callContext(t), opts, testSystem(newFakeClock()))
	de := wantCode(t, err, CodeAlreadyRunning)
	if len(de.Detail) != 0 || strings.Contains(err.Error(), "127.0.0.1:1") {
		t.Errorf("error = %v, detail %v: want no address of the run file of another boot", err, de.Detail)
	}
}
