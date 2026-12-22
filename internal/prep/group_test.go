package prep

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/models/basaltpack"
	"github.com/bambash/spork/internal/proc"
)

// testGroup is the group that the fake gives the converter.
const testGroup = "g-1"

// testMember is a process of the group that runs. No test starts it: the fake
// reports it, and no Stop may name it.
var testMember = proc.Identity{PID: 4321, Created: 4321, Group: testGroup}

// syncLog is a log sink that the job goroutine and the test may use together.
type syncLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// withLog makes the service of the harness write its log to a sink, and returns it.
func withLog(o *Options) *syncLog {
	sink := &syncLog{}
	o.Logger = slog.New(slog.NewTextHandler(sink, nil))
	return sink
}

// onlyProcess returns the identity of the one process that the fake started.
func onlyProcess(t *testing.T, h *harness) proc.Identity {
	t.Helper()
	h.procs.mu.Lock()
	defer h.procs.mu.Unlock()
	if len(h.procs.procs) != 1 {
		t.Fatalf("the fake started %d processes, want one", len(h.procs.procs))
	}
	for id := range h.procs.procs {
		return id
	}
	return proc.Identity{}
}

// noStopOfMember fails the test when Stop was called with the identity of a member.
// Prep never ends a process by its identity as a member.
func noStopOfMember(t *testing.T, h *harness, member proc.Identity) {
	t.Helper()
	for _, c := range h.procs.stopCalls() {
		if c.id == member {
			t.Errorf("Stop was called with the identity of a member: %+v", c.id)
		}
	}
}

// setMember sets whether the fake reports the member as running.
func setMember(h *harness, member proc.Identity, running bool) {
	h.procs.mu.Lock()
	defer h.procs.mu.Unlock()
	h.procs.members[member] = running
}

// releasedConverter waits until release is closed, then acts as the ok or the fail
// converter. The wait keeps the first process alive while the test reads the tree.
func releasedConverter(code int, release <-chan struct{}) func(context.Context, proc.Spec) int {
	return func(ctx context.Context, spec proc.Spec) int {
		<-release
		if code == 0 {
			return okConverter(ctx, spec)
		}
		return failConverter(ctx, spec)
	}
}

// memberRuns starts a grouped converter with one running member. It sends two ticks,
// so the member is read, and then lets the converter end by itself. The second tick
// is received only after the first one was handled.
func memberRuns(t *testing.T, code int, groupErr error) (*harness, string) {
	t.Helper()
	release := make(chan struct{})
	h := newHarness(t, releasedConverter(code, release), func(_ *Options, h *harness) {
		h.procs.group = testGroup
		h.procs.groupErr = groupErr
		h.procs.members[testMember] = true
		h.clock.tick = make(chan time.Time)
	})
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	<-h.procs.started
	h.clock.tick <- time.Now()
	h.clock.tick <- time.Now()
	close(release)
	return h, started.ID
}

// checkStayed checks the parts that every failed job with a member must have: the
// state and code, the kept work folder, one pending entry, no published pack, and no
// Stop with the identity of the member.
func checkStayed(t *testing.T, h *harness, jobID string, end apitypes.PrepJob, state, code string) {
	t.Helper()
	if end.State != state || end.Code != code {
		t.Fatalf("job ended with state %q code %q (%s), want %q and %q", end.State, end.Code, end.Message, state, code)
	}
	if _, err := os.Stat(filepath.Join(h.models, workFolder, jobID)); err != nil {
		t.Errorf("the work folder was removed while a member runs: %v", err)
	}
	if n := len(stateOf(t, h).Pending); n != 1 {
		t.Errorf("pending entries = %d, want the job kept", n)
	}
	if got := packFiles(t, h.models); len(got) != 0 {
		t.Errorf("a pack was published: %v", got)
	}
	noStopOfMember(t, h, testMember)
}

