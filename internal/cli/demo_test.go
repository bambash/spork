package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/daemon"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/telemetry"
	"github.com/bambash/spork/internal/winsys"
)

// demoRun is "spork serve --demo" that runs in a goroutine of the test.
type demoRun struct {
	t *testing.T
	// base is the temporary folder of the test, in which the demo makes
	// the folder of its run.
	base   string
	out    *syncBuffer
	errOut *syncBuffer
	// opened takes the first address that the demo opened in the browser.
	opened chan string
	cancel context.CancelFunc
	done   chan int
}

// demoAddresses are the addresses and the home folder that the demo
// printed.
type demoAddresses struct {
	control, gateway, home string
}

// startDemo runs "spork serve --demo" with the arguments in a goroutine.
// The demo makes its folder in a temporary folder of the test, opens no
// browser, and reads nothing of the machine for its vitals. The real home
// of the test is a temporary folder too, set with configHome by the caller.
func startDemo(t *testing.T, args ...string) *demoRun {
	t.Helper()
	return startDemoWith(t, nil, args...)
}

// startDemoWith is startDemo with a change of the dependencies after the
// test set them. A nil change changes nothing.
func startDemoWith(t *testing.T, change func(*daemonDeps), args ...string) *demoRun {
	t.Helper()
	// The integrations and the machine profile look at the user's folder.
	profile := t.TempDir()
	t.Setenv("USERPROFILE", profile)
	t.Setenv("HOME", profile)
	r := &demoRun{
		t:      t,
		base:   t.TempDir(),
		out:    &syncBuffer{},
		errOut: &syncBuffer{},
		opened: make(chan string, 1),
		done:   make(chan int, 1),
	}
	deps := defaultDaemonDeps()
	deps.tempDir = func() string { return r.base }
	deps.openBrowser = func(_ context.Context, address string) error {
		select {
		case r.opened <- address:
		default:
		}
		return nil
	}
	deps.daemonOptions = func(o *daemon.Options) {
		o.Vitals = &telemetry.Readers{}
		o.Machine = func(context.Context) (apitypes.MachineProfile, error) {
			return apitypes.MachineProfile{}, nil
		}
	}
	if change != nil {
		change(deps)
	}
	root := NewRoot(r.out, r.errOut)
	for _, c := range root.Commands() {
		if c.Name() == "serve" {
			root.RemoveCommand(c)
		}
	}
	root.AddCommand(newServeCmd(deps))
	root.SetArgs(append([]string{"serve", "--demo"}, args...))
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go func() { r.done <- exitCodeOf(root.ExecuteContext(ctx), r.errOut) }()
	t.Cleanup(func() {
		cancel()
		select {
		case code := <-r.done:
			r.done <- code
		case <-time.After(processWait):
			t.Error("serve --demo did not end after the cancel")
		}
	})
	return r
}

// waitForOutput waits until the standard output holds text, and returns
// the output.
func (r *demoRun) waitForOutput(text string) string {
	r.t.Helper()
	deadline := time.Now().Add(processWait)
	for {
		if out := r.out.String(); strings.Contains(out, text) {
			return out
		}
		select {
		case code := <-r.done:
			r.done <- code
			r.t.Fatalf("serve --demo ended with %d before it printed %q. stdout:\n%s\nstderr:\n%s", code, text, r.out.String(), r.errOut.String())
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("serve --demo did not print %q. stdout:\n%s\nstderr:\n%s", text, r.out.String(), r.errOut.String())
		}
	}
}

// addresses waits until the demo printed its addresses, and returns them.
func (r *demoRun) addresses() demoAddresses {
	r.t.Helper()
	out := r.waitForOutput("Press Ctrl+C to stop the demo.")
	find := func(label string) string {
		m := regexp.MustCompile(`(?m)^  ` + label + `\s+(.+?)\r?$`).FindStringSubmatch(out)
		if m == nil {
			r.t.Fatalf("serve --demo printed no %s line:\n%s", label, out)
		}
		return m[1]
	}
	return demoAddresses{
		control: strings.TrimPrefix(find("Workbench"), "http://"),
		gateway: find("Gateway"),
		home:    find("Home"),
	}
}

