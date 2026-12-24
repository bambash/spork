package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// fakeTop is a topAPI that answers the fleet of a fakeFleet, and the vitals,
// the profile and the request log that its fields hold.
type fakeTop struct {
	*fakeFleet
	vitals     apitypes.VitalsResponse
	vitalsErr  error
	profile    apitypes.MachineProfile
	machineErr error
	usage      apitypes.UsageRequestsResponse
	usageErr   error
	usageCalls int
}

// Vitals answers the sample that the fake holds.
func (f *fakeTop) Vitals(context.Context) (apitypes.VitalsResponse, error) {
	return f.vitals, f.vitalsErr
}

// Machine answers the profile that the fake holds.
func (f *fakeTop) Machine(context.Context) (apitypes.MachineProfile, error) {
	return f.profile, f.machineErr
}

// UsageRequests answers the request log that the fake holds, and counts the reads.
func (f *fakeTop) UsageRequests(context.Context) (apitypes.UsageRequestsResponse, error) {
	f.usageCalls++
	return f.usage, f.usageErr
}

// newFakeTop returns a fake with the demo models, a unified machine, and a
// sample taken one second before the clock of the tests.
func newFakeTop(steps ...fleetStep) *fakeTop {
	return &fakeTop{
		fakeFleet: &fakeFleet{models: demoModels(), steps: steps},
		vitals:    apitypes.VitalsResponse{Sample: topSample(testNow.Add(-time.Second))},
		profile:   apitypes.MachineProfile{OS: "windows", MemoryKind: apitypes.MachineMemoryUnified},
	}
}

// topSample returns a sample of the vitals with invented sizes.
func topSample(at time.Time) *apitypes.Vitals {
	gpuUsed, gpuTotal := int64(3<<30), int64(8<<30)
	avail, total := int64(5<<30), int64(16<<30)
	return &apitypes.Vitals{
		At:     at,
		GPU:    apitypes.VitalsGPU{MemoryUsedBytes: &gpuUsed, MemoryTotalBytes: &gpuTotal},
		Memory: apitypes.VitalsMemory{AvailableBytes: &avail, TotalBytes: &total},
	}
}

// readyTop is the ready demo model, with two requests in flight and a last use
// that is ten seconds old.
func readyTop() apitypes.Instance {
	in := readyInst("i-ready", "demo-mirepoix-9b")
	used := testNow.Add(-10 * time.Second)
	in.LastUsedAt = &used
	in.InFlight = 2
	return in
}

// topDepsFor returns the dependencies of spork top for a fake. A terminal, when
// tty is set, takes control codes of 80 columns and 24 rows. The view ends
// after frames frames, as a Ctrl+C does.
func topDepsFor(f *fakeTop, tty bool, frames int) *topDeps {
	var cancelWatch context.CancelFunc
	calls := 0
	return &topDeps{
		layout:     func() (config.Layout, error) { return config.Layout{Home: "fake-home"}, nil },
		api:        func(config.Layout) (topAPI, error) { return f, nil },
		now:        func() time.Time { return testNow },
		isTerminal: func(any) bool { return tty },
		open: func(io.Writer) (liveTerminal, error) {
			return liveTerminal{size: func() (int, int) { return 80, 24 }, restore: func() error { return nil }}, nil
		},
		size: func(io.Writer) (int, int) { return 80, 24 },
		watch: func(ctx context.Context) (context.Context, func()) {
			c, cancel := context.WithCancel(ctx)
			cancelWatch = cancel
			if f.hung != nil {
				go func() {
					select {
					case <-f.hung:
						cancel()
					case <-c.Done():
					}
				}()
			}
			return c, cancel
		},
		next: func(context.Context) bool {
			calls++
			if calls >= frames {
				cancelWatch()
				return false
			}
			return true
		},
		machineWait: topMachineWait,
	}
}

// readFrame reads one frame of a fake, as the once command does.
func readFrame(t *testing.T, api topAPI) topFrame {
	t.Helper()
	ctx := context.Background()
	r := newTopReader(ctx, api, func() time.Time { return testNow }, pollCallTimeout)
	r.awaitMachine(ctx, topMachineWait)
	f, err := r.read(ctx)
	if err != nil {
		t.Fatalf("read the frame: %v", err)
	}
	return f
}