func TestConverterStartsInAGroup(t *testing.T) {
	h := newHarness(t, okConverter, nil)
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatal(err)
	}
	h.waitEnd()
	specs := h.procs.startedSpecs()
	if len(specs) != 1 || !specs[0].Group {
		t.Fatalf("the converter was started without a group: %+v", specs)
	}
}

func TestAConverterThatEndsHasItsGroupStopped(t *testing.T) {
	tests := []struct {
		name  string
		run   func(context.Context, proc.Spec) int
		state string
		code  string
	}{
		{"exit 0", okConverter, apitypes.PrepJobDone, ""},
		{"exit 1", failConverter, apitypes.PrepJobFailed, apitypes.PrepFailureConverter},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, tt.run, func(o *Options, h *harness) {
				h.procs.group = testGroup
				// The pack is verified only after the group was stopped.
				o.Verify = func(ctx context.Context, path string, onBytes func(done, total int64)) (*basaltpack.Info, error) {
					if n := len(h.procs.stopCalls()); n == 0 {
						t.Error("the pack was verified before the group was stopped")
					}
					return fakeVerify(ctx, path, onBytes)
				}
			})
			if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
				t.Fatal(err)
			}
			end := h.waitEnd()
			if end.State != tt.state || end.Code != tt.code {
				t.Fatalf("job ended with state %q code %q (%s)", end.State, end.Code, end.Message)
			}
			stops := h.procs.stopCalls()
			if len(stops) != 1 {
				t.Fatalf("Stop was called %d times, want once", len(stops))
			}
			if stops[0].id != onlyProcess(t, h) {
				t.Errorf("Stop got %+v, want the identity of the first process", stops[0].id)
			}
			if !reflect.DeepEqual(stops[0].opts, proc.StopOptions{}) {
				t.Errorf("Stop got options %+v, want none", stops[0].opts)
			}
		})
	}
}

func TestAConverterWithoutAGroupIsNotStoppedAfterItsEnd(t *testing.T) {
	h := newHarness(t, okConverter, nil)
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatal(err)
	}
	if end := h.waitEnd(); end.State != apitypes.PrepJobDone {
		t.Fatalf("job ended with state %q (%s)", end.State, end.Message)
	}
	if n := len(h.procs.stopCalls()); n != 0 {
		t.Errorf("Stop was called %d times for a process without a group", n)
	}
}

