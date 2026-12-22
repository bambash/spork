package prep

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/proc"
)

// bootOf returns a boot ID function that gives the text.
func bootOf(boot string) func() (string, error) {
	return func() (string, error) { return boot, nil }
}

// unreadableBoot is a boot ID function that cannot read the ID.
func unreadableBoot() (string, error) { return "", errors.New("the boot ID file is missing") }

// countingProcs counts the calls of Stop, and passes every call on.
type countingProcs struct {
	Procs
	mu    sync.Mutex
	stops int
}

func (c *countingProcs) Stop(ctx context.Context, id proc.Identity, opts proc.StopOptions) error {
	c.mu.Lock()
	c.stops++
	c.mu.Unlock()
	return c.Procs.Stop(ctx, id, opts)
}

// stopCount returns the number of calls of Stop.
func (c *countingProcs) stopCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stops
}

// readStateWhen reads the saved state and its bytes once the state matches. The job
// writes the file in the background, and on Windows a read during a write fails, so a
// failed read is tried again.
func readStateWhen(t *testing.T, h *harness, ok func(stateFile) bool) (stateFile, []byte) {
	t.Helper()
	path := filepath.Join(h.home, "state", "prep.json")
	deadline := time.Now().Add(10 * time.Second)
	for {
		st, err := loadState(path)
		data, readErr := os.ReadFile(path)
		if err == nil && readErr == nil && ok(st) {
			return st, data
		}
		if time.Now().After(deadline) {
			t.Fatalf("the saved state does not match: load %v, read %v", err, readErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestTheStateNamesTheBootOfTheConverter: a converter of a system with a boot ID
// keeps the ID in the state. A system without one saves no such field.
func TestTheStateNamesTheBootOfTheConverter(t *testing.T) {
	tests := []struct {
		name string
		boot string
	}{
		{"with a boot ID", "boot-a"},
		{"without one", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, blockConverter, func(o *Options, _ *harness) { o.BootID = bootOf(tt.boot) })
			started, err := h.svc.Start(context.Background(), h.request())
			if err != nil {
				t.Fatal(err)
			}
			<-h.procs.started
			st, data := readStateWhen(t, h, func(st stateFile) bool {
				return st.Running != nil && st.Running.Process != (proc.Identity{})
			})
			if got := st.Running.Boot; got != tt.boot {
				t.Errorf("the state names boot %q, want %q", got, tt.boot)
			}
			if has := strings.Contains(string(data), `"boot"`); has != (tt.boot != "") {
				t.Errorf("the state has a boot field = %v, want %v: %s", has, tt.boot != "", data)
			}
			if _, err := h.svc.Cancel(context.Background(), started.ID); err != nil {
				t.Fatal(err)
			}
			waitNotRunning(t, h)
		})
	}
}

// TestRecoverTreatsARecordOfAnotherBootAsEnded: a converter of an earlier run of the
// system has ended. Recover asks and stops nothing, even when a process with the same
// identity runs now.
func TestRecoverTreatsARecordOfAnotherBootAsEnded(t *testing.T) {
	for _, group := range []bool{false, true} {
		for _, pending := range []bool{false, true} {
			name := "running job"
			if pending {
				name = "pending entry"
			}
			if group {
				name += ", with a group"
			} else {
				name += ", without a group"
			}
			t.Run(name, func(t *testing.T) {
				h := newHarness(t, blockConverter, func(o *Options, h *harness) {
					o.BootID = bootOf("boot-b")
					if group {
						h.procs.group = testGroup
					}
				})
				id := unfinished(t, h)
				const jobID = "p-0123456789ab"
				r := runningFor(h, jobID)
				r.Process = id
				r.Boot = "boot-a"
				writeFile(t, filepath.Join(r.WorkDir, "out", "x.basalt"), "partial")
				if pending {
					savePending(t, h, r)
				} else {
					saveRunning(t, h, r)
				}

				if err := h.svc.Recover(context.Background()); err != nil {
					t.Fatal(err)
				}
				if stops := h.procs.stopCalls(); len(stops) != 0 {
					t.Errorf("Stop was called %d times, want none", len(stops))
				}
				if !h.procs.Alive(id) {
					t.Errorf("the converter of the other boot was stopped")
				}
				if _, err := os.Stat(r.WorkDir); !os.IsNotExist(err) {
					t.Errorf("the work folder is still there: %v", err)
				}
				st := stateOf(t, h)
				if st.Running != nil || len(st.Pending) != 0 {
					t.Errorf("state = running %v, pending %d; want neither", st.Running, len(st.Pending))
				}
				if !pending && (len(st.History) != 1 || st.History[0].State != apitypes.PrepJobInterrupted) {
					t.Errorf("history = %+v, want one interrupted record", st.History)
				}
				if busy, _ := h.svc.Running(); busy {
					t.Errorf("Running = true after the record of another boot")
				}
			})
		}
	}
}

// TestRecoverKeepsAPublishedPackOfAnotherBoot: the pack of a job of another boot is
// complete. It stays, the job is done, and the converter is left alone.
func TestRecoverKeepsAPublishedPackOfAnotherBoot(t *testing.T) {
	h := newHarness(t, blockConverter, func(o *Options, _ *harness) { o.BootID = bootOf("boot-b") })
	id := unfinished(t, h)
	const jobID = "p-0123456789ab"
	r := runningFor(h, jobID)
	r.Process = id
	r.Boot = "boot-a"
	r.Published = true
	r.Targets = []string{filepath.Join(h.models, "Example.basalt")}
	writeFile(t, filepath.Join(r.WorkDir, "out", "Example.basalt"), "pack")
	if err := os.Link(filepath.Join(r.WorkDir, "out", "Example.basalt"), r.Targets[0]); err != nil {
		t.Fatal(err)
	}
	saveRunning(t, h, r)

	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if stops := h.procs.stopCalls(); len(stops) != 0 {
		t.Errorf("Stop was called %d times, want none", len(stops))
	}
	if data, err := os.ReadFile(r.Targets[0]); err != nil || string(data) != "pack" {
		t.Errorf("the published pack was changed or removed: %q, %v", data, err)
	}
	st := stateOf(t, h)
	if len(st.History) != 1 || st.History[0].State != apitypes.PrepJobDone {
		t.Errorf("history = %+v, want one done record", st.History)
	}
}

// TestRecoverSignalsNothingWithoutAProof: a record that the system cannot prove
// keeps its converter alone. A converter that runs keeps its entry waiting. The
// message names its PID.
func TestRecoverSignalsNothingWithoutAProof(t *testing.T) {
	tests := []struct {
		name  string
		saved string
		now   func() (string, error)
	}{
		{"saved without a boot ID, boot ID now", "", bootOf("boot-a")},
		{"saved boot ID, boot ID unreadable now", "boot-a", unreadableBoot},
		{"no boot ID saved, boot ID unreadable now", "", unreadableBoot},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			h := newHarness(t, blockConverter, func(o *Options, _ *harness) {
				o.BootID = tt.now
				o.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			})
			id := unfinished(t, h)
			r := runningFor(h, "p-0123456789ab")
			r.Process = id
			r.Boot = tt.saved
			savePending(t, h, r)

			if err := h.svc.Recover(context.Background()); err != nil {
				t.Fatal(err)
			}
			if stops := h.procs.stopCalls(); len(stops) != 0 {
				t.Errorf("Stop was called %d times, want none", len(stops))
			}
			if !h.procs.Alive(id) {
				t.Fatal("the converter without a proof was stopped")
			}
			st := stateOf(t, h)
			if len(st.Pending) != 1 {
				t.Errorf("pending entries = %d, want the entry kept", len(st.Pending))
			}
			if busy, job := h.svc.Running(); !busy || job != r.JobID {
				t.Errorf("Running = %v, %q; want true and job %q", busy, job, r.JobID)
			}
			if !strings.Contains(logs.String(), "pid="+strconv.Itoa(id.PID)) {
				t.Errorf("the log does not name the process %d: %s", id.PID, logs.String())
			}
		})
	}
}