// assertNoControlCodes fails when the text holds an escape character.
func assertNoControlCodes(t *testing.T, text string) {
	t.Helper()
	if strings.Contains(text, "\x1b") {
		t.Errorf("output holds a control code:\n%q", text)
	}
}

func TestTopOnce(t *testing.T) {
	f := newTopCmdFake()
	cases := []struct {
		name string
		tty  bool
		args []string
	}{
		{name: "--once on a terminal", tty: true, args: []string{"--once"}},
		{name: "a pipe without a flag", tty: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runCmd(t, newTopCmd(topDepsFor(f, tc.tty, 1)), tc.args...)
			got.wantCode(t, ExitOK)
			assertNoControlCodes(t, got.stdout)
			lines := strings.Split(strings.TrimRight(got.stdout, "\n"), "\n")
			if lines[0] != "At 12:00:00" {
				t.Errorf("head = %q, want %q", lines[0], "At 12:00:00")
			}
			for _, want := range []string{"MEMORY", "MODEL", modelNames["demo-mirepoix-9b"], "ready", "yes", "The CPU and the GPU share one memory."} {
				if !strings.Contains(got.stdout, want) {
					t.Errorf("frame lacks %q:\n%s", want, got.stdout)
				}
			}
		})
	}
}

// newTopCmdFake is a fake with one ready model that is pinned.
func newTopCmdFake() *fakeTop {
	f := newFakeTop(fleetStep{insts: []apitypes.Instance{readyTop()}})
	f.policy = apitypes.FleetPolicy{Pinned: []string{"demo-mirepoix-9b"}}
	return f
}

func TestTopNumbersAreTheOnesOfTheRoutes(t *testing.T) {
	f := newTopCmdFake()
	got := runCmd(t, newTopCmd(topDepsFor(f, false, 1)), "--once", "--json")
	got.wantCode(t, ExitOK)
	var doc topDoc
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("the output is not a frame: %v\n%s", err, got.stdout)
	}
	const gib = int64(1 << 30)
	gpu, ram := doc.Memory.GPU, doc.Memory.RAM
	if gpu.UsedBytes == nil || *gpu.UsedBytes != 3*gib || gpu.TotalBytes == nil || *gpu.TotalBytes != 8*gib ||
		gpu.FreeBytes == nil || *gpu.FreeBytes != 5*gib {
		t.Errorf("gpu = %+v, want used 3 GiB, free 5 GiB, total 8 GiB", gpu)
	}
	if ram.FreeBytes == nil || *ram.FreeBytes != 5*gib || ram.UsedBytes == nil || *ram.UsedBytes != 11*gib {
		t.Errorf("ram = %+v, want free 5 GiB and used 11 GiB (total less available)", ram)
	}
	if doc.Memory.Shared == nil || !*doc.Memory.Shared {
		t.Errorf("shared = %v, want true", doc.Memory.Shared)
	}
	if len(doc.Models) != 1 || doc.Models[0].Instance != "i-ready" || doc.Models[0].State != "ready" ||
		doc.Models[0].InFlight != 2 || doc.Models[0].Pinned == nil || !*doc.Models[0].Pinned {
		t.Errorf("models = %+v", doc.Models)
	}
}

