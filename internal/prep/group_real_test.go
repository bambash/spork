package prep

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/proc"
)

// noGroupProcs starts a process without a group. It is the fallback of a start that
// cannot make a group, and the control of the group tests.
type noGroupProcs struct{ *proc.Manager }

func (n noGroupProcs) Start(ctx context.Context, spec proc.Spec) (proc.Identity, error) {
	spec.Group = false
	return n.Manager.Start(ctx, spec)
}

// startConverter starts the test binary in the role as a converter, with a group,
// from a manager of its own. The test owns the process and ends it at its cleanup.
func startConverter(t *testing.T, h *harness, role string) (*proc.Manager, proc.Identity) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logDir := filepath.Join(h.home, "logs", "prep")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatal(err)
	}
	m := proc.New(nil)
	id, err := m.Start(context.Background(), proc.Spec{
		Program: exe,
		Args:    append(interpreterFlags(), filepath.Join(h.home, rolePrefix+role+".py")),
		Env:     os.Environ(),
		Dir:     h.home,
		LogFile: filepath.Join(logDir, "direct-"+role+".log"),
		Group:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stopProcess(m, id) })
	return m, id
}

// workerIdentity returns the identity that the worker of the job printed to its log.
// The worker is a process of the test, and the cleanup ends it.
func workerIdentity(t *testing.T, h *harness) proc.Identity {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if id, ok := identityInLogs(filepath.Join(h.home, "logs", "prep")); ok {
			t.Cleanup(func() { stopProcess(proc.New(nil), id) })
			return id
		}
		if time.Now().After(deadline) {
			t.Fatal("the worker did not print its identity")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// identityInLogs looks for an "identity " line in the logs of a folder.
func identityInLogs(dir string) (proc.Identity, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return proc.Identity{}, false
	}
	for _, e := range entries {
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			rest, ok := strings.CutPrefix(sc.Text(), "identity ")
			if !ok {
				continue
			}
			var id proc.Identity
			if err := json.Unmarshal([]byte(rest), &id); err == nil && id.PID > 0 {
				_ = f.Close()
				return id, true
			}
		}
		_ = f.Close()
	}
	return proc.Identity{}, false
}

// stopProcess ends a process of the test, with the manager that started it, or with
// a manager of its own for a worker. A process that is gone is not an error.
func stopProcess(m *proc.Manager, id proc.Identity) {
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	_ = m.Stop(ctx, id, proc.StopOptions{})
}

// waitGone fails the test unless the process ends within 15 seconds.
func waitGone(t *testing.T, id proc.Identity) {
	t.Helper()
	m := proc.New(nil)
	deadline := time.Now().Add(15 * time.Second)
	for m.Alive(id) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d still runs", id.PID)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRealCancelEndsAWorkerWhoseParentEnded(t *testing.T) {
	h := realHarness(t, "hang-worker")
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	worker := workerIdentity(t, h)
	if !proc.New(nil).Alive(worker) {
		t.Fatal("the worker is not alive before the cancel")
	}
	end, err := h.svc.Cancel(context.Background(), started.ID)
	if err != nil {
		t.Fatal(err)
	}
	if end.State != apitypes.PrepJobCancelled {
		t.Errorf("state = %q, want cancelled", end.State)
	}
	waitGone(t, worker)
	if _, err := os.Stat(filepath.Join(h.models, workFolder, started.ID)); !os.IsNotExist(err) {
		t.Errorf("the work folder is still there: %v", err)
	}
}

func TestRealConverterLeavesNoWorker(t *testing.T) {
	tests := []struct {
		role  string
		state string
		code  string
	}{
		{"ok-worker", apitypes.PrepJobDone, ""},
		{"fail-worker", apitypes.PrepJobFailed, apitypes.PrepFailureConverter},
	}
	for _, tt := range tests {
		t.Run(tt.role, func(t *testing.T) {
			h := realHarness(t, tt.role)
			started, err := h.svc.Start(context.Background(), h.request())
			if err != nil {
				t.Fatal(err)
			}
			end := h.waitEnd()
			if end.State != tt.state || end.Code != tt.code {
				t.Fatalf("job ended with state %q code %q (%s)", end.State, end.Code, end.Message)
			}
			waitGone(t, workerIdentity(t, h))
			if _, err := os.Stat(filepath.Join(h.models, workFolder, started.ID)); !os.IsNotExist(err) {
				t.Errorf("the work folder is still there: %v", err)
			}
		})
	}
}

// TestRealWorkerStaysWithoutAGroup is the control: without a group, the worker of a
// converter that ended by itself keeps running. The group is what ends it.
func TestRealWorkerStaysWithoutAGroup(t *testing.T) {
	h := realHarness(t, "ok-worker")
	h.svc.opts.Procs = noGroupProcs{proc.New(nil)}
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatal(err)
	}
	if end := h.waitEnd(); end.State != apitypes.PrepJobDone {
		t.Fatalf("job ended with state %q (%s)", end.State, end.Message)
	}
	worker := workerIdentity(t, h)
	if !proc.New(nil).Alive(worker) {
		t.Fatal("the worker stopped without a group; the control proves nothing")
	}
}

// TestRealRecoverEndsAConverterAndItsWorker: a daemon stops while the converter runs.
// A new daemon, with a new manager, ends the converter and its worker. The new
// manager does not hold the group, so its stop reports ErrGroupNotFound, which counts
// as ended.
func TestRealRecoverEndsAConverterAndItsWorker(t *testing.T) {
	tests := []struct {
		name  string
		saved string
		now   string
	}{
		{"no boot ID needed", "", ""},
		{"equal boot IDs", "boot-a", "boot-a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := realHarness(t, "hang-worker")
			_, converter := startConverter(t, h, "hang-worker")
			worker := workerIdentity(t, h)
			const jobID = "p-0123456789ab"
			r := runningFor(h, jobID)
			r.Process = converter
			r.Boot = tt.saved
			saveRunning(t, h, r)

			o := h.opts
			o.Procs = proc.New(nil)
			o.BootID = bootOf(tt.now)
			svc, err := New(o)
			if err != nil {
				t.Fatal(err)
			}
			if err := svc.Recover(context.Background()); err != nil {
				t.Fatal(err)
			}
			waitGone(t, converter)
			waitGone(t, worker)
			st := stateOf(t, h)
			if st.Running != nil || len(st.Pending) != 0 {
				t.Errorf("state after recovery = running %v, pending %d; want neither", st.Running, len(st.Pending))
			}
		})
	}
}

// TestRealRecoverLeavesAConverterOfAnotherBootAlone: a converter of an earlier run of
// the system is a real child of this test. Recover asks and stops nothing, and the
// converter keeps running. The cleanup of startConverter ends it.
func TestRealRecoverLeavesAConverterOfAnotherBootAlone(t *testing.T) {
	h := realHarness(t, "hang-worker")
	_, converter := startConverter(t, h, "hang-worker")
	const jobID = "p-0123456789ab"
	r := runningFor(h, jobID)
	r.Process = converter
	r.Boot = "boot-a"
	saveRunning(t, h, r)

	counted := &countingProcs{Procs: proc.New(nil)}
	o := h.opts
	o.Procs = counted
	o.BootID = bootOf("boot-b")
	svc, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := counted.stopCount(); n != 0 {
		t.Errorf("Stop was called %d times, want none", n)
	}
	if !proc.New(nil).Alive(converter) {
		t.Fatal("the converter of another boot was stopped")
	}
}