func TestAMemberThatStaysFailsTheJobAndIsNamed(t *testing.T) {
	groupErr := errors.New("invented group failure")
	t.Run("exit 0", func(t *testing.T) {
		h, jobID := memberRuns(t, 0, groupErr)
		end := h.waitEnd()
		checkStayed(t, h, jobID, end, apitypes.PrepJobFailed, apitypes.PrepFailureInternal)
		want := "The converter has finished, but Spork did not publish the pack. " + membersMessage([]proc.Identity{testMember})
		if end.Message != want {
			t.Errorf("message = %q, want %q", end.Message, want)
		}
	})
	t.Run("exit 1", func(t *testing.T) {
		h, jobID := memberRuns(t, 1, groupErr)
		end := h.waitEnd()
		checkStayed(t, h, jobID, end, apitypes.PrepJobFailed, apitypes.PrepFailureConverter)
		if !strings.Contains(end.Message, "bad input") {
			t.Errorf("message %q does not hold the converter error", end.Message)
		}
		if !strings.HasSuffix(end.Message, membersMessage([]proc.Identity{testMember})) {
			t.Errorf("message %q does not name the member", end.Message)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		h := newHarness(t, hangConverter, func(_ *Options, h *harness) {
			h.procs.group = testGroup
			h.procs.groupErr = groupErr
			h.procs.members[testMember] = true
		})
		started, err := h.svc.Start(context.Background(), h.request())
		if err != nil {
			t.Fatal(err)
		}
		<-h.procs.started
		end, err := h.svc.Cancel(context.Background(), started.ID)
		if err != nil {
			t.Fatal(err)
		}
		checkStayed(t, h, started.ID, end, apitypes.PrepJobFailed, apitypes.PrepFailureInternal)
		want := "The converter has stopped. " + membersMessage([]proc.Identity{testMember})
		if end.Message != want {
			t.Errorf("message = %q, want %q", end.Message, want)
		}
	})
}

func TestAMemberThatStaysCountsAsARunningConversion(t *testing.T) {
	h, _ := memberRuns(t, 0, errors.New("invented group failure"))
	h.waitEnd()
	busy, job := h.svc.Running()
	if !busy || job == "" {
		t.Fatalf("Running = %v, %q; want the job, because a member runs", busy, job)
	}
	if _, err := h.svc.Start(context.Background(), h.request()); errorCode(err) != apitypes.CodePrepJobRunning {
		t.Errorf("Start error = %v, want %s", err, apitypes.CodePrepJobRunning)
	}
	noStopOfMember(t, h, testMember)

	setMember(h, testMember, false)
	if busy, _ := h.svc.Running(); busy {
		t.Error("Running is true after the member ended")
	}
}

func TestAGroupThatIsNotProvenEmptyWithoutAKnownMember(t *testing.T) {
	h := newHarness(t, okConverter, func(_ *Options, h *harness) {
		h.procs.group = testGroup
		h.procs.groupErr = errors.New("invented group failure")
	})
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	end := h.waitEnd()
	checkStayed(t, h, started.ID, end, apitypes.PrepJobFailed, apitypes.PrepFailureInternal)
	want := "The converter has finished, but Spork did not publish the pack. " + groupUnknownMessage
	if end.Message != want {
		t.Errorf("message = %q, want %q", end.Message, want)
	}
	if busy, _ := h.svc.Running(); busy {
		t.Error("Running is true, and no known process runs")
	}
}

func TestAGroupThatCannotBeCheckedCountsAsEnded(t *testing.T) {
	groupErr := fmt.Errorf("stop: %w", proc.ErrGroupNotFound)
	const warning = "cannot check for processes that the converter started; they count as ended"
	t.Run("exit 0", func(t *testing.T) {
		var logs *syncLog
		h := newHarness(t, okConverter, func(o *Options, h *harness) {
			h.procs.group = testGroup
			h.procs.groupErr = groupErr
			logs = withLog(o)
		})
		started, err := h.svc.Start(context.Background(), h.request())
		if err != nil {
			t.Fatal(err)
		}
		end := h.waitEnd()
		if end.State != apitypes.PrepJobDone {
			t.Fatalf("job ended with state %q code %q (%s)", end.State, end.Code, end.Message)
		}
		if _, err := os.Stat(filepath.Join(h.models, workFolder, started.ID)); !os.IsNotExist(err) {
			t.Errorf("the work folder is still there: %v", err)
		}
		if !strings.Contains(logs.String(), warning) {
			t.Errorf("the log has no warning: %s", logs.String())
		}
	})
	t.Run("cancel", func(t *testing.T) {
		var logs *syncLog
		h := newHarness(t, hangConverter, func(o *Options, h *harness) {
			h.procs.group = testGroup
			h.procs.groupErr = groupErr
			logs = withLog(o)
		})
		started, err := h.svc.Start(context.Background(), h.request())
		if err != nil {
			t.Fatal(err)
		}
		<-h.procs.started
		end, err := h.svc.Cancel(context.Background(), started.ID)
		if err != nil {
			t.Fatal(err)
		}
		if end.State != apitypes.PrepJobCancelled {
			t.Fatalf("job ended with state %q (%s)", end.State, end.Message)
		}
		if _, err := os.Stat(filepath.Join(h.models, workFolder, started.ID)); !os.IsNotExist(err) {
			t.Errorf("the work folder is still there: %v", err)
		}
		if !strings.Contains(logs.String(), warning) {
			t.Errorf("the log has no warning: %s", logs.String())
		}
	})
}

// recoverGrouped saves a running job whose first process is in a group, with the
// given fake state, and runs Recover. The process ends at once when ended is true.
func recoverGrouped(t *testing.T, run func(context.Context, proc.Spec) int, ended bool, groupErr error) (*harness, *running) {
	t.Helper()
	h := newHarness(t, run, func(_ *Options, h *harness) {
		h.procs.group = testGroup
		h.procs.groupErr = groupErr
	})
	id := unfinished(t, h)
	if ended {
		if _, _, err := h.procs.Wait(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	const jobID = "p-0123456789ab"
	r := runningFor(h, jobID)
	r.Process = id
	if err := os.MkdirAll(filepath.Join(r.WorkDir, "out"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(r.WorkDir, "out", "x.basalt"), "partial")
	saveRunning(t, h, r)
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	return h, r
}

func TestRecoverAcceptsAGroupThatCannotBeChecked(t *testing.T) {
	groupErr := fmt.Errorf("stop: %w", proc.ErrGroupNotFound)
	tests := []struct {
		name  string
		run   func(context.Context, proc.Spec) int
		ended bool
	}{
		{"converter alive", blockConverter, false},
		{"converter ended", func(context.Context, proc.Spec) int { return 0 }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, r := recoverGrouped(t, tt.run, tt.ended, groupErr)
			if st := stateOf(t, h); len(st.Pending) != 0 {
				t.Errorf("pending entries = %d, want none", len(st.Pending))
			}
			if _, err := os.Stat(r.WorkDir); !os.IsNotExist(err) {
				t.Errorf("the work folder is still there: %v", err)
			}
			st := stateOf(t, h)
			if len(st.History) != 1 || st.History[0].State != apitypes.PrepJobInterrupted {
				t.Errorf("history = %+v, want one interrupted record", st.History)
			}
		})
	}
}

func TestRecoverKeepsAnEntryWhoseGroupStays(t *testing.T) {
	h, r := recoverGrouped(t, func(context.Context, proc.Spec) int { return 0 }, true, errors.New("invented group failure"))
	if st := stateOf(t, h); len(st.Pending) != 1 {
		t.Errorf("pending entries = %d, want the entry kept", len(st.Pending))
	}
	if _, err := os.Stat(r.WorkDir); err != nil {
		t.Errorf("the work folder was removed while its group stays: %v", err)
	}
}

// TestARecordWithoutAGroupLoads: a record that an older Spork saved has no group in its
// process. It loads, and a process that is gone is not stopped.
func TestARecordWithoutAGroupLoads(t *testing.T) {
	h := newHarness(t, blockConverter, nil)
	const jobID = "p-0123456789ab"
	r := runningFor(h, jobID)
	r.Process = proc.Identity{PID: 9, Created: 9}
	saveRunning(t, h, r)
	if err := h.svc.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(h.procs.stopCalls()); n != 0 {
		t.Errorf("Stop was called %d times for a process that is gone", n)
	}
	if st := stateOf(t, h); len(st.History) != 1 || len(st.Pending) != 0 {
		t.Errorf("state = history %d, pending %d; want one record and no entry", len(st.History), len(st.Pending))
	}
}

// failingTree is a manager whose tree read fails.
type failingTree struct{ *fakeProcs }

func (failingTree) Tree(proc.Identity) ([]proc.Identity, error) {
	return nil, errors.New("invented tree failure")
}

// onlyProcs is a manager without a tree read.
type onlyProcs struct{ Procs }

func sameProcesses(a, b []proc.Identity) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Same(b[i]) {
			return false
		}
	}
	return true
}

func TestReadMembers(t *testing.T) {
	member := func(pid int) proc.Identity { return proc.Identity{PID: pid, Created: int64(pid), Group: testGroup} }
	many := make([]proc.Identity, maxMembers+6)
	for i := range many {
		many[i] = member(5000 + i)
	}
	orphan := member(4001)
	ended := member(4002)
	unknown := proc.Identity{PID: 77, Created: 77, Group: testGroup}
	noGroup := proc.Identity{PID: 78, Created: 78}
	tests := []struct {
		name  string
		setup func(h *harness)
		// id is the first process, and known the processes that were kept before.
		id    func(first proc.Identity) proc.Identity
		known []proc.Identity
		want  []proc.Identity
	}{
		{
			name:  "the members of the tree",
			setup: func(h *harness) { h.procs.members[member(4000)] = true },
			want:  []proc.Identity{member(4000)},
		},
		{
			name:  "a tree error keeps the known processes",
			setup: func(h *harness) { h.svc.opts.Procs = failingTree{h.procs} },
			known: []proc.Identity{orphan},
			want:  []proc.Identity{orphan},
		},
		{
			name:  "a manager without a tree keeps the known processes",
			setup: func(h *harness) { h.svc.opts.Procs = onlyProcs{h.procs} },
			known: []proc.Identity{orphan},
			want:  []proc.Identity{orphan},
		},
		{
			name:  "an empty tree keeps the known processes",
			id:    func(proc.Identity) proc.Identity { return unknown },
			known: []proc.Identity{orphan},
			want:  []proc.Identity{orphan},
		},
		{
			name:  "no group keeps the known processes",
			id:    func(proc.Identity) proc.Identity { return noGroup },
			known: []proc.Identity{orphan},
			want:  []proc.Identity{orphan},
		},
		{
			name:  "a known orphan that runs is kept",
			setup: func(h *harness) { h.procs.members[orphan] = true },
			known: []proc.Identity{orphan},
			want:  []proc.Identity{orphan},
		},
		{
			name:  "a known process that ended is dropped",
			setup: func(h *harness) { h.procs.members[ended] = false },
			known: []proc.Identity{ended},
			want:  []proc.Identity{},
		},
		{
			name: "the list is bounded",
			setup: func(h *harness) {
				for _, m := range many {
					h.procs.members[m] = true
				}
			},
			want: many[:maxMembers],
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t, blockConverter, func(_ *Options, h *harness) { h.procs.group = testGroup })
			first := unfinished(t, h)
			if tt.setup != nil {
				tt.setup(h)
			}
			id := first
			if tt.id != nil {
				id = tt.id(first)
			}
			got := h.svc.readMembers(id, tt.known)
			if !sameProcesses(got, tt.want) {
				t.Errorf("readMembers = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestMembersMessage(t *testing.T) {
	ids := func(n int) []proc.Identity {
		out := make([]proc.Identity, n)
		for i := range out {
			out[i] = proc.Identity{PID: i + 1}
		}
		return out
	}
	tests := []struct {
		n    int
		want string
	}{
		{0, groupUnknownMessage},
		{1, "Spork could not end every process of the converter. Process IDs that still run: 1. Spork loads no model while they run."},
		{8, "Spork could not end every process of the converter. Process IDs that still run: 1, 2, 3, 4, 5, 6, 7, 8. Spork loads no model while they run."},
		{11, "Spork could not end every process of the converter. Process IDs that still run: 1, 2, 3, 4, 5, 6, 7, 8 and 3 more. Spork loads no model while they run."},
	}
	for _, tt := range tests {
		if got := membersMessage(ids(tt.n)); got != tt.want {
			t.Errorf("membersMessage(%d IDs) = %q, want %q", tt.n, got, tt.want)
		}
	}
}

func TestJoinSentences(t *testing.T) {
	tests := []struct{ a, b, want string }{
		{"", "b", "b"},
		{"a", "b", "a. b"},
		{"a.", "b", "a. b"},
		{"a?", "b", "a? b"},
		{"a!", "b", "a! b"},
	}
	for _, tt := range tests {
		if got := joinSentences(tt.a, tt.b); got != tt.want {
			t.Errorf("joinSentences(%q, %q) = %q, want %q", tt.a, tt.b, got, tt.want)
		}
	}
}