func TestTopFitsEightyColumns(t *testing.T) {
	ready := readyTop()
	ready.ModelName = "Mirepoix Nine Billion Parameter Extended Name"
	ready.Recipe = "a-very-long-recipe-name-for-the-table"
	f := newFakeTop(fleetStep{insts: []apitypes.Instance{ready}})
	f.policy = apitypes.FleetPolicy{Pinned: []string{"demo-mirepoix-9b"}}
	frame := readFrame(t, f)
	for _, columns := range []int{80, 60, 40, 20} {
		for _, line := range frame.lines(columns-1, topHead(frame.at, "")) {
			// Below the width of the table, the screen cuts each line, as draw does.
			if columns == 20 {
				line = cutCells(line, columns-1)
			}
			if n := textCells(line); n > columns-1 {
				t.Errorf("%d columns: line %q is %d columns wide", columns, line, n)
			}
		}
	}
	loadingLong := fleetInst("i-load", "demo-mirepoix-9b", apitypes.InstanceLoading)
	loadingLong.ModelName = "Mirepoix Nine Billion Parameter Extended Name"
	loadingLong.Recipe = "a-very-long-recipe-name-for-the-table"
	loadingLong.Progress = progressOf(0.42)
	g := newFakeTop(fleetStep{insts: []apitypes.Instance{loadingLong}})
	g.policy = apitypes.FleetPolicy{Pinned: []string{"demo-mirepoix-9b"}}
	longLines := readFrame(t, g).lines(79, topHead(frame.at, ""))
	for _, line := range longLines {
		if n := textCells(line); n > 79 {
			t.Errorf("loading row: line %q is %d columns wide", line, n)
		}
	}
	if !strings.Contains(strings.Join(longLines, "\n"), "PINNED") {
		t.Errorf("loading row at 80 columns drops PINNED:\n%s", strings.Join(longLines, "\n"))
	}
	head := strings.Join(frame.lines(79, topHead(frame.at, "")), "\n")
	for _, h := range []string{"PINNED", "RECIPE", "LAST SPEED", "IN FLIGHT", "TOTAL", "FREE"} {
		if !strings.Contains(head, h) {
			t.Errorf("at 80 columns, the frame lacks %s:\n%s", h, head)
		}
	}
}

func TestTopJSONLines(t *testing.T) {
	t.Run("a terminal gives one line for each frame", func(t *testing.T) {
		f := newTopCmdFake()
		got := runCmd(t, newTopCmd(topDepsFor(f, true, 3)), "--json")
		got.wantCode(t, exitInterrupted)
		lines := strings.Split(strings.TrimRight(got.stdout, "\n"), "\n")
		if len(lines) != 3 {
			t.Fatalf("lines = %d, want 3:\n%s", len(lines), got.stdout)
		}
		for _, line := range lines {
			assertNoControlCodes(t, line)
			var doc topDoc
			if err := json.Unmarshal([]byte(line), &doc); err != nil {
				t.Errorf("line is not JSON: %v", err)
			}
		}
	})
	t.Run("a pipe gives one line for each frame", func(t *testing.T) {
		f := newTopCmdFake()
		got := runCmd(t, newTopCmd(topDepsFor(f, false, 3)), "--json")
		got.wantCode(t, exitInterrupted)
		if n := len(strings.Split(strings.TrimRight(got.stdout, "\n"), "\n")); n != 3 {
			t.Errorf("lines = %d, want 3", n)
		}
	})
	t.Run("--once gives one line", func(t *testing.T) {
		for _, tty := range []bool{true, false} {
			got := runCmd(t, newTopCmd(topDepsFor(newTopCmdFake(), tty, 3)), "--once", "--json")
			got.wantCode(t, ExitOK)
			if n := len(strings.Split(strings.TrimRight(got.stdout, "\n"), "\n")); n != 1 {
				t.Errorf("tty=%v: lines = %d, want 1", tty, n)
			}
		}
	})
	t.Run("a write that fails ends the loop", func(t *testing.T) {
		deps := topDepsFor(newTopCmdFake(), false, 10)
		calls := 0
		next := deps.next
		deps.next = func(ctx context.Context) bool {
			calls++
			return next(ctx)
		}
		err := runTop(context.Background(), deps, false, true, failingWriter{}, io.Discard)
		if !errors.Is(err, errWrite) {
			t.Fatalf("error = %v, want the write error", err)
		}
		if calls > 1 {
			t.Errorf("the loop went on %d times after a failed write", calls)
		}
	})
}

// errWrite is the error of a writer that refuses every write.
var errWrite = errors.New("the reader went away")

// failingWriter refuses every write.
type failingWriter struct{}

// Write returns errWrite.
func (failingWriter) Write([]byte) (int, error) { return 0, errWrite }