// stop cancels the demo, as Ctrl+C does, and returns its exit code.
func (r *demoRun) stop() int {
	r.t.Helper()
	r.cancel()
	return r.wait()
}

// wait waits until the demo ends by itself, and returns its exit code.
func (r *demoRun) wait() int {
	r.t.Helper()
	select {
	case code := <-r.done:
		r.done <- code
		return code
	case <-time.After(processWait):
		r.t.Fatal("serve --demo did not end")
		return 0
	}
}

// addrPort returns the port of an address in the form host:port.
func addrPort(t *testing.T, addr string) int {
	t.Helper()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("%q is not host:port: %v", addr, err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatalf("%q has no port number: %v", addr, err)
	}
	return n
}

// freePorts returns two different ports that the system chose and that are
// free now.
func freePorts(t *testing.T) (int, int) {
	t.Helper()
	first, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	return first.Addr().(*net.TCPAddr).Port, second.Addr().(*net.TCPAddr).Port
}

// folderSnapshot returns every entry under root with its mode, size, time
// and content, so a test can show that nothing under root changed. An empty
// file is not read: on Windows a locked file cannot be read. The time of a
// folder is left out: on Windows it lags behind the entries that the folder
// lists, so a snapshot taken soon after a change does not show it. The
// entries themselves show a change of the folder.
func folderSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	snap := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entry := fmt.Sprintf("%s %d", info.Mode(), info.Size())
		if !d.IsDir() {
			entry += " " + info.ModTime().UTC().Format(time.RFC3339Nano)
		}
		if d.Type().IsRegular() && info.Size() > 0 {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry += " " + string(data)
		}
		snap[path] = entry
		return nil
	})
	if err != nil {
		t.Fatalf("read %s: %v", root, err)
	}
	return snap
}

// writeSavedFleet writes a saved fleet state that names the process as the
// ready engine of an instance of the fake engine, as a daemon that stopped
// leaves it. A daemon that restored it would take the process over or end
// it.
func writeSavedFleet(t *testing.T, path string, id proc.Identity) {
	t.Helper()
	state := fmt.Sprintf(`{"version":1,"instances":[{"instance":{"id":"i-k3v9x2ab","engine":"fake","model":"demo-mirepoix-9b",`+
		`"state":"ready","port":40123,"pid":%d,"started_at":"2026-01-02T03:04:05Z"},"process":{"pid":%d,"created":"%d"},`+
		`"from_start":true,"program":%q,"stop":{"grace":5000000000},"log_file":"","dir":"","files":[]}]}`,
		id.PID, id.PID, id.Created, filepath.Base(testBinary(t)))
	if err := os.WriteFile(path, []byte(state), 0o600); err != nil {
		t.Fatalf("write the saved fleet state: %v", err)
	}
}

