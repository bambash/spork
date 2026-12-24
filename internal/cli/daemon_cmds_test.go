package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/version"
	"github.com/bambash/spork/internal/winsys"
)

const (
	// daemonEnv makes TestDaemonProcess run the spork command line as a
	// detached daemon.
	daemonEnv = "SPORK_CLI_TEST_DAEMON"
	daemonRun = "-test.run=^TestDaemonProcess$"
	// daemonLifetime is the time after which a test daemon ends by itself,
	// so it does not stay on the machine when a test run is cut off.
	daemonLifetime = 2 * time.Minute
	// testToken is an admin token of the right form for the stubs.
	testToken = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFG"
)

// TestDaemonProcess is not a test. With daemonEnv set, it is the spork
// command line with the arguments after "--", which "spork start" gives it.
func TestDaemonProcess(t *testing.T) {
	if os.Getenv(daemonEnv) == "" {
		return
	}
	go func() {
		time.Sleep(daemonLifetime)
		os.Exit(3)
	}()
	os.Exit(Main(flag.Args(), os.Stdout, os.Stderr))
}

// daemonHome points SPORK_HOME at a new temporary home and returns its
// layout.
func daemonHome(t *testing.T) config.Layout {
	t.Helper()
	return config.Layout{Home: configHome(t)}
}

// runDaemonCmd runs the command line with the daemon commands built on
// deps.
func runDaemonCmd(t *testing.T, deps *daemonDeps, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	root := NewRoot(&out, &errOut)
	names := []string{"start", "stop", "restart", "status", "open", "version"}
	for _, c := range root.Commands() {
		if slices.Contains(names, c.Name()) {
			root.RemoveCommand(c)
		}
	}
	root.AddCommand(newStartCmd(deps), newStopCmd(deps), newRestartCmd(deps), newStatusCmd(deps), newOpenCmd(deps),
		newVersionCmd(deps))
	root.SetArgs(args)
	code = exitCodeOf(root.Execute(), &errOut)
	return code, out.String(), errOut.String()
}

// detachedDeps returns the real dependencies, with this test binary as the
// daemon, on ports that the system chooses. Every daemon that they start is
// ended when the test ends, also when it fails.
func detachedDeps(t *testing.T) *daemonDeps {
	t.Helper()
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("proc starts processes on Windows and Linux only")
	}
	deps := defaultDaemonDeps()
	deps.serveCommand = func() (string, []string, error) {
		return testBinary(t), []string{daemonRun, "--"}, nil
	}
	deps.serveFlags = []string{"--control-port=0", "--gateway-port=0"}
	deps.environ = func() []string { return append(os.Environ(), daemonEnv+"=1") }
	manager := proc.New(nil)
	var mu sync.Mutex
	var started []proc.Identity
	deps.startProcess = func(ctx context.Context, spec proc.Spec) (proc.Identity, error) {
		id, err := manager.Start(ctx, spec)
		if err == nil {
			mu.Lock()
			started = append(started, id)
			mu.Unlock()
		}
		return id, err
	}
	deps.waitProcess = func(ctx context.Context, id proc.Identity) { _, _, _ = manager.Wait(ctx, id) }
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, id := range started {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if manager.Alive(id) {
				if err := manager.Stop(ctx, id, proc.StopOptions{}); err != nil {
					t.Errorf("end the test daemon %d: %v", id.PID, err)
				}
			}
			cancel()
		}
	})
	return deps
}

func readRunFile(t *testing.T, layout config.Layout) client.RunInfo {
	t.Helper()
	info, err := client.ReadRunInfo(layout)
	if err != nil {
		t.Fatalf("read the run file: %v", err)
	}
	return info
}

func statusJSON(t *testing.T, deps *daemonDeps) (int, map[string]any) {
	t.Helper()
	code, out, errOut := runDaemonCmd(t, deps, "status", "--json")
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("status --json printed %q (stderr %q): %v", out, errOut, err)
	}
	return code, got
}