func TestTopWords(t *testing.T) {
	t.Run("a discrete GPU has its own memory", func(t *testing.T) {
		f := newTopCmdFake()
		f.profile.MemoryKind = apitypes.MachineMemoryDiscrete
		frame := readFrame(t, f)
		text := strings.Join(frame.lines(0, "At"), "\n")
		if strings.Contains(text, "share one memory") {
			t.Errorf("a discrete machine says that the memory is shared:\n%s", text)
		}
		if frame.doc.Memory.Shared == nil || *frame.doc.Memory.Shared {
			t.Errorf("shared = %v, want false", frame.doc.Memory.Shared)
		}
	})
	t.Run("an unknown memory kind says nothing", func(t *testing.T) {
		f := newTopCmdFake()
		f.profile.MemoryKind = ""
		frame := readFrame(t, f)
		if frame.doc.Memory.Shared != nil {
			t.Errorf("shared = %v, want nil", *frame.doc.Memory.Shared)
		}
	})
	t.Run("a Linux sample has the Linux words", func(t *testing.T) {
		f := newTopCmdFake()
		f.vitals.Sample.Memory.System = apitypes.MemorySystemLinux
		text := strings.Join(readFrame(t, f).lines(0, "At"), "\n")
		if !strings.Contains(text, "GPU memory ") || strings.Contains(text, "GPU memory share") || !strings.Contains(text, "\nRAM ") {
			t.Errorf("the Linux words are missing:\n%s", text)
		}
	})
	t.Run("a null sample says so", func(t *testing.T) {
		f := newTopCmdFake()
		f.vitals.Sample = nil
		frame := readFrame(t, f)
		if !strings.Contains(strings.Join(frame.lines(0, "At"), "\n"), "Spork has no memory reading yet.") {
			t.Error("the frame lacks the words of a null sample")
		}
		if frame.doc.Memory.SampledAt != nil || frame.doc.Memory.GPU.UsedBytes != nil {
			t.Errorf("memory = %+v, want nulls", frame.doc.Memory)
		}
	})
	t.Run("an old sample is named", func(t *testing.T) {
		f := newTopCmdFake()
		f.vitals.Sample = topSample(testNow.Add(-30 * time.Second))
		text := strings.Join(readFrame(t, f).lines(0, "At"), "\n")
		if !strings.Contains(text, "The memory numbers are 30 seconds old.") {
			t.Errorf("the frame lacks the age:\n%s", text)
		}
	})
	t.Run("a missing number is a dash and never zero", func(t *testing.T) {
		f := newTopCmdFake()
		f.vitals.Sample.GPU.MemoryTotalBytes = nil
		frame := readFrame(t, f)
		if frame.doc.Memory.GPU.UsedBytes != nil || frame.doc.Memory.GPU.FreeBytes != nil {
			t.Errorf("gpu = %+v, want nulls without a total", frame.doc.Memory.GPU)
		}
		text := strings.Join(frame.lines(0, "At"), "\n")
		if !strings.Contains(text, "GPU memory share  -") {
			t.Errorf("the GPU row lacks dashes:\n%s", text)
		}
	})
}