// Acceptance: a demo daemon leaves the real home folder alone. The real
// home holds settings that would stop a daemon that read them, a file, a
// saved fleet state that names a live process, and the lock of a running
// daemon. The demo starts all the same. Afterwards nothing in the real home
// has changed, the process still runs, and the folder of the demo is gone.
func TestDemoLeavesTheRealHomeAlone(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("proc starts processes on Windows and Linux only")
	}
	home := configHome(t)
	for _, dir := range []string{filepath.Join(home, "run"), filepath.Join(home, "state")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// A daemon that read this file would refuse to start.
	writeConfigFile(t, home, "[control]\nport = 80\n")
	if err := os.WriteFile(filepath.Join(home, "notes.txt"), []byte("a file of the real home\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// A harmless child of the test binary stands in for an engine that
	// outlived its daemon.
	procs := proc.New(nil)
	logFile := filepath.Join(t.TempDir(), "child.log")
	child, err := procs.Start(context.Background(), proc.Spec{
		Program: testBinary(t),
		Args:    []string{childRun},
		// A Windows program needs SYSTEMROOT to load system libraries.
		Env:     []string{childEnv + "=1", "SYSTEMROOT=" + os.Getenv("SYSTEMROOT")},
		Dir:     t.TempDir(),
		LogFile: logFile,
	})
	if err != nil {
		t.Fatalf("start a child: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), processWait)
		defer cancel()
		if procs.Alive(child) {
			if err := procs.Stop(ctx, child, proc.StopOptions{}); err != nil {
				t.Errorf("end the child: %v", err)
			}
		}
	})
	waitForLogLine(t, logFile, "child ready")
	writeSavedFleet(t, filepath.Join(home, "state", "fleet.json"), child)

	// The lock of a real daemon that runs.
	unlock, err := winsys.LockFile(filepath.Join(home, "run", "daemon.lock"))
	if err != nil {
		t.Fatalf("lock the real home: %v", err)
	}
	t.Cleanup(func() { _ = unlock() })

	before := folderSnapshot(t, home)
	r := startDemo(t)
	got := r.addresses()
	if !strings.HasPrefix(got.home, r.base+string(filepath.Separator)) {
		t.Errorf("the demo home is %s, want a folder in %s", got.home, r.base)
	}
	if code := r.stop(); code != ExitOK {
		t.Fatalf("serve --demo ended with %d, want %d. stderr:\n%s", code, ExitOK, r.errOut.String())
	}
	if after := folderSnapshot(t, home); !reflect.DeepEqual(after, before) {
		t.Errorf("the real home changed:\nbefore %v\nafter  %v", before, after)
	}
	if !procs.Alive(child) {
		t.Error("the demo ended a process that it did not start")
	}
	if entries, err := os.ReadDir(r.base); err != nil || len(entries) != 0 {
		t.Errorf("the temporary folder holds %v (%v) after the demo, want nothing", entries, err)
	}
}

// Acceptance: a demo daemon binds no default port. The system chooses both
// ports, the command prints the address of the workbench, and the browser
// opens a sign-in address of that workbench.
func TestDemoBindsNoDefaultPort(t *testing.T) {
	configHome(t)
	r := startDemo(t)
	got := r.addresses()
	defaults := config.Default()
	for name, addr := range map[string]string{"workbench": got.control, "gateway": got.gateway} {
		port := addrPort(t, addr)
		if port == 0 || port == defaults.Control.Port || port == defaults.Gateway.Port {
			t.Errorf("the %s listens at %s, want a port that the system chose", name, addr)
		}
	}
	select {
	case address := <-r.opened:
		if !strings.HasPrefix(address, "http://"+got.control+"/#") {
			t.Errorf("the browser opened an address that is not a sign-in of the workbench at %s", got.control)
		}
	case <-time.After(processWait):
		t.Fatal("serve --demo opened no browser")
	}
	r.waitForOutput("The workbench is open in your browser.")
	if code := r.stop(); code != ExitOK {
		t.Errorf("serve --demo ended with %d, want %d. stderr:\n%s", code, ExitOK, r.errOut.String())
	}
}

// A port flag still names the port in demo mode.
func TestDemoTakesThePortsThatTheFlagsName(t *testing.T) {
	configHome(t)
	control, gateway := freePorts(t)
	r := startDemo(t, "--control-port", strconv.Itoa(control), "--gateway-port", strconv.Itoa(gateway))
	got := r.addresses()
	if addrPort(t, got.control) != control || addrPort(t, got.gateway) != gateway {
		t.Errorf("the demo listens at %s and %s, want the ports %d and %d", got.control, got.gateway, control, gateway)
	}
	if code := r.stop(); code != ExitOK {
		t.Errorf("serve --demo ended with %d, want %d. stderr:\n%s", code, ExitOK, r.errOut.String())
	}
}

// The cleanup removes the folder of a demo run only when the folder holds
// the marker file of that run.
func TestTheDemoFolderIsRemovedOnlyWithItsMarker(t *testing.T) {
	noSleep := func(context.Context, time.Duration) error { return nil }
	cases := map[string]struct {
		change  func(t *testing.T, h *demoHome)
		removed bool
	}{
		"the marker of this run": {func(*testing.T, *demoHome) {}, true},
		"no marker": {func(t *testing.T, h *demoHome) {
			if err := os.Remove(filepath.Join(h.dir, demoMarkerName)); err != nil {
				t.Fatal(err)
			}
		}, false},
		"the marker of another run": {func(t *testing.T, h *demoHome) {
			if err := os.WriteFile(filepath.Join(h.dir, demoMarkerName), []byte("another run"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, false},
		"a folder that the run did not make": {func(t *testing.T, h *demoHome) {
			h.dir = filepath.Join(t.TempDir(), "kept")
			if err := os.MkdirAll(h.dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.dir, "notes.txt"), []byte("keep me"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h, err := newDemoHome(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(h.layout.Home, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.layout.Home, "config.toml"), []byte(""), 0o600); err != nil {
				t.Fatal(err)
			}
			tc.change(t, &h)
			err = h.remove(t.Context(), noSleep)
			_, statErr := os.Stat(h.dir)
			gone := errors.Is(statErr, fs.ErrNotExist)
			if gone != tc.removed || (err == nil) != tc.removed {
				t.Errorf("remove = %v, the folder is gone: %v; want gone: %v", err, gone, tc.removed)
			}
		})
	}
}

// The folder of a demo run is new, in the temporary folder, and marked.
func TestANewDemoFolderIsMarked(t *testing.T) {
	base := t.TempDir()
	h, err := newDemoHome(base)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(h.dir) != base || !strings.HasPrefix(filepath.Base(h.dir), "spork-demo-") {
		t.Errorf("the folder is %s, want a spork-demo- folder in %s", h.dir, base)
	}
	if h.layout.Home != filepath.Join(h.dir, "home") {
		t.Errorf("the home is %s, want the folder home in %s", h.layout.Home, h.dir)
	}
	data, err := os.ReadFile(filepath.Join(h.dir, demoMarkerName))
	if err != nil || h.mark == "" || string(data) != h.mark {
		t.Errorf("the marker holds %q (%v), want the text of the run", data, err)
	}
	if !demoMarkerShaped([]byte(h.mark)) {
		t.Errorf("the marker text %q has not the shape that the cleanup accepts, %d characters of A-Z and 2-7", h.mark, demoMarkerLength)
	}
	if _, err := newDemoHome("relative"); err == nil || !strings.Contains(err.Error(), codeDemoHome) {
		t.Errorf("a temporary folder that is not a full path gave %v, want the code %s", err, codeDemoHome)
	}
}

// A stop request ends the demo even while the browser is still open. The
// sign-in waits for the browser, so the demo must not wait for the sign-in
// before it watches for the stop.
func TestAStopRequestEndsTheDemoWhileTheBrowserOpens(t *testing.T) {
	configHome(t)
	opened := make(chan struct{})
	ended := make(chan struct{})
	r := startDemoWith(t, func(d *daemonDeps) {
		d.openBrowser = func(ctx context.Context, _ string) error {
			close(opened)
			<-ctx.Done()
			close(ended)
			return ctx.Err()
		}
	})
	got := r.addresses()
	select {
	case <-opened:
	case <-time.After(processWait):
		t.Fatal("the demo did not open the browser")
	}
	c, err := client.New(config.Layout{Home: got.home})
	if err != nil {
		t.Fatalf("connect to the demo: %v", err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(t.Context(), processWait)
	defer cancel()
	if _, err := c.StopDaemon(ctx, 0, false); err != nil {
		t.Fatalf("ask the demo to stop: %v", err)
	}
	if code := r.wait(); code != ExitOK {
		t.Errorf("serve --demo ended with %d, want %d. stderr:\n%s", code, ExitOK, r.errOut.String())
	}
	select {
	case <-ended:
	default:
		t.Error("the sign-in still ran after the demo ended")
	}
	if entries, err := os.ReadDir(r.base); err != nil || len(entries) != 0 {
		t.Errorf("the temporary folder holds %v (%v) after the demo, want nothing", entries, err)
	}
}

// A later demo removes the folder of an earlier run only when that run
// ended without its cleanup: its marker is old, and no process holds the
// lock of its home.
func TestALaterDemoRemovesOnlyTheStaleFoldersOfEarlierRuns(t *testing.T) {
	now := time.Now()
	old := now.Add(-time.Hour)
	cases := map[string]struct {
		change  func(t *testing.T, h demoHome, marker string) string
		removed bool
	}{
		"a stale folder without a lock file": {nil, true},
		"a stale folder with a free lock file": {func(t *testing.T, h demoHome, _ string) string {
			if err := os.WriteFile(h.layout.DaemonLock(), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			return h.dir
		}, true},
		"a folder whose lock a process holds": {func(t *testing.T, h demoHome, _ string) string {
			unlock, err := winsys.LockFile(h.layout.DaemonLock())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = unlock() })
			return h.dir
		}, false},
		"a marker younger than the stale age": {func(t *testing.T, h demoHome, marker string) string {
			if err := os.Chtimes(marker, now.Add(-time.Minute), now.Add(-time.Minute)); err != nil {
				t.Fatal(err)
			}
			return h.dir
		}, false},
		"no marker": {func(t *testing.T, h demoHome, marker string) string {
			if err := os.Remove(marker); err != nil {
				t.Fatal(err)
			}
			return h.dir
		}, false},
		"a marker that is a folder": {func(t *testing.T, h demoHome, marker string) string {
			if err := os.Remove(marker); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(marker, 0o700); err != nil {
				t.Fatal(err)
			}
			return h.dir
		}, false},
		"a marker that is too large": {func(t *testing.T, h demoHome, marker string) string {
			if err := os.WriteFile(marker, bytes.Repeat([]byte("x"), demoMarkerMaxBytes+1), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(marker, old, old); err != nil {
				t.Fatal(err)
			}
			return h.dir
		}, false},
		"a folder without the name of a demo": {func(t *testing.T, h demoHome, _ string) string {
			kept := filepath.Join(filepath.Dir(h.dir), "kept-"+filepath.Base(h.dir))
			if err := os.Rename(h.dir, kept); err != nil {
				t.Fatal(err)
			}
			return kept
		}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			h, err := newDemoHome(base)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(h.layout.RunDir(), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.layout.Home, "notes.txt"), []byte("an invented note"), 0o600); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(h.dir, demoMarkerName)
			if err := os.Chtimes(marker, old, old); err != nil {
				t.Fatal(err)
			}
			dir := h.dir
			if tc.change != nil {
				dir = tc.change(t, h, marker)
			}
			got := removeStaleDemoHomes(base, now)
			_, statErr := os.Stat(dir)
			gone := errors.Is(statErr, fs.ErrNotExist)
			var want []string
			if tc.removed {
				want = []string{dir}
			}
			if gone != tc.removed || !slices.Equal(got, want) {
				t.Errorf("removed %v, the folder is gone: %v; want %v, gone: %v", got, gone, want, tc.removed)
			}
		})
	}
	if got := removeStaleDemoHomes("relative", now); got != nil {
		t.Errorf("a temporary folder that is not a full path removed %v, want nothing", got)
	}
}

// staleTestMarker is a marker text of the shape that newDemoHome writes. It
// is an invented text, not a random one, so a test can name it.
const staleTestMarker = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// makeStaleDemoFolder makes a demo folder in base, as a run leaves it when it
// ends without its cleanup: a marker with the text given, dated mtime, and a
// home folder with one invented file. It returns the folder.
func makeStaleDemoFolder(t *testing.T, base, text string, mtime time.Time) demoHome {
	t.Helper()
	h, err := newDemoHome(base)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(h.layout.RunDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.layout.Home, "notes.txt"), []byte("an invented note"), 0o600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(h.dir, demoMarkerName)
	if err := os.WriteFile(marker, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(marker, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return h
}

// requireFile fails the test when the file is gone.
func requireFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("%s is gone: %v", path, err)
	}
}

// A stale-looking demo folder with an entry that Spork does not make stays
// whole. The cleanup deletes nothing in it.
func TestAStaleFolderWithAnotherEntryStays(t *testing.T) {
	now := time.Now()
	base := t.TempDir()
	h := makeStaleDemoFolder(t, base, staleTestMarker, now.Add(-time.Hour))
	extra := filepath.Join(h.dir, "notes.txt")
	if err := os.WriteFile(extra, []byte("an invented note"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := removeStaleDemoHomes(base, now); got != nil {
		t.Errorf("removed %v, want nothing", got)
	}
	requireFile(t, extra)
	requireFile(t, filepath.Join(h.layout.Home, "notes.txt"))
	requireFile(t, filepath.Join(h.dir, demoMarkerName))
}

// A stale-looking demo folder whose marker does not have the shape of a
// marker that newDemoHome writes stays whole.
func TestAStaleFolderWithAMalformedMarkerStays(t *testing.T) {
	now := time.Now()
	cases := map[string]string{
		"lower-case text":     "abcdefghijklmnopqrstuvwxyz",
		"25 characters":       "ABCDEFGHIJKLMNOPQRSTUVWXY",
		"27 characters":       "ABCDEFGHIJKLMNOPQRSTUVWXYZ2",
		"a digit outside 2-7": "ABCDEFGHIJKLMNOPQRSTUVWX0Z",
		"a line break":        "ABCDEFGHIJKLMNOPQRSTUVWXY\n",
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			h := makeStaleDemoFolder(t, base, text, now.Add(-time.Hour))
			if got := removeStaleDemoHomes(base, now); got != nil {
				t.Errorf("removed %v, want nothing", got)
			}
			requireFile(t, filepath.Join(h.layout.Home, "notes.txt"))
		})
	}
}

// A link in the temporary folder that is named like a demo folder is not
// followed, and the folder it points to keeps its files. The test skips when
// the system refuses to make a symbolic link.
func TestADemoNameSymlinkIsNotFollowed(t *testing.T) {
	now := time.Now()
	target := makeStaleDemoFolder(t, t.TempDir(), staleTestMarker, now.Add(-time.Hour))
	base := t.TempDir()
	if err := os.Symlink(target.dir, filepath.Join(base, demoFolderPrefix+"link")); err != nil {
		t.Skipf("the system refuses to make a symbolic link: %v", err)
	}
	if got := removeStaleDemoHomes(base, now); got != nil {
		t.Errorf("removed %v through a link, want nothing", got)
	}
	requireFile(t, filepath.Join(target.layout.Home, "notes.txt"))
	requireFile(t, filepath.Join(target.dir, demoMarkerName))
}

// A marker whose time is in the future is not stale, so a clock that moved
// back does not make a live run look old.
func TestAFutureMarkerIsNotStale(t *testing.T) {
	now := time.Now()
	base := t.TempDir()
	h := makeStaleDemoFolder(t, base, staleTestMarker, now.Add(time.Hour))
	if got := removeStaleDemoHomes(base, now); got != nil {
		t.Errorf("removed %v with a marker in the future, want nothing", got)
	}
	requireFile(t, filepath.Join(h.layout.Home, "notes.txt"))
}

// A stale folder whose marker has the shape of a real marker is removed.
func TestAStaleFolderWithAMarkerOfTheRightShapeIsRemoved(t *testing.T) {
	now := time.Now()
	base := t.TempDir()
	h := makeStaleDemoFolder(t, base, staleTestMarker, now.Add(-time.Hour))
	got := removeStaleDemoHomes(base, now)
	if !slices.Equal(got, []string{h.dir}) {
		t.Errorf("removed %v, want [%s]", got, h.dir)
	}
	if _, err := os.Stat(h.dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the folder stays: %v", err)
	}
}