// TestRecoverSettlesAnUnprovenConverterThatEnded: the process of an unproven record
// has ended. The entry settles with no signal.
func TestRecoverSettlesAnUnprovenConverterThatEnded(t *testing.T) {
	tests := []struct {
		name  string
		group string
	}{
		{"without a group", ""},
		{"with a group, which is named in the log", testGroup},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			h := newHarness(t, blockConverter, func(o *Options, _ *harness) {
				o.BootID = bootOf("boot-a")
				o.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			})
			r := runningFor(h, "p-0123456789ab")
			r.Process = proc.Identity{PID: 9, Created: 9, Group: tt.group}
			savePending(t, h, r)

			if err := h.svc.Recover(context.Background()); err != nil {
				t.Fatal(err)
			}
			if stops := h.procs.stopCalls(); len(stops) != 0 {
				t.Errorf("Stop was called %d times, want none", len(stops))
			}
			if st := stateOf(t, h); len(st.Pending) != 0 {
				t.Errorf("pending entries = %d, want none", len(st.Pending))
			}
			warned := strings.Contains(logs.String(), "cannot check for processes that the converter started")
			if warned != (tt.group != "") {
				t.Errorf("the group warning in the log = %v, want %v: %s", warned, tt.group != "", logs.String())
			}
		})
	}
}

// TestRecoverStopsAConverterOfThisBoot: the record and the system name the same boot,
// so the converter is a proven process and one stop runs.
func TestRecoverStopsAConverterOfThisBoot(t *testing.T) {
	tests := []struct {
		name  string
		saved string
		now   string
	}{
		{"equal boot IDs", "boot-a", "boot-a"},
		{"no boot ID needed", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, blockConverter, func(o *Options, _ *harness) { o.BootID = bootOf(tt.now) })
			id := unfinished(t, h)
			r := runningFor(h, "p-0123456789ab")
			r.Process = id
			r.Boot = tt.saved
			saveRunning(t, h, r)

			if err := h.svc.Recover(context.Background()); err != nil {
				t.Fatal(err)
			}
			if h.procs.Alive(id) {
				t.Errorf("the converter of this boot still runs")
			}
			if stops := h.procs.stopCalls(); len(stops) != 1 || stops[0].id != id {
				t.Errorf("Stop calls = %+v, want one for the recorded process", stops)
			}
		})
	}
}