func TestTopModels(t *testing.T) {
	t.Run("no model", func(t *testing.T) {
		f := newFakeTop(fleetStep{insts: nil})
		text := strings.Join(readFrame(t, f).lines(0, "At"), "\n")
		if !strings.Contains(text, "No model is loaded. Load one with spork load MODEL.") || strings.Contains(text, "STATE") {
			t.Errorf("the frame of no model:\n%s", text)
		}
	})
	t.Run("a load in progress shows its percent", func(t *testing.T) {
		loading := fleetInst("i-load", "demo-garnish-2b-vision", apitypes.InstanceLoading)
		loading.Progress = progressOf(0.42)
		f := newFakeTop(fleetStep{insts: []apitypes.Instance{loading}})
		if text := strings.Join(readFrame(t, f).lines(0, "At"), "\n"); !strings.Contains(text, "loading 42%") {
			t.Errorf("the frame lacks the progress:\n%s", text)
		}
	})
	t.Run("a queued swap shows both rows and the line", func(t *testing.T) {
		old := readyTop()
		old.ID = "i-old"
		old.InFlight = 2
		queued := fleetInst("i-new", "demo-brioche-27b", apitypes.InstanceQueued)
		queued.Replaces = &apitypes.InstanceReplaces{Instance: "i-old", Model: old.Model, ModelName: old.ModelName,
			Unload: apitypes.ReplaceUnloadNotStarted}
		f := newFakeTop(fleetStep{insts: []apitypes.Instance{queued, old}})
		text := strings.Join(readFrame(t, f).lines(0, "At"), "\n")
		if !strings.Contains(text, "Waiting for 2 replies of "+modelNames["demo-mirepoix-9b"]+" to end") {
			t.Errorf("the frame lacks the queued line:\n%s", text)
		}
		if n := strings.Count(text, "ready"); n != 1 || !strings.Contains(text, "queued") {
			t.Errorf("rows are wrong:\n%s", text)
		}
	})
	t.Run("a failed load shows its code", func(t *testing.T) {
		failed := failedInst("i-failed", "demo-brioche-27b", &apitypes.InstanceFailure{Code: apitypes.FailureEngineExited})
		f := newFakeTop(fleetStep{insts: []apitypes.Instance{failed}})
		if text := strings.Join(readFrame(t, f).lines(0, "At"), "\n"); !strings.Contains(text, "failed (engine_exited)") {
			t.Errorf("the frame lacks the failure code:\n%s", text)
		}
	})
	t.Run("an unreadable policy shows a question mark and null", func(t *testing.T) {
		f := newTopCmdFake()
		f.policyErr = errors.New("the policy is not there")
		frame := readFrame(t, f)
		if frame.doc.Models[0].Pinned != nil {
			t.Errorf("pinned = %v, want null", *frame.doc.Models[0].Pinned)
		}
		if text := strings.Join(frame.lines(0, "At"), "\n"); !strings.Contains(text, "?") {
			t.Errorf("the frame lacks the question mark:\n%s", text)
		}
	})
}