func TestStartStatusRestartStop(t *testing.T) {
	layout := daemonHome(t)
	deps := detachedDeps(t)

	if code, out, _ := runDaemonCmd(t, deps, "status"); code != exitNotRunning || !strings.Contains(out, "Spork is not running.") {
		t.Errorf("status before the start: code %d, output %q", code, out)
	}

	code, out, errOut := runDaemonCmd(t, deps, "start")
	if code != ExitOK {
		t.Fatalf("start: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	first := readRunFile(t, layout)
	if !strings.Contains(out, "Spork is running at http://"+first.ControlAddr) {
		t.Errorf("start said %q", out)
	}

	code, got := statusJSON(t, deps)
	if code != ExitOK || got["state"] != "running" || got["running"] != true || got["demo"] != false ||
		got["control_addr"] != first.ControlAddr || got["pid"] != float64(first.PID) || got["home"] != layout.Home {
		t.Errorf("status --json: code %d, %v", code, got)
	}

	if code, out, _ := runDaemonCmd(t, deps, "start"); code != ExitOK || !strings.Contains(out, "already running") {
		t.Errorf("a second start: code %d, output %q", code, out)
	}

	code, out, errOut = runDaemonCmd(t, deps, "restart")
	if code != ExitOK {
		t.Fatalf("restart: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	second := readRunFile(t, layout)
	if second.PID == first.PID || !strings.Contains(out, "Spork stopped.") {
		t.Errorf("restart said %q; the daemon has the process ID %d before and %d after", out, first.PID, second.PID)
	}
	if _, got := statusJSON(t, deps); got["demo"] != false {
		t.Errorf("the restart without --demo runs in demo mode: %v", got)
	}

	if code, out, errOut := runDaemonCmd(t, deps, "stop"); code != ExitOK || !strings.Contains(out, "Spork stopped.") {
		t.Fatalf("stop: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if _, err := os.Lstat(layout.DaemonFile()); err == nil {
		t.Error("the run file is still there after the stop")
	}
	if code, _ := statusJSON(t, deps); code != exitNotRunning {
		t.Errorf("status after the stop: code %d, want %d", code, exitNotRunning)
	}
	if code, out, _ := runDaemonCmd(t, deps, "stop"); code != exitNotRunning || !strings.Contains(out, "Spork is not running.") {
		t.Errorf("a second stop: code %d, output %q", code, out)
	}
}

func TestAStartAfterAHardStopReplacesTheRunFile(t *testing.T) {
	layout := daemonHome(t)
	deps := detachedDeps(t)
	if code, out, errOut := runDaemonCmd(t, deps, "start"); code != ExitOK {
		t.Fatalf("start: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	first := readRunFile(t, layout)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := proc.New(nil).Stop(ctx, proc.Identity{PID: first.PID, Created: first.Created}, proc.StopOptions{}); err != nil {
		t.Fatalf("end the daemon by force: %v", err)
	}
	if readRunFile(t, layout) != first {
		t.Fatal("the run file changed after the hard stop")
	}
	if code, out, _ := runDaemonCmd(t, deps, "status"); code != exitNotRunning {
		t.Errorf("status after the hard stop: code %d, output %q", code, out)
	}

	if code, out, errOut := runDaemonCmd(t, deps, "start"); code != ExitOK {
		t.Fatalf("start after the hard stop: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	second := readRunFile(t, layout)
	if second.PID == first.PID {
		t.Errorf("the run file still names the process %d", first.PID)
	}
	logText, err := os.ReadFile(filepath.Join(layout.LogsDir(), "daemon.log"))
	if err != nil || !strings.Contains(string(logText), "did not stop cleanly") {
		t.Errorf("the daemon log does not say that the run file was stale (%v)", err)
	}
	if code, _, errOut := runDaemonCmd(t, deps, "stop"); code != ExitOK {
		t.Errorf("stop: code %d, stderr %q", code, errOut)
	}
}

// impostor is a program on the port of a stale run file that says that it is
// Spork. It records every Authorization header that it gets.
type impostor struct {
	server *httptest.Server
	mu     sync.Mutex
	auth   []string
}

func newImpostor(t *testing.T) *impostor {
	t.Helper()
	im := &impostor{}
	im.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		im.mu.Lock()
		im.auth = append(im.auth, r.Header.Get("Authorization"))
		im.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"app":"spork","proof":"AAAA","login_url":"http://evil.example/#code=x"}`))
	}))
	t.Cleanup(im.server.Close)
	return im
}

func (im *impostor) sawToken() bool {
	im.mu.Lock()
	defer im.mu.Unlock()
	for _, a := range im.auth {
		if strings.Contains(a, testToken) {
			return true
		}
	}
	return false
}

// writeStaleRun leaves a run file for addr and an admin token in the home,
// as a daemon that was stopped by force does.
func writeStaleRun(t *testing.T, layout config.Layout, addr string) {
	t.Helper()
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.AdminTokenFile(), []byte(testToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	info := client.RunInfo{PID: 4242, Created: 99, StartedAt: time.Now().Add(-time.Hour).UTC(), ControlAddr: addr, Version: "0.0.1"}
	if err := client.WriteRunInfo(layout, info); err != nil {
		t.Fatal(err)
	}
}

func TestAnotherProgramOnThePortOfAStaleRunFile(t *testing.T) {
	layout := daemonHome(t)
	im := newImpostor(t)
	addr := strings.TrimPrefix(im.server.URL, "http://")
	writeStaleRun(t, layout, addr)

	deps := defaultDaemonDeps()
	var opened []string
	deps.openBrowser = func(_ context.Context, address string) error {
		opened = append(opened, address)
		return nil
	}
	deps.startProcess = func(context.Context, proc.Spec) (proc.Identity, error) {
		return proc.Identity{}, errors.New("no start in this test")
	}

	code, out, _ := runDaemonCmd(t, deps, "status")
	if code != exitNotRunning || !strings.Contains(out, "Spork is not running.") || !strings.Contains(out, "Another program answers at "+addr) {
		t.Errorf("status: code %d, output %q", code, out)
	}
	if code, got := statusJSON(t, deps); code != exitNotRunning || got["state"] != "stopped" || got["running"] != false {
		t.Errorf("status --json: code %d, %v", code, got)
	}
	code, out, _ = runDaemonCmd(t, deps, "stop")
	if code != exitNotRunning || !strings.Contains(out, "Spork is not running.") || !strings.Contains(out, "Another program") {
		t.Errorf("stop: code %d, output %q", code, out)
	}
	code, out, errOut := runDaemonCmd(t, deps, "open")
	if code != ExitError || !strings.Contains(out, "Another program") || !strings.Contains(errOut, "no start in this test") {
		t.Errorf("open: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if len(opened) != 0 {
		t.Errorf("open opened a browser at %v", opened)
	}
	if im.sawToken() {
		t.Error("the other program got the admin token")
	}
}

// fakeClient is a daemon client whose answers the test sets.
type fakeClient struct {
	metaErr, nonceErr, stopErr error
	meta                       apitypes.Meta
	nonce                      apitypes.NonceResponse
	onStop                     func()
	// fleet is the answer of GET /api/v1/fleet.
	fleet apitypes.FleetResponse
	// onFleet, when set, runs at each GET /api/v1/fleet before the answer.
	onFleet func(f *fakeClient)
	// stopAnswer is the answer of StopDaemon, and stopWaits holds the wait
	// of each call.
	stopAnswer apitypes.DaemonStopAnswer
	stopWaits  []time.Duration
	// stopEngines holds the engines flag of each call of StopDaemon.
	stopEngines []bool
	// calls holds each request of Do as "METHOD path", and "stop" for
	// StopDaemon, in order.
	calls []string
	// notes is the answer of Notifications, and notesErr its error.
	notes    apitypes.NotificationList
	notesErr error
	// notesHang, when set, makes Notifications wait until its context ends.
	notesHang bool
}

func (f *fakeClient) Ping(context.Context) error { return f.metaErr }
func (f *fakeClient) Meta(context.Context) (apitypes.Meta, error) {
	return f.meta, f.metaErr
}

func (f *fakeClient) Nonce(context.Context) (apitypes.NonceResponse, error) {
	return f.nonce, f.nonceErr
}

func (f *fakeClient) StopDaemon(_ context.Context, wait time.Duration, engines bool) (apitypes.DaemonStopAnswer, error) {
	f.calls = append(f.calls, "stop")
	f.stopWaits = append(f.stopWaits, wait)
	f.stopEngines = append(f.stopEngines, engines)
	if f.onStop != nil {
		f.onStop()
	}
	return f.stopAnswer, f.stopErr
}
func (f *fakeClient) Close() {}

// Notifications answers the list that the test sets.
func (f *fakeClient) Notifications(ctx context.Context) (apitypes.NotificationList, error) {
	if f.notesHang {
		<-ctx.Done()
		return apitypes.NotificationList{}, ctx.Err()
	}
	return f.notes, f.notesErr
}

func (f *fakeClient) Do(_ context.Context, method, path string, _, out any) error {
	f.calls = append(f.calls, method+" "+path)
	if res, ok := out.(*apitypes.FleetResponse); ok && method == http.MethodGet && path == "/api/v1/fleet" {
		if f.onFleet != nil {
			f.onFleet(f)
		}
		*res = f.fleet
	}
	return nil
}

// TestStopWithEnginesAsksTheDaemonToUnloadAfterTheWait checks that the
// command line sends no unload of its own: the stop request carries the
// wish, and the daemon unloads after its wait. With a reply in flight, the
// command waits first and no instance is deleted by the command.
func TestStopWithEnginesAsksTheDaemonToUnloadAfterTheWait(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	c := &fakeClient{stopAnswer: apitypes.DaemonStopAnswer{InFlight: 1, WaitSeconds: 120}}
	looks := 0
	c.onFleet = func(f *fakeClient) {
		looks++
		n := max(1-looks, 0)
		if n == 0 {
			_ = os.Remove(layout.DaemonFile())
		}
		f.fleet = apitypes.FleetResponse{Instances: []apitypes.Instance{{ID: "i-readyaaa", State: apitypes.InstanceReady, InFlight: n}}}
	}
	deps := fakeDeps(t, c)

	code, out, errOut := runDaemonCmd(t, deps, "stop", "--engines")
	if code != ExitOK || !strings.Contains(out, "Spork unloads every model when the replies in flight end.") {
		t.Errorf("stop --engines: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if !slices.Equal(c.stopWaits, []time.Duration{2 * time.Minute}) || !slices.Equal(c.stopEngines, []bool{true}) {
		t.Errorf("waits = %v, engines = %v, want [2m0s] and [true]", c.stopWaits, c.stopEngines)
	}
	if len(c.calls) == 0 || c.calls[0] != "stop" {
		t.Errorf("calls = %q, want the stop first", c.calls)
	}
	for _, call := range c.calls {
		if strings.HasPrefix(call, "DELETE") {
			t.Errorf("the command deleted an instance itself: %q", c.calls)
		}
	}

	// Without the flag, the models stay loaded.
	writeStaleRun(t, layout, "127.0.0.1:41234")
	plain := &fakeClient{}
	plain.onStop = func() { _ = os.Remove(layout.DaemonFile()) }
	if code, out, errOut := runDaemonCmd(t, fakeDeps(t, plain), "stop"); code != ExitOK {
		t.Errorf("stop: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if !slices.Equal(plain.calls, []string{"stop"}) || !slices.Equal(plain.stopEngines, []bool{false}) {
		t.Errorf("calls = %q, engines = %v, want only the stop without engines", plain.calls, plain.stopEngines)
	}
}

// TestStopNowWithEnginesUnloadsAtOnce: --now sends no wait, and the daemon
// unloads after the cut, which is at once.
func TestStopNowWithEnginesUnloadsAtOnce(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	c := &fakeClient{stopAnswer: apitypes.DaemonStopAnswer{InFlight: 1}}
	c.onStop = func() { _ = os.Remove(layout.DaemonFile()) }
	code, out, errOut := runDaemonCmd(t, fakeDeps(t, c), "stop", "--engines", "--now")
	if code != ExitOK || !strings.Contains(out, "Spork unloads every model at once.") {
		t.Errorf("stop --engines --now: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if !slices.Equal(c.stopWaits, []time.Duration{0}) || !slices.Equal(c.stopEngines, []bool{true}) {
		t.Errorf("waits = %v, engines = %v, want [0s] and [true]", c.stopWaits, c.stopEngines)
	}
}

func TestStopWaitsForTheRepliesInFlightAndSaysSo(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	writeStopRecord(t, layout, apitypes.DaemonStopRecord{PID: 4242, InFlight: 2, Cut: 0, WaitedMS: 1900})
	c := &fakeClient{stopAnswer: apitypes.DaemonStopAnswer{InFlight: 2, WaitSeconds: 120}}
	looks := 0
	c.onFleet = func(f *fakeClient) {
		looks++
		n := max(2-looks, 0)
		if n == 0 {
			_ = os.Remove(layout.DaemonFile())
		}
		f.fleet = apitypes.FleetResponse{Instances: []apitypes.Instance{{ID: "i-readyaaa", State: apitypes.InstanceReady, InFlight: n}}}
	}
	deps := fakeDeps(t, c)
	code, out, errOut := runDaemonCmd(t, deps, "stop")
	if code != ExitOK {
		t.Fatalf("stop: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, want := range []string{"2 replies in flight.", "waits up to 2m0s", "Waiting for 1 reply.", "Spork waited for the replies in flight to end, and stopped."} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout %q does not hold %q", out, want)
		}
	}
	if !slices.Equal(c.stopWaits, []time.Duration{2 * time.Minute}) {
		t.Errorf("waits = %v, want [2m0s]", c.stopWaits)
	}
}

func TestStopNowCutsTheRepliesAtOnce(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	writeStopRecord(t, layout, apitypes.DaemonStopRecord{PID: 4242, InFlight: 1, Cut: 1, WaitedMS: 0})
	c := &fakeClient{stopAnswer: apitypes.DaemonStopAnswer{InFlight: 1}}
	c.onStop = func() { _ = os.Remove(layout.DaemonFile()) }
	deps := fakeDeps(t, c)
	code, out, errOut := runDaemonCmd(t, deps, "stop", "--now")
	if code != ExitOK {
		t.Fatalf("stop --now: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, want := range []string{"1 reply in flight. Spork stops at once", "Spork stopped and cut 1 reply."} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout %q does not hold %q", out, want)
		}
	}
	if !slices.Equal(c.stopWaits, []time.Duration{0}) {
		t.Errorf("waits = %v, want [0s]", c.stopWaits)
	}
	if !slices.Equal(c.calls, []string{"stop"}) {
		t.Errorf("calls = %q, want only the stop, with no look at the fleet", c.calls)
	}
}

func TestAnInterruptCutsTheWaitAtOnce(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	writeStopRecord(t, layout, apitypes.DaemonStopRecord{PID: 4242, InFlight: 1, Cut: 1, WaitedMS: 500})
	c := &fakeClient{stopAnswer: apitypes.DaemonStopAnswer{InFlight: 1, WaitSeconds: 120}}
	c.fleet = apitypes.FleetResponse{Instances: []apitypes.Instance{{ID: "i-readyaaa", State: apitypes.InstanceReady, InFlight: 1}}}
	c.onStop = func() {
		if len(c.stopWaits) == 2 {
			_ = os.Remove(layout.DaemonFile())
		}
	}
	deps := fakeDeps(t, c)
	closed := make(chan struct{})
	close(closed)
	deps.interrupts = func() (<-chan struct{}, func()) { return closed, func() {} }
	code, out, errOut := runDaemonCmd(t, deps, "stop")
	if code != ExitOK {
		t.Fatalf("stop: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, want := range []string{"Stopping at once.", "Spork stopped and cut 1 reply."} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout %q does not hold %q", out, want)
		}
	}
	if !slices.Equal(c.stopWaits, []time.Duration{2 * time.Minute, 0}) {
		t.Errorf("waits = %v, want [2m0s 0s]", c.stopWaits)
	}
}

// writeStopRecord leaves the stop record of a daemon in the home, as the
// daemon leaves it when its stop ends.
func writeStopRecord(t *testing.T, layout config.Layout, rec apitypes.DaemonStopRecord) {
	t.Helper()
	if err := client.WriteStopRecord(layout, rec); err != nil {
		t.Fatal(err)
	}
}

// TestStopLastLineComesFromTheDaemonsRecord gives each kind of stop a record
// and a polled count that disagree. The last line must follow the record.
// The record of the stopped daemon is PID 4242, the PID of writeStaleRun.
func TestStopLastLineComesFromTheDaemonsRecord(t *testing.T) {
	tests := []struct {
		name   string
		answer apitypes.DaemonStopAnswer
		// polled holds the replies in flight at each look at the fleet. The
		// run file goes at the last look. Nil means no look at all.
		polled []int
		// record is the stop record that the daemon leaves. Nil leaves none.
		record *apitypes.DaemonStopRecord
		// want is the last line of the stop.
		want string
	}{
		{
			name:   "a reply ends inside the wait",
			answer: apitypes.DaemonStopAnswer{InFlight: 1, WaitSeconds: 120},
			polled: []int{1, 1},
			record: &apitypes.DaemonStopRecord{PID: 4242, InFlight: 1, Cut: 0, WaitedMS: 1900},
			want:   "Spork waited for the replies in flight to end, and stopped.",
		},
		{
			name:   "the stop cuts the replies",
			answer: apitypes.DaemonStopAnswer{InFlight: 3, WaitSeconds: 120},
			polled: []int{0},
			record: &apitypes.DaemonStopRecord{PID: 4242, InFlight: 3, Cut: 3, WaitedMS: 120000},
			want:   "Spork stopped and cut 3 replies.",
		},
		{
			// The stop asked with one reply in flight, so the command looks.
			// The record says that nothing was in flight at the stop. The
			// record decides the line, so the last line is the plain one.
			name:   "the record says nothing was in flight",
			answer: apitypes.DaemonStopAnswer{InFlight: 1, WaitSeconds: 120},
			polled: []int{1, 0},
			record: &apitypes.DaemonStopRecord{PID: 4242},
			want:   "Spork stopped.",
		},
		{
			name:   "no record",
			answer: apitypes.DaemonStopAnswer{InFlight: 1, WaitSeconds: 120},
			polled: []int{1, 1},
			want:   "Spork stopped.",
		},
		{
			name:   "a record of another process",
			answer: apitypes.DaemonStopAnswer{InFlight: 1, WaitSeconds: 120},
			polled: []int{0},
			record: &apitypes.DaemonStopRecord{PID: 9999, InFlight: 1, Cut: 1, WaitedMS: 1000},
			want:   "Spork stopped.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			layout := daemonHome(t)
			writeStaleRun(t, layout, "127.0.0.1:41234")
			if tt.record != nil {
				writeStopRecord(t, layout, *tt.record)
			}
			c := &fakeClient{stopAnswer: tt.answer}
			looks := 0
			c.onFleet = func(f *fakeClient) {
				looks++
				f.fleet = apitypes.FleetResponse{Instances: []apitypes.Instance{{
					ID: "i-readyaaa", State: apitypes.InstanceReady, InFlight: tt.polled[min(looks, len(tt.polled))-1],
				}}}
				if looks >= len(tt.polled) {
					_ = os.Remove(layout.DaemonFile())
				}
			}
			c.onStop = func() {
				if len(tt.polled) == 0 {
					_ = os.Remove(layout.DaemonFile())
				}
			}
			code, out, errOut := runDaemonCmd(t, fakeDeps(t, c), "stop")
			if code != ExitOK {
				t.Fatalf("stop: code %d, stdout %q, stderr %q", code, out, errOut)
			}
			lines := strings.Split(strings.TrimSpace(out), "\n")
			if last := lines[len(lines)-1]; last != tt.want {
				t.Errorf("last line = %q, want %q (stdout %q)", last, tt.want, out)
			}
		})
	}
}

func TestTheWaitFlagsAreChecked(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"a negative wait", []string{"stop", "--wait=-1s"}},
		{"a wait above the limit", []string{"stop", "--wait=2h"}},
		{"now and a wait", []string{"stop", "--now", "--wait=1m"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			layout := daemonHome(t)
			writeStaleRun(t, layout, "127.0.0.1:41234")
			c := &fakeClient{}
			code, _, _ := runDaemonCmd(t, fakeDeps(t, c), tt.args...)
			if code == ExitOK {
				t.Errorf("%v: code = %d, want a failure", tt.args, code)
			}
			if len(c.calls) != 0 {
				t.Errorf("calls = %q, want none", c.calls)
			}
		})
	}
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	c := &fakeClient{}
	if code, _, _ := runDaemonCmd(t, fakeDeps(t, c), "stop", "--wait=-1s"); code != ExitUsage {
		t.Errorf("a negative wait: code %d, want ExitUsage", code)
	}
}

// fakeDeps returns dependencies that talk to c, start no process, open no
// browser, and run on a clock that moves only when a command sleeps.
func fakeDeps(t *testing.T, c *fakeClient) *daemonDeps {
	t.Helper()
	now := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	var mu sync.Mutex
	return &daemonDeps{
		newClient: func(layout config.Layout) (daemonClient, error) {
			if _, err := client.ReadRunInfo(layout); err != nil {
				return nil, err
			}
			return c, nil
		},
		serveCommand: func() (string, []string, error) { return filepath.Join(t.TempDir(), "spork"), nil, nil },
		environ:      func() []string { return nil },
		startProcess: func(context.Context, proc.Spec) (proc.Identity, error) {
			t.Error("the command started a process")
			return proc.Identity{}, errors.New("no start")
		},
		waitProcess: func(ctx context.Context, _ proc.Identity) { <-ctx.Done() },
		alive:       func(proc.Identity) bool { return true },
		openBrowser: func(context.Context, string) error {
			t.Error("the command opened a browser")
			return nil
		},
		interrupts: func() (<-chan struct{}, func()) { return nil, func() {} },
		now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
		sleep: func(_ context.Context, d time.Duration) error {
			mu.Lock()
			defer mu.Unlock()
			now = now.Add(d)
			return nil
		},
	}
}

func TestStatusJSONHasAStableShape(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	info := readRunFile(t, layout)
	c := &fakeClient{meta: apitypes.Meta{Version: "9.8.7", Demo: true}, notes: apitypes.NotificationList{Unread: 2}}
	deps := fakeDeps(t, c)
	deps.now = func() time.Time { return info.StartedAt.Add(90 * time.Minute) }

	keys := []string{"certificate_fingerprint", "control_addr", "demo", "detail", "gateway_addr", "home", "network_urls", "newer_url", "newer_version", "pid", "running", "started_at", "state", "unread_notifications", "uptime_seconds", "version"}
	cases := map[string]struct {
		metaErr error
		code    int
		want    map[string]any
	}{
		"running": {nil, ExitOK, map[string]any{
			"running": true, "state": "running", "detail": "", "pid": float64(4242), "control_addr": "127.0.0.1:41234",
			"gateway_addr": "", "version": "9.8.7", "started_at": info.StartedAt.Format(time.RFC3339),
			"uptime_seconds": float64(5400), "demo": true, "home": layout.Home,
			"newer_version": "", "newer_url": "", "unread_notifications": float64(2),
		}},
		"busy": {fmt.Errorf("%w: test", client.ErrNoAnswer), exitNoAnswer, map[string]any{
			"running": true, "state": "busy", "detail": "the Spork daemon is running and does not answer at the moment. " +
				"The machine may be busy, for example with the load of a model. Try again in a moment", "pid": float64(4242),
			"control_addr": "127.0.0.1:41234", "gateway_addr": "", "version": "0.0.1",
			"started_at": info.StartedAt.Format(time.RFC3339), "uptime_seconds": float64(5400), "demo": false, "home": layout.Home, "newer_version": "", "newer_url": "",
			"unread_notifications": nil,
		}},
		"the caller's time ran out": {context.DeadlineExceeded, exitNoAnswer, map[string]any{
			"running": true, "state": "busy", "detail": "the Spork daemon did not answer within 10 seconds, the time limit of this command. Try again",
			"unread_notifications": nil,
		}},
		"stopped": {fmt.Errorf("%w: nothing listens", client.ErrNotRunning), exitNotRunning, map[string]any{
			"running": false, "state": "stopped", "detail": "the Spork daemon is not running: nothing listens", "pid": float64(0),
			"control_addr": "", "gateway_addr": "", "version": "", "started_at": "", "uptime_seconds": float64(0),
			"demo": false, "home": layout.Home, "newer_version": "", "newer_url": "",
			"unread_notifications": nil,
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c.metaErr = tc.metaErr
			code, got := statusJSON(t, deps)
			if code != tc.code {
				t.Errorf("exit code = %d, want %d", code, tc.code)
			}
			var gotKeys []string
			for k := range got {
				gotKeys = append(gotKeys, k)
			}
			slices.Sort(gotKeys)
			if !slices.Equal(gotKeys, keys) {
				t.Errorf("keys = %v, want %v", gotKeys, keys)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Errorf("%s = %#v, want %#v", k, got[k], v)
				}
			}
		})
	}
}

func TestADaemonWithoutAnAnswerIsNeitherStartedNorStopped(t *testing.T) {
	cases := map[string]struct {
		err  error
		want string
	}{
		"the client's own limit":  {fmt.Errorf("%w: test", client.ErrNoAnswer), "does not answer at the moment"},
		"the time of the command": {context.DeadlineExceeded, "the time limit of this command"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			layout := daemonHome(t)
			writeStaleRun(t, layout, "127.0.0.1:41234")
			deps := fakeDeps(t, &fakeClient{metaErr: tc.err})

			if code, out, _ := runDaemonCmd(t, deps, "status"); code != exitNoAnswer || !strings.Contains(out, tc.want) {
				t.Errorf("status: code %d, output %q", code, out)
			}
			if code, out, _ := runDaemonCmd(t, deps, "start"); code != ExitOK || !strings.Contains(out, "already running") {
				t.Errorf("start: code %d, output %q", code, out)
			}
			for _, command := range []string{"stop", "open", "restart"} {
				code, _, errOut := runDaemonCmd(t, deps, command)
				if code != exitNoAnswer || !strings.Contains(errOut, tc.want) {
					t.Errorf("%s: code %d, stderr %q", command, code, errOut)
				}
				if errors.Is(tc.err, context.DeadlineExceeded) && strings.Contains(errOut, "busy") {
					t.Errorf("%s: the end of the command's time reads as a busy machine: %q", command, errOut)
				}
			}
		})
	}
}

func TestABusyDaemonWithTheRealClient(t *testing.T) {
	layout := daemonHome(t)
	// A program that takes connections and never answers.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns []net.Conn
	var mu sync.Mutex
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	})
	writeStaleRun(t, layout, ln.Addr().String())

	code, got := statusJSON(t, defaultDaemonDeps())
	if code != exitNoAnswer || got["state"] != "busy" {
		t.Errorf("status --json: code %d, %v", code, got)
	}
}

func TestStopWaitsForTheRunFile(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	c := &fakeClient{}
	c.onStop = func() { _ = os.Remove(layout.DaemonFile()) }
	deps := fakeDeps(t, c)
	if code, out, errOut := runDaemonCmd(t, deps, "stop"); code != ExitOK || !strings.Contains(out, "Spork stopped.") {
		t.Errorf("stop: code %d, stdout %q, stderr %q", code, out, errOut)
	}

	// A daemon that ends and cannot remove its run file.
	writeStaleRun(t, layout, "127.0.0.1:41234")
	alive := true
	deps.alive = func(proc.Identity) bool { return alive }
	c.onStop = func() { alive = false }
	code, out, errOut := runDaemonCmd(t, deps, "stop")
	if code != ExitOK || !strings.Contains(out, "Spork stopped.") || !strings.Contains(out, "run file could not be removed") {
		t.Errorf("stop of a daemon that left its run file: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	// The message names the kind of file, and not the folder that holds it (D1635-2).
	if strings.Contains(out+errOut, layout.DaemonFile()) || strings.Contains(out+errOut, layout.Home) {
		t.Errorf("stop names the path of the run file: stdout %q, stderr %q", out, errOut)
	}

	// A daemon that takes the request and does not go.
	alive = true
	c.onStop = nil
	code, _, errOut = runDaemonCmd(t, deps, "stop")
	if code != ExitError || !strings.Contains(errOut, "still runs after 15 seconds") {
		t.Errorf("stop of a daemon that stays: code %d, stderr %q", code, errOut)
	}
}

func TestOpenOpensTheAddressThatTheDaemonGives(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	login := "http://127.0.0.1:41234/#code=one-time-code"
	c := &fakeClient{nonce: apitypes.NonceResponse{Nonce: "one-time-code", LoginURL: login}}

	t.Run("a browser opens", func(t *testing.T) {
		deps := fakeDeps(t, c)
		var opened []string
		deps.openBrowser = func(_ context.Context, address string) error {
			opened = append(opened, address)
			return nil
		}
		code, out, errOut := runDaemonCmd(t, deps, "open")
		if code != ExitOK || !slices.Equal(opened, []string{login}) {
			t.Errorf("open: code %d, opened %v, stdout %q, stderr %q", code, opened, out, errOut)
		}
		if strings.Contains(out+errOut, "one-time-code") {
			t.Errorf("the output holds the code: %q %q", out, errOut)
		}
	})

	t.Run("no browser opens", func(t *testing.T) {
		deps := fakeDeps(t, c)
		deps.openBrowser = func(context.Context, string) error { return errors.New("no browser here") }
		code, out, errOut := runDaemonCmd(t, deps, "open")
		if code != ExitOK || strings.Count(out, login) != 1 || !strings.Contains(out, "once, within 60 seconds") {
			t.Errorf("open: code %d, stdout %q, stderr %q", code, out, errOut)
		}
		if strings.Contains(errOut, "one-time-code") {
			t.Errorf("stderr holds the code: %q", errOut)
		}
	})

	bad := map[string]string{
		"another port":    "http://127.0.0.1:41235/#code=one-time-code",
		"another host":    "http://evil.example:41234/#code=one-time-code",
		"https":           "https://127.0.0.1:41234/#code=one-time-code",
		"code in a query": "http://127.0.0.1:41234/?code=one-time-code",
	}
	for name, address := range bad {
		t.Run(name, func(t *testing.T) {
			deps := fakeDeps(t, &fakeClient{nonce: apitypes.NonceResponse{Nonce: "one-time-code", LoginURL: address}})
			code, out, errOut := runDaemonCmd(t, deps, "open")
			if code != ExitError || strings.Contains(out+errOut, "one-time-code") {
				t.Errorf("open: code %d, stdout %q, stderr %q", code, out, errOut)
			}
		})
	}
}

func TestStartReportsADaemonThatEndsAtOnce(t *testing.T) {
	layout := daemonHome(t)
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(layout.LogsDir(), startLogName)
	if err := os.WriteFile(logPath, []byte("an old line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deps := fakeDeps(t, &fakeClient{})
	var spec proc.Spec
	deps.startProcess = func(_ context.Context, s proc.Spec) (proc.Identity, error) {
		spec = s
		f, err := os.OpenFile(s.LogFile, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return proc.Identity{}, err
		}
		defer f.Close()
		_, _ = f.WriteString("spork: Port 7 is in use [port_in_use]\n")
		return proc.Identity{PID: 1, Created: 1}, nil
	}
	waited := make(chan struct{})
	deps.waitProcess = func(context.Context, proc.Identity) { close(waited) }
	// The command watches the process on another goroutine. The fake clock
	// passes the whole wait in no real time, so each sleep gives that
	// goroutine the time to report the end of the process first.
	sleep := deps.sleep
	deps.sleep = func(ctx context.Context, d time.Duration) error {
		<-waited
		time.Sleep(time.Millisecond)
		return sleep(ctx, d)
	}

	code, _, errOut := runDaemonCmd(t, deps, "start")
	if code != ExitError || !strings.Contains(errOut, "[port_in_use]") || strings.Contains(errOut, "an old line") || !strings.Contains(errOut, logPath) {
		t.Errorf("start: code %d, stderr %q", code, errOut)
	}
	if !slices.Equal(spec.Args, []string{"serve", "--detached"}) || spec.Dir != layout.Home || spec.LogFile != logPath {
		t.Errorf("spec = %+v", spec)
	}
}

// heldHomeDeps returns dependencies whose daemon ends at once, because another
// daemon holds the home. onSleep runs at each sleep of the command after that
// end, with the number of the sleep.
func heldHomeDeps(t *testing.T, onSleep func(n int)) *daemonDeps {
	t.Helper()
	deps := fakeDeps(t, &fakeClient{})
	deps.startProcess = func(_ context.Context, s proc.Spec) (proc.Identity, error) {
		err := os.WriteFile(s.LogFile, []byte("spork: Another Spork daemon holds this home folder. [already_running]\n"), 0o600)
		return proc.Identity{PID: 1, Created: 1}, err
	}
	waited := make(chan struct{})
	deps.waitProcess = func(context.Context, proc.Identity) { close(waited) }
	sleep := deps.sleep
	n := 0
	deps.sleep = func(ctx context.Context, d time.Duration) error {
		// The command sees the end of the process on another goroutine, and
		// the fake clock passes no real time.
		<-waited
		time.Sleep(time.Millisecond)
		n++
		onSleep(n)
		return sleep(ctx, d)
	}
	return deps
}

// The daemon that holds the home writes its run file ten seconds after the
// daemon of this command ended. The command waits for it and reports it.
func TestStartWaitsForTheDaemonThatHoldsTheHome(t *testing.T) {
	layout := daemonHome(t)
	deps := heldHomeDeps(t, func(n int) {
		if n == 100 {
			writeStaleRun(t, layout, "127.0.0.1:41234")
		}
	})
	code, out, errOut := runDaemonCmd(t, deps, "start")
	if code != ExitOK || !strings.Contains(out, "Spork is running at http://127.0.0.1:41234.") {
		t.Errorf("start: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// A home that is held and never answers gives the error of the daemon that
// ended, after the wait of a start.
func TestStartKeepsTheErrorOfAHomeThatStaysHeld(t *testing.T) {
	daemonHome(t)
	deps := heldHomeDeps(t, func(int) {})
	begin := deps.now()
	code, _, errOut := runDaemonCmd(t, deps, "start")
	if code != ExitError || !strings.Contains(errOut, "[already_running]") || !strings.Contains(errOut, startLogName) {
		t.Errorf("start: code %d, stderr %q", code, errOut)
	}
	if waited := deps.now().Sub(begin); waited != startWait {
		t.Errorf("the command waited %s, want %s", waited, startWait)
	}
}

// Demo mode runs in the foreground only, so start and restart have no
// --demo: a background demo would run in the real home folder.
func TestStartAndRestartHaveNoDemoFlag(t *testing.T) {
	daemonHome(t)
	for _, name := range []string{"start", "restart"} {
		deps := fakeDeps(t, &fakeClient{})
		code, _, errOut := runDaemonCmd(t, deps, name, "--demo")
		if code != ExitUsage || !strings.Contains(errOut, "--demo") {
			t.Errorf("%s --demo: code %d, stderr %q", name, code, errOut)
		}
	}
}

func TestStartGivesUpAfterTwentySeconds(t *testing.T) {
	cases := map[string]struct {
		err  error
		want string
	}{
		"no answer":   {fmt.Errorf("%w: test", client.ErrNoAnswer), "does not answer after 20 seconds"},
		"not running": {fmt.Errorf("%w: test", client.ErrNotRunning), "did not answer within 20 seconds"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			daemonHome(t)
			deps := fakeDeps(t, &fakeClient{})
			deps.startProcess = func(context.Context, proc.Spec) (proc.Identity, error) {
				return proc.Identity{PID: 1, Created: 1}, nil
			}
			calls := 0
			deps.newClient = func(config.Layout) (daemonClient, error) {
				calls++
				if calls == 1 {
					// The look before the start.
					return nil, fmt.Errorf("%w: no run file", client.ErrNotRunning)
				}
				return &fakeClient{metaErr: tc.err}, nil
			}
			code, _, errOut := runDaemonCmd(t, deps, "start")
			if code != ExitError || !strings.Contains(errOut, tc.want) || !strings.Contains(errOut, startLogName) {
				t.Errorf("start: code %d, stderr %q", code, errOut)
			}
		})
	}
}

func TestUptime(t *testing.T) {
	cases := map[time.Duration]string{
		0:                                 "0s",
		59 * time.Second:                  "59s",
		61 * time.Second:                  "1m 1s",
		3*time.Hour + 12*time.Minute + 5:  "3h 12m",
		50*time.Hour + 30*time.Minute + 1: "2d 2h",
		1500 * time.Millisecond:           "1s",
	}
	for d, want := range cases {
		if got := uptime(d); got != want {
			t.Errorf("uptime(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestTheDaemonCommandsAreInTheHelp(t *testing.T) {
	_, out, _ := run(t, "--help")
	for _, name := range []string{"serve", "start", "stop", "restart", "status", "open"} {
		if !strings.Contains(out, "\n  "+name+" ") {
			t.Errorf("the help does not list %s:\n%s", name, out)
		}
	}
}

func TestTheExitCodesAreInTheHelp(t *testing.T) {
	for _, command := range []string{"status", "stop", "open", "restart"} {
		_, out, _ := run(t, command, "--help")
		for _, want := range []string{"Exit codes:", "0  done", "1  an error", "3  Spork is not running", "4  Spork did not answer in time"} {
			if !strings.Contains(out, want) {
				t.Errorf("the help of %s does not hold %q:\n%s", command, want, out)
			}
		}
	}
}

func TestASecondSignalEndsTheProcessAtOnce(t *testing.T) {
	signals := make(chan os.Signal, 2)
	done := make(chan struct{})
	shutDown := make(chan struct{})
	exited := make(chan int, 1)
	var console syncBuffer
	go watchSignals(signals, done, func() { close(shutDown) }, &console, func(code int) { exited <- code })

	signals <- os.Interrupt
	select {
	case <-shutDown:
	case <-time.After(5 * time.Second):
		t.Fatal("the first signal did not start the shutdown")
	}
	signals <- os.Interrupt
	select {
	case code := <-exited:
		if code != exitInterrupted {
			t.Errorf("exit code = %d, want %d", code, exitInterrupted)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second signal did not end the process")
	}
	if !strings.Contains(console.String(), "again to end it at once") {
		t.Errorf("console = %q", console.String())
	}
	close(done)
}

func TestTheSignalWatchEndsWithTheDaemon(t *testing.T) {
	signals := make(chan os.Signal, 2)
	done := make(chan struct{})
	ended := make(chan struct{})
	go func() {
		watchSignals(signals, done, func() { t.Error("a shutdown without a signal") }, &syncBuffer{}, func(int) { t.Error("an exit without a signal") })
		close(ended)
	}()
	close(done)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the watch did not end")
	}
}

// Two starts at the same moment start two daemons. One takes the home, the
// other ends with already_running, and both commands report the one daemon.
func TestTwoStartsAtTheSameMoment(t *testing.T) {
	layout := daemonHome(t)
	deps := detachedDeps(t)
	// Both commands reach the start of a process before either starts one,
	// so two daemons really race for the home.
	var arrived sync.WaitGroup
	arrived.Add(2)
	startProcess := deps.startProcess
	deps.startProcess = func(ctx context.Context, spec proc.Spec) (proc.Identity, error) {
		arrived.Done()
		arrived.Wait()
		return startProcess(ctx, spec)
	}

	type result struct {
		code     int
		out, err string
	}
	results := make(chan result, 2)
	begin := make(chan struct{})
	for range 2 {
		go func() {
			<-begin
			code, out, errOut := runDaemonCmd(t, deps, "start")
			results <- result{code, out, errOut}
		}()
	}
	close(begin)
	info := client.RunInfo{}
	for range 2 {
		r := <-results
		if r.code != ExitOK {
			t.Errorf("start: code %d, stdout %q, stderr %q", r.code, r.out, r.err)
			continue
		}
		if info.ControlAddr == "" {
			info = readRunFile(t, layout)
		}
		if !strings.Contains(r.out, "http://"+info.ControlAddr) {
			t.Errorf("start said %q, want the address %s", r.out, info.ControlAddr)
		}
	}
	if code, out, errOut := runDaemonCmd(t, deps, "stop"); code != ExitOK {
		t.Errorf("stop: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// The test holds the lock of the home, as a daemon does before it writes its
// run file, until the daemon of the first start has ended with
// already_running. Then a second start takes the home. The first command
// reports the daemon of the second.
func TestAStartReportsTheDaemonThatWonTheHomeLate(t *testing.T) {
	layout := daemonHome(t)
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	deps := detachedDeps(t)
	second := *deps
	unlock, err := winsys.LockFile(layout.DaemonLock())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unlock() })

	var ended atomic.Bool
	waitProcess := deps.waitProcess
	deps.waitProcess = func(ctx context.Context, id proc.Identity) {
		waitProcess(ctx, id)
		ended.Store(true)
	}
	// The third sleep after the end shows that the command goes on looking.
	looksOn := make(chan struct{})
	sleep := deps.sleep
	n := 0
	deps.sleep = func(ctx context.Context, d time.Duration) error {
		if ended.Load() {
			if n++; n == 3 {
				close(looksOn)
			}
		}
		return sleep(ctx, d)
	}

	type result struct {
		code     int
		out, err string
	}
	first := make(chan result, 1)
	go func() {
		code, out, errOut := runDaemonCmd(t, deps, "start")
		first <- result{code, out, errOut}
	}()
	select {
	case r := <-first:
		t.Fatalf("the first start gave up: code %d, stdout %q, stderr %q", r.code, r.out, r.err)
	case <-looksOn:
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := runDaemonCmd(t, &second, "start"); code != ExitOK {
		t.Fatalf("the second start: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	want := "http://" + readRunFile(t, layout).ControlAddr
	if r := <-first; r.code != ExitOK || !strings.Contains(r.out, want) {
		t.Errorf("the first start: code %d, stdout %q, stderr %q, want the address %s", r.code, r.out, r.err, want)
	}
	if code, out, errOut := runDaemonCmd(t, deps, "stop"); code != ExitOK {
		t.Errorf("stop: code %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// sporkUpdateURL is the release page of the newer release in the CLI tests.
const sporkUpdateURL = "https://github.com/bambash/spork/releases/tag/v0.2.0"

func TestVersionNamesANewerReleaseOfTheDaemon(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	c := &fakeClient{meta: apitypes.Meta{Version: "0.1.0", SporkUpdate: &apitypes.SporkUpdate{Version: "0.2.0", URL: sporkUpdateURL}}}
	code, out, errOut := runDaemonCmd(t, fakeDeps(t, c), "version")
	if code != ExitOK {
		t.Errorf("exit code = %d, want %d", code, ExitOK)
	}
	if n := strings.Count(out, "\n"); n != 1 || !strings.HasPrefix(out, "spork ") {
		t.Errorf("stdout = %q, want one line that starts with spork", out)
	}
	if want := "Spork 0.2.0 is available: " + sporkUpdateURL + "\n"; errOut != want {
		t.Errorf("stderr = %q, want %q", errOut, want)
	}
}

func TestVersionSaysNothingWithoutANewerReleaseOrDaemon(t *testing.T) {
	tests := []struct {
		name  string
		run   bool
		metaE error
		meta  apitypes.Meta
	}{
		{"no daemon", false, nil, apitypes.Meta{}},
		{"a daemon that knows of no newer release", true, nil, apitypes.Meta{Version: "0.1.0"}},
		{"a daemon that does not answer in time", true, fmt.Errorf("%w: test", client.ErrNoAnswer), apitypes.Meta{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			layout := daemonHome(t)
			if tt.run {
				writeStaleRun(t, layout, "127.0.0.1:41234")
			}
			c := &fakeClient{meta: tt.meta, metaErr: tt.metaE}
			code, out, errOut := runDaemonCmd(t, fakeDeps(t, c), "version")
			if code != ExitOK {
				t.Errorf("exit code = %d, want %d", code, ExitOK)
			}
			if !strings.HasPrefix(out, "spork ") {
				t.Errorf("stdout = %q, want the version line", out)
			}
			if errOut != "" {
				t.Errorf("stderr = %q, want none", errOut)
			}
		})
	}
}

func TestVersionJSONAsksNoDaemon(t *testing.T) {
	daemonHome(t)
	deps := fakeDeps(t, &fakeClient{})
	deps.newClient = func(config.Layout) (daemonClient, error) {
		t.Error("version --json asked the daemon")
		return nil, errors.New("no daemon")
	}
	code, out, errOut := runDaemonCmd(t, deps, "version", "--json")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d", code, ExitOK)
	}
	if errOut != "" {
		t.Errorf("stderr = %q, want none", errOut)
	}
	var info version.Info
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
}

// notificationRow matches the row of the unread notifications in the status. A
// row starts at the left margin, so a path that holds the word does not match.
var notificationRow = regexp.MustCompile(`(?m)^  Notifications `)

// TestStatusDoesNotWaitLongForTheUnreadNotifications checks that a read that
// never answers gives no row and a null number, and that the status exits 0.
// The limit is short, so the test does not wait for the real one.
func TestStatusDoesNotWaitLongForTheUnreadNotifications(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	c := &fakeClient{meta: apitypes.Meta{Version: "0.0.1"}, notesHang: true}
	deps := fakeDeps(t, c)
	deps.unreadLimit = time.Millisecond

	code, out, _ := runDaemonCmd(t, deps, "status")
	if code != ExitOK || notificationRow.MatchString(out) {
		t.Errorf("code %d, output %s; want exit 0 and no row", code, out)
	}
	_, got := statusJSON(t, deps)
	if v, ok := got["unread_notifications"]; !ok || v != nil {
		t.Errorf("unread_notifications = %v, want null", v)
	}
}

// TestStatusCountsTheUnreadNotifications checks the row of the unread
// notifications: a row with some, none without a row, and no row and a null
// number when the read fails. The status exits 0 in each case.
func TestStatusCountsTheUnreadNotifications(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	c := &fakeClient{meta: apitypes.Meta{Version: "0.0.1"}, notes: apitypes.NotificationList{Unread: 2}}

	code, out, _ := runDaemonCmd(t, fakeDeps(t, c), "status")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d", code, ExitOK)
	}
	if !strings.Contains(out, "\n  Notifications 2 unread. Run spork notifications to see them.\n") {
		t.Errorf("output = %s\nwant the exact row of two unread notifications", out)
	}
	_, got := statusJSON(t, fakeDeps(t, c))
	if got["unread_notifications"] != float64(2) {
		t.Errorf("unread_notifications = %v, want 2", got["unread_notifications"])
	}

	c.notes = apitypes.NotificationList{Unread: 0}
	code, out, _ = runDaemonCmd(t, fakeDeps(t, c), "status")
	if code != ExitOK || notificationRow.MatchString(out) {
		t.Errorf("code %d, output %s; want exit 0 and no row without unread notifications", code, out)
	}
	_, got = statusJSON(t, fakeDeps(t, c))
	if got["unread_notifications"] != float64(0) {
		t.Errorf("unread_notifications = %v, want 0", got["unread_notifications"])
	}

	c.notesErr = errors.New("the list could not be read")
	code, out, _ = runDaemonCmd(t, fakeDeps(t, c), "status")
	if code != ExitOK || notificationRow.MatchString(out) {
		t.Errorf("code %d, output %s; want exit 0 and no row when the read fails", code, out)
	}
	_, got = statusJSON(t, fakeDeps(t, c))
	if v, ok := got["unread_notifications"]; !ok || v != nil {
		t.Errorf("unread_notifications = %v, want null", v)
	}
}

func TestStatusNamesANewerRelease(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	c := &fakeClient{meta: apitypes.Meta{Version: "0.1.0", SporkUpdate: &apitypes.SporkUpdate{Version: "0.2.0", URL: sporkUpdateURL}}}
	_, out, _ := runDaemonCmd(t, fakeDeps(t, c), "status")
	if want := "  Update     0.2.0 is available: " + sporkUpdateURL; !strings.Contains(out, want) {
		t.Errorf("output = %s\nwant the row %q", out, want)
	}
	_, got := statusJSON(t, fakeDeps(t, c))
	if got["newer_version"] != "0.2.0" || got["newer_url"] != sporkUpdateURL {
		t.Errorf("newer_version, newer_url = %v, %v; want 0.2.0 and the release page", got["newer_version"], got["newer_url"])
	}

	c.meta.SporkUpdate = nil
	_, out, _ = runDaemonCmd(t, fakeDeps(t, c), "status")
	if strings.Contains(out, "  Update ") {
		t.Errorf("output = %s, want no Update row without a newer release", out)
	}
}

func TestStatusShowsTheNetworkAddresses(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	const fingerprint = "AB:CD:EF"
	c := &fakeClient{meta: apitypes.Meta{
		Version:                "0.1.0",
		NetworkURLs:            []string{"https://192.168.1.20:41234/", "https://10.0.0.7:41234/"},
		CertificateFingerprint: fingerprint,
	}}
	_, out, _ := runDaemonCmd(t, fakeDeps(t, c), "status")
	// The label column is as wide as "Certificate" when that row is there.
	rows := []string{
		fmt.Sprintf("  %-11s %s\n", "Workbench", "http://127.0.0.1:41234"),
		fmt.Sprintf("  %-11s %s\n", "Network", "https://192.168.1.20:41234/"),
		fmt.Sprintf("  %-11s %s\n", "", "https://10.0.0.7:41234/"),
		fmt.Sprintf("  %-11s %s\n", "Certificate", fingerprint),
		fmt.Sprintf("  %-11s %s\n", "Gateway", "not running"),
	}
	last := -1
	for _, row := range rows {
		i := strings.Index(out, row)
		if i < 0 {
			t.Fatalf("output = %s\nwant the row %q", out, row)
		}
		if i < last {
			t.Errorf("output = %s\nthe row %q is out of order", out, row)
		}
		last = i
	}

	c.meta.NetworkURLs = nil
	c.meta.CertificateFingerprint = ""
	_, out, _ = runDaemonCmd(t, fakeDeps(t, c), "status")
	if strings.Contains(out, "\n  Network ") || strings.Contains(out, "\n  Certificate ") {
		t.Errorf("output = %s, want no Network or Certificate row without them", out)
	}
}

func TestStatusJSONHasTheNewKeys(t *testing.T) {
	layout := daemonHome(t)
	writeStaleRun(t, layout, "127.0.0.1:41234")
	c := &fakeClient{meta: apitypes.Meta{
		NetworkURLs:            []string{"https://192.168.1.20:41234/"},
		CertificateFingerprint: "AB:CD:EF",
	}}
	code, got := statusJSON(t, fakeDeps(t, c))
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d", code, ExitOK)
	}
	if !slices.Equal(anyStrings(got["network_urls"]), []string{"https://192.168.1.20:41234/"}) {
		t.Errorf("network_urls = %v, want the one address", got["network_urls"])
	}
	if got["certificate_fingerprint"] != "AB:CD:EF" {
		t.Errorf("certificate_fingerprint = %v, want the fingerprint", got["certificate_fingerprint"])
	}

	// With no daemon answer, the list is an empty array and not null.
	c.metaErr = fmt.Errorf("%w: nothing listens", client.ErrNotRunning)
	_, got = statusJSON(t, fakeDeps(t, c))
	if list, ok := got["network_urls"].([]any); !ok || len(list) != 0 {
		t.Errorf("network_urls = %#v, want an empty array", got["network_urls"])
	}
	if got["certificate_fingerprint"] != "" {
		t.Errorf("certificate_fingerprint = %v, want empty", got["certificate_fingerprint"])
	}
}