func TestTopSpeed(t *testing.T) {
	ready := testNow.Add(-time.Minute)
	reply := func(at time.Time, total float64, speed float64) apitypes.UsageRequest {
		s := speed
		return apitypes.UsageRequest{At: at, Model: "mirepoix-9b", TotalSeconds: total, DecodeTokensPerSecond: &s}
	}
	// noSpeed is a streamed reply that has no speed, such as one whose first token is a tool call.
	noSpeed := func(at time.Time) apitypes.UsageRequest {
		first := 0.4
		return apitypes.UsageRequest{At: at, Model: "mirepoix-9b", TotalSeconds: 2, FirstTokenSeconds: &first}
	}
	cases := []struct {
		name  string
		reqs  []apitypes.UsageRequest
		want  *float64
		speed string
	}{
		{name: "the newest streamed reply", reqs: []apitypes.UsageRequest{
			reply(testNow.Add(-20*time.Second), 2, 43), reply(testNow.Add(-50*time.Second), 2, 10)}, speed: "43"},
		{name: "a request that began before the model was ready", reqs: []apitypes.UsageRequest{
			reply(ready.Add(-5*time.Second), 30, 12.5)}, speed: "12.5"},
		{name: "a reply of an earlier load", reqs: []apitypes.UsageRequest{
			reply(ready.Add(-100*time.Second), 10, 99)}, speed: "none"},
		{name: "a newer reply without a speed is skipped", reqs: []apitypes.UsageRequest{
			noSpeed(testNow.Add(-5 * time.Second)), reply(testNow.Add(-50*time.Second), 2, 41.3)}, speed: "41.3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newTopCmdFake()
			f.usage = apitypes.UsageRequestsResponse{Requests: tc.reqs}
			frame := readFrame(t, f)
			got := frame.doc.Models[0].LastSpeed
			if tc.speed == "none" {
				if got != nil {
					t.Errorf("speed = %v, want none", *got)
				}
				return
			}
			if got == nil || *got != mustFloat(t, tc.speed) {
				t.Errorf("speed = %v, want %s", got, tc.speed)
			}
		})
	}
	t.Run("the log is read once for two frames with the same last use", func(t *testing.T) {
		f := newTopCmdFake()
		f.usage = apitypes.UsageRequestsResponse{Requests: []apitypes.UsageRequest{reply(testNow.Add(-20*time.Second), 2, 43)}}
		r := newTopReader(context.Background(), f, func() time.Time { return testNow }, pollCallTimeout)
		for range 2 {
			if _, err := r.read(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		if f.usageCalls != 1 {
			t.Errorf("the log was read %d times, want 1", f.usageCalls)
		}
	})
}

// mustFloat parses a small decimal of a test.
func mustFloat(t *testing.T, s string) float64 {
	t.Helper()
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return v
}

func TestTopWhenSporkStops(t *testing.T) {
	t.Run("a stop during the view", func(t *testing.T) {
		f := newFakeTop(fleetStep{insts: []apitypes.Instance{readyTop()}}, fleetStep{err: client.ErrNotRunning})
		got := runCmd(t, newTopCmd(topDepsFor(f, true, 5)))
		got.wantCode(t, exitNotRunning)
		want := "Spork stopped. Start it with spork start, then run this command again. [not_running]"
		if !strings.Contains(got.stderr, want) {
			t.Errorf("stderr = %q, want %q", got.stderr, want)
		}
		if !strings.HasSuffix(got.stdout, liveEnd) {
			t.Errorf("the terminal is not given back before the message: %q", got.stdout[max(len(got.stdout)-40, 0):])
		}
	})
	t.Run("a stop before the first frame", func(t *testing.T) {
		f := newFakeTop(fleetStep{err: client.ErrNotRunning})
		got := runCmd(t, newTopCmd(topDepsFor(f, true, 5)))
		got.wantCode(t, exitNotRunning)
		if !strings.Contains(got.stderr, "Spork is not running.") {
			t.Errorf("stderr = %q", got.stderr)
		}
		if got.stdout != "" {
			t.Errorf("stdout = %q, want nothing", got.stdout)
		}
	})
}

func TestTopWhenSporkIsBusy(t *testing.T) {
	t.Run("a busy read keeps the frame", func(t *testing.T) {
		f := newFakeTop(fleetStep{insts: []apitypes.Instance{readyTop()}},
			fleetStep{err: client.ErrNoAnswer}, fleetStep{insts: []apitypes.Instance{readyTop()}})
		got := runCmd(t, newTopCmd(topDepsFor(f, true, 3)))
		got.wantCode(t, exitInterrupted)
		if !strings.Contains(got.stdout, "Spork is busy. Still waiting.") {
			t.Errorf("the busy words are missing:\n%q", got.stdout)
		}
		if !strings.Contains(got.stdout, "Press Ctrl+C to stop.") {
			t.Errorf("the view did not go on after the busy read:\n%q", got.stdout)
		}
	})
	t.Run("a busy first read exits with 4", func(t *testing.T) {
		f := newFakeTop(fleetStep{err: client.ErrNoAnswer})
		got := runCmd(t, newTopCmd(topDepsFor(f, true, 3)))
		got.wantCode(t, exitNoAnswer)
	})
}

func TestTopBrokenConnection(t *testing.T) {
	broken := errors.New("connection reset")
	t.Run("one unknown error is passed over", func(t *testing.T) {
		f := newFakeTop(fleetStep{insts: []apitypes.Instance{readyTop()}}, fleetStep{err: broken},
			fleetStep{insts: []apitypes.Instance{readyTop()}})
		got := runCmd(t, newTopCmd(topDepsFor(f, true, 3)))
		got.wantCode(t, exitInterrupted)
	})
	t.Run("three in a row end the view", func(t *testing.T) {
		f := newFakeTop(fleetStep{insts: []apitypes.Instance{readyTop()}}, fleetStep{err: broken})
		got := runCmd(t, newTopCmd(topDepsFor(f, true, 9)))
		got.wantCode(t, ExitError)
		if !strings.Contains(got.stderr, "connection reset") {
			t.Errorf("stderr = %q", got.stderr)
		}
	})
}

func TestTopCtrlC(t *testing.T) {
	t.Run("a Ctrl+C ends the view with 130 and no text", func(t *testing.T) {
		f := newTopCmdFake()
		got := runCmd(t, newTopCmd(topDepsFor(f, true, 2)))
		got.wantCode(t, exitInterrupted)
		if got.stderr != "" {
			t.Errorf("stderr = %q, want nothing", got.stderr)
		}
		if !strings.HasSuffix(got.stdout, liveEnd) {
			t.Errorf("liveEnd is not the last bytes: %q", got.stdout[max(len(got.stdout)-40, 0):])
		}
	})
	t.Run("a read that hangs ends with the Ctrl+C", func(t *testing.T) {
		f := newTopCmdFake()
		f.hung = make(chan struct{})
		f.hungFrom = 1
		got := runCmd(t, newTopCmd(topDepsFor(f, true, 9)))
		got.wantCode(t, exitInterrupted)
		if got.stderr != "" || !strings.HasSuffix(got.stdout, liveEnd) {
			t.Errorf("stderr = %q, stdout ends %q", got.stderr, got.stdout[max(len(got.stdout)-40, 0):])
		}
	})
}

func TestTopTerminalWithoutControlCodes(t *testing.T) {
	deps := topDepsFor(newTopCmdFake(), true, 3)
	deps.open = func(io.Writer) (liveTerminal, error) { return liveTerminal{}, errNoLive }
	got := runCmd(t, newTopCmd(deps))
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stderr, "This terminal cannot redraw a screen, so spork top printed one frame.") {
		t.Errorf("stderr = %q", got.stderr)
	}
	assertNoControlCodes(t, got.stdout)
	if !strings.HasPrefix(got.stdout, "At 12:00:00\n") {
		t.Errorf("stdout = %q, want one frame", got.stdout)
	}
}

func TestTopPrintsNoPrivateText(t *testing.T) {
	const sentinel = "sentinel-top-609"
	loading := fleetInst("i-load", "demo-garnish-2b-vision", apitypes.InstanceLoading)
	loading.Progress = progressOf(0.4)
	loading.Detail = sentinel
	loading.CommandLine = sentinel
	loading.Settings = map[string]any{sentinel: sentinel}
	loading.EngineFault = &apitypes.InstanceEngineFault{Message: sentinel}
	loading.Port = 60609
	loading.PID = 60610
	ready := readyTop()
	ready.Failure = &apitypes.InstanceFailure{Code: apitypes.FailureEngineExited, Message: sentinel,
		LogTail: []string{sentinel}}
	// A starting model with a ready time: the view reads its Detail through heldReason.
	starting := fleetInst("i-start", "demo-brioche-27b", apitypes.InstanceStarting)
	when := testNow.Add(-time.Second)
	starting.ReadyAt = &when
	starting.Detail = sentinel
	f := newFakeTop(fleetStep{insts: []apitypes.Instance{loading, starting, ready}})
	f.usage = apitypes.UsageRequestsResponse{Requests: []apitypes.UsageRequest{
		{At: testNow.Add(-20 * time.Second), Model: "mirepoix-9b", TotalSeconds: 2, KeyName: sentinel},
	}}
	for _, args := range [][]string{{"--once"}, {"--once", "--json"}} {
		got := runCmd(t, newTopCmd(topDepsFor(f, false, 1)), args...)
		got.wantCode(t, ExitOK)
		for _, private := range []string{sentinel, "60609", "60610"} {
			if strings.Contains(got.stdout, private) {
				t.Errorf("%v: the output holds the private text %q:\n%s", args, private, got.stdout)
			}
		}
		if len(args) == 1 && !strings.Contains(got.stdout, "is not ready yet. See spork ps.") {
			t.Errorf("the frame does not reach the line of a model that is not ready:\n%s", got.stdout)
		}
	}
}

func TestTopEscapesNames(t *testing.T) {
	ready := readyTop()
	ready.ModelName = "Evil\x1b[2J"
	ready.Recipe = "rec\u202e"
	f := newFakeTop(fleetStep{insts: []apitypes.Instance{ready}})
	text := runCmd(t, newTopCmd(topDepsFor(f, false, 1)), "--once")
	text.wantCode(t, ExitOK)
	assertNoControlCodes(t, text.stdout)
	if strings.Contains(text.stdout, "\u202e") {
		t.Errorf("the text holds a bidirectional control: %q", text.stdout)
	}
	js := runCmd(t, newTopCmd(topDepsFor(f, false, 1)), "--once", "--json")
	js.wantCode(t, ExitOK)
	if strings.Contains(js.stdout, "\x1b") || strings.Contains(js.stdout, "\u202e") {
		t.Errorf("the JSON holds a raw control: %q", js.stdout)
	}
}

func TestTopOnceCutsLinesToTheWindow(t *testing.T) {
	const name = "Mirepoix Nine Billion Parameter Extended Name For The Table Long"
	old := readyTop()
	old.ID = "i-old"
	old.ModelName = name
	queued := fleetInst("i-new", "demo-brioche-27b", apitypes.InstanceQueued)
	queued.Replaces = &apitypes.InstanceReplaces{Instance: "i-old", Model: old.Model, ModelName: name,
		Unload: apitypes.ReplaceUnloadNotStarted}
	f := newFakeTop(fleetStep{insts: []apitypes.Instance{queued, old}})
	got := runCmd(t, newTopCmd(topDepsFor(f, true, 1)), "--once")
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stdout, "Waiting for 2 replies of") {
		t.Fatalf("the queued line is missing:\n%s", got.stdout)
	}
	for _, line := range strings.Split(strings.TrimRight(got.stdout, "\n"), "\n") {
		if n := textCells(line); n > 80 {
			t.Errorf("line %q is %d cells on an 80-column terminal", line, n)
		}
	}
}

func TestTopCtrlCInTheFallback(t *testing.T) {
	f := newTopCmdFake()
	f.hung = make(chan struct{})
	f.hungFrom = 0
	deps := topDepsFor(f, true, 3)
	deps.open = func(io.Writer) (liveTerminal, error) { return liveTerminal{}, errNoLive }
	got := runCmd(t, newTopCmd(deps))
	got.wantCode(t, exitInterrupted)
	if got.stdout != "" || got.stderr != "" {
		t.Errorf("stdout = %q, stderr = %q; want no text", got.stdout, got.stderr)
	}
}

func TestTopTakesNoArgument(t *testing.T) {
	got := runCmd(t, newTopCmd(topDepsFor(newTopCmdFake(), false, 1)), "extra")
	got.wantCode(t, ExitUsage)
}

func TestTopAgainstDemoDaemon(t *testing.T) {
	d := startTestDaemon(t)
	setModelOptions(t, d, "demo-mirepoix-9b", map[string]any{"load-time": 0.2})
	loadDeps := fastDeps()
	loadDeps.layout = func() (config.Layout, error) { return d.layout, nil }
	runCmd(t, newLoadCmd(loadDeps), "demo-mirepoix-9b", "--pin").wantCode(t, ExitOK)

	topD := defaultTopDeps()
	topD.layout = func() (config.Layout, error) { return d.layout, nil }
	got := runCmd(t, newTopCmd(topD), "--once", "--json")
	got.wantCode(t, ExitOK)
	var doc topDoc
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("the output is not a frame: %v\n%s", err, got.stdout)
	}
	if len(doc.Models) != 1 || doc.Models[0].State != "ready" || doc.Models[0].Pinned == nil || !*doc.Models[0].Pinned {
		t.Fatalf("models = %+v, want one ready pinned model", doc.Models)
	}

	ps := runCmd(t, newPsCmd(loadDeps), "--json")
	ps.wantCode(t, ExitOK)
	var list struct {
		Instances []psEntry `json:"instances"`
	}
	if err := json.Unmarshal([]byte(ps.stdout), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Instances) != 1 || list.Instances[0].Instance != doc.Models[0].Instance {
		t.Errorf("ps instance = %+v, top instance = %s", list.Instances, doc.Models[0].Instance)
	}
}
