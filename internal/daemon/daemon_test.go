package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/api/proof"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/telemetry"
	"github.com/bambash/spork/internal/version"
	"github.com/bambash/spork/internal/winsys"
)

// waitLimit is how long a test waits for the daemon to come up or to end.
const waitLimit = 20 * time.Second

// zero is the port override that lets the system choose the port.
func zero() *int {
	n := 0
	return &n
}

// testOptions returns the options of a daemon with a temporary home and
// ports that the system chooses. No test uses the default ports.
func testOptions(t *testing.T) Options {
	t.Helper()
	// The integrations take the home folder of the user at start. The test
	// gives them a temporary folder, so no test reads the real profile.
	profile := t.TempDir()
	t.Setenv("USERPROFILE", profile)
	t.Setenv("HOME", profile)
	return Options{
		Layout:      config.Layout{Home: filepath.Join(t.TempDir(), "home")},
		Config:      config.Default(),
		ControlPort: zero(),
		GatewayPort: zero(),
		Version:     version.Info{Version: "1.2.3-test"},
		Vitals:      &telemetry.Readers{},
		Machine:     testMachine,
		// No engine outlives a test. The restart test turns this off.
		StopEngines: true,
	}
}

// testMachine is the machine reader of the tests. It reads nothing and gives
// a profile with no parts.
func testMachine(context.Context) (apitypes.MachineProfile, error) {
	return apitypes.MachineProfile{
		OtherGPUs:    []apitypes.MachineGPU{},
		OtherDevices: []apitypes.MachineListedDevice{},
	}, nil
}

// fakeClock is a clock that moves on only when the daemon sleeps.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps int
	// onSleep runs at each sleep, with the number of the sleep.
	onSleep func(n int)
}

// testSystem is the real system with the clock of the test.
func testSystem(clk clock) system {
	sys := realSystem()
	sys.clock = clk
	sys.checkUpdates = false
	return sys
}

// endedProcess returns the identity of a process that no system can have
// alive. Process 1 always exists on Linux, and a small creation stamp can
// be the stamp of process 1 there. No process has a stamp below zero: the
// Linux stamp counts clock ticks and the Windows stamp is a FILETIME.
func endedProcess() proc.Identity {
	return proc.Identity{PID: 1, Created: -1}
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.sleeps++
	n, hook := c.sleeps, c.onSleep
	c.mu.Unlock()
	if hook != nil {
		hook(n)
	}
	return nil
}

func (c *fakeClock) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sleeps
}

// running is a daemon that a test started in a goroutine.
type running struct {
	opts   Options
	info   client.RunInfo
	cancel context.CancelFunc
	done   chan error
}

// start runs the daemon in a goroutine and returns when its run file is
// there: a run file that was there before does not count. The daemon is
// cancelled at the end of the test, if the test did not end it.
func start(t *testing.T, opts Options) *running {
	t.Helper()
	sys := realSystem()
	sys.checkUpdates = false
	return startWith(t, opts, sys)
}

// startWith is start with the system of the test.
func startWith(t *testing.T, opts Options, sys system) *running {
	t.Helper()
	before, _ := client.ReadRunInfo(opts.Layout)
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{opts: opts, cancel: cancel, done: make(chan error, 1)}
	go func() { r.done <- run(ctx, opts, sys) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-r.done:
		case <-time.After(waitLimit):
			t.Error("the daemon did not end after the cancel")
		}
	})
	deadline := time.Now().Add(waitLimit)
	for {
		info, err := client.ReadRunInfo(opts.Layout)
		if err == nil && info != before {
			r.info = info
			return r
		}
		select {
		case err := <-r.done:
			t.Fatalf("Run ended before it wrote the run file: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("the daemon wrote no run file in time")
		}
	}
}

// stop cancels the daemon and returns the error of Run.
func (r *running) stop(t *testing.T) error {
	t.Helper()
	r.cancel()
	return r.wait(t)
}

// wait returns the error of Run when it ends.
func (r *running) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-r.done:
		r.done <- err
		return err
	case <-time.After(waitLimit):
		t.Fatal("Run did not end in time")
		return nil
	}
}

func newClient(t *testing.T, layout config.Layout) *client.Client {
	t.Helper()
	c, err := client.New(layout)
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	t.Cleanup(c.Close)
	return c
}

func callContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func wantNoRunFile(t *testing.T, layout config.Layout) {
	t.Helper()
	if _, err := os.Lstat(layout.DaemonFile()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the run file is still there (Lstat: %v)", err)
	}
}

func wantCode(t *testing.T, err error, code string) *Error {
	t.Helper()
	var de *Error
	if !errors.As(err, &de) {
		t.Fatalf("error = %v, want a *daemon.Error with the code %s", err, code)
	}
	if de.Code != code {
		t.Fatalf("code = %q (%v), want %q", de.Code, err, code)
	}
	return de
}

// waitForGoroutines waits until the number of goroutines falls to at most
// limit.
func waitForGoroutines(t *testing.T, limit int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > limit {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<20)
			n := runtime.Stack(buf, true)
			t.Fatalf("%d goroutines run after the daemon ended, want at most %d:\n%s", runtime.NumGoroutine(), limit, buf[:n])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunServesUntilTheContextEnds(t *testing.T) {
	before := runtime.NumGoroutine()
	opts := testOptions(t)
	d := start(t, opts)

	addr, err := netipAddrPort(d.info.ControlAddr)
	if err != nil || addr.ip != "127.0.0.1" || addr.port == 0 {
		t.Errorf("control address = %q, want 127.0.0.1 with a port", d.info.ControlAddr)
	}
	if d.info.PID != os.Getpid() {
		t.Errorf("run file PID = %d, want %d", d.info.PID, os.Getpid())
	}
	if d.info.Version != "1.2.3-test" || d.info.StartedAt.IsZero() {
		t.Errorf("run file = %+v, want the version and a start time", d.info)
	}
	gw, err := netipAddrPort(d.info.GatewayAddr)
	if err != nil || gw.ip != "127.0.0.1" || gw.port == 0 || gw.port == addr.port {
		t.Errorf("gateway address = %q, want 127.0.0.1 with a port of its own", d.info.GatewayAddr)
	}
	if self, err := proc.New(nil).Self(); err == nil && self.Created != d.info.Created {
		t.Errorf("run file creation stamp = %d, want %d", d.info.Created, self.Created)
	}

	c := newClient(t, opts.Layout)
	ctx := callContext(t)
	if err := c.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	meta, err := c.Meta(ctx)
	if err != nil {
		t.Fatalf("Meta: %v", err)
	}
	if meta.ControlPort != addr.port || meta.Version != "1.2.3-test" || meta.GatewayPort != gw.port ||
		strings.Join(meta.Features, ",") != "daemon,machine,fleet,chat,vitals,fit,gateway_settings,doctor,model_folders,gateway_keys,usage,engines,engine_folders,bench,hub,integrations,downloads,model_delete,model_storage,model_notes,engine_copies,catalog,model_settings,notifications,chats,engine_install,prep,events" {
		t.Errorf("meta = %+v, want port %d, the gateway port %d, the version and the features of the daemon", meta, addr.port, gw.port)
	}
	c.Close()

	if err := d.stop(t); err != nil {
		t.Fatalf("Run after the cancel: %v", err)
	}
	wantNoRunFile(t, opts.Layout)
	waitForGoroutines(t, before)
}

// TestTheStartReadsTheMachineInTheBackground checks that the daemon reads the
// machine once after its start, with no request from the test, and that a
// read that does not end holds up neither the start nor the stop.
func TestTheStartReadsTheMachineInTheBackground(t *testing.T) {
	opts := testOptions(t)
	reads := make(chan struct{}, 4)
	opts.Machine = func(ctx context.Context) (apitypes.MachineProfile, error) {
		reads <- struct{}{}
		<-ctx.Done()
		return apitypes.MachineProfile{}, ctx.Err()
	}
	// start returns once the run file is written, while the read still runs.
	d := start(t, opts)

	select {
	case <-reads:
	case <-time.After(waitLimit):
		t.Fatal("the daemon did not read the machine after its start")
	}
	if err := d.stop(t); err != nil {
		t.Fatalf("Run after the cancel: %v", err)
	}
	if n := len(reads); n != 0 {
		t.Errorf("the daemon read the machine %d more times, want one read", n)
	}
}

type hostPort struct {
	ip   string
	port int
}

func netipAddrPort(s string) (hostPort, error) {
	host, _, err := net.SplitHostPort(s)
	if err != nil {
		return hostPort{}, err
	}
	return hostPort{ip: host, port: portOf(s)}, nil
}

func TestASecondRunReportsTheFirst(t *testing.T) {
	opts := testOptions(t)
	first := start(t, opts)

	err := Run(callContext(t), opts)
	de := wantCode(t, err, CodeAlreadyRunning)
	if de.Detail["control_addr"] != first.info.ControlAddr {
		t.Errorf("detail = %v, want the control address %s", de.Detail, first.info.ControlAddr)
	}
	if !strings.Contains(err.Error(), first.info.ControlAddr) {
		t.Errorf("message %q does not name the address of the first daemon", err)
	}
	// The second run must leave the run file of the first alone.
	if info, err := client.ReadRunInfo(opts.Layout); err != nil || info != first.info {
		t.Errorf("run file after the second run = %+v (%v), want %+v", info, err, first.info)
	}
	if err := newClient(t, opts.Layout).Ping(callContext(t)); err != nil {
		t.Errorf("the first daemon does not answer after the second run: %v", err)
	}
}

func TestALockWithoutARunFileIsWaitedFor(t *testing.T) {
	opts := testOptions(t)
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	unlock, err := winsys.LockFile(opts.Layout.DaemonLock())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unlock() }()

	clk := newFakeClock()
	err = run(callContext(t), opts, testSystem(clk))
	de := wantCode(t, err, CodeAlreadyRunning)
	if len(de.Detail) != 0 {
		t.Errorf("detail = %v, want none: there is no run file", de.Detail)
	}
	if want := int(lockWait / lockRetryStep); clk.count() != want {
		t.Errorf("the daemon tried the lock after %d waits, want %d", clk.count(), want)
	}

	// The holder lets go during the wait: the daemon then runs.
	clk = newFakeClock()
	clk.onSleep = func(n int) {
		if n == 3 {
			_ = unlock()
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, opts, testSystem(clk)) }()
	waitForRunFile(t, opts.Layout, done)
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run after the lock was freed: %v", err)
	}
}

func waitForRunFile(t *testing.T, layout config.Layout, done chan error) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for {
		if _, err := client.ReadRunInfo(layout); err == nil {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("Run ended before it wrote the run file: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("no run file in time")
		}
	}
}

func TestTheStopRouteEndsRun(t *testing.T) {
	opts := testOptions(t)
	d := start(t, opts)
	if _, err := newClient(t, opts.Layout).StopDaemon(callContext(t), 0, false); err != nil {
		t.Fatalf("StopDaemon: %v", err)
	}
	if err := d.wait(t); err != nil {
		t.Fatalf("Run after the stop request: %v", err)
	}
	wantNoRunFile(t, opts.Layout)
	// The lock is free again.
	again := start(t, opts)
	if err := again.stop(t); err != nil {
		t.Errorf("a new run after the stop: %v", err)
	}
}

// signIn makes a workbench session on the daemon and returns its token.
func signIn(t *testing.T, layout config.Layout, addr string) string {
	t.Helper()
	nonce, err := newClient(t, layout).Nonce(callContext(t))
	if err != nil {
		t.Fatalf("Nonce: %v", err)
	}
	if !strings.HasPrefix(nonce.LoginURL, "http://"+addr+"/#") || strings.Contains(nonce.LoginURL, "?") {
		t.Errorf("login URL = %q, want the code in the fragment of http://%s/", nonce.LoginURL, addr)
	}
	body, _ := json.Marshal(apitypes.SessionRequest{Code: nonce.Nonce})
	req, _ := http.NewRequestWithContext(callContext(t), http.MethodPost, "http://"+addr+"/api/v1/auth/session", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("trade the code for a session: %v", err)
	}
	defer resp.Body.Close()
	var answer apitypes.SessionResponse
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&answer) != nil || answer.Token == "" {
		t.Fatalf("trade the code for a session: status %d", resp.StatusCode)
	}
	return answer.Token
}

// credentialOf returns the credential of a session token for the daemon at
// addr. Like the workbench, it asks the ping route for the run of that daemon
// with a challenge of its own, and signs the run with the session. The
// result is false when the daemon knows no such session.
func credentialOf(t *testing.T, addr, token string) (string, bool) {
	t.Helper()
	return credentialVia(t, http.DefaultClient, "http://"+addr, token)
}

// credentialVia is credentialOf for a client and a base address of its own,
// such as a TLS client. The host of the credential is the host of the base
// address.
func credentialVia(t *testing.T, client *http.Client, base, token string) (string, bool) {
	t.Helper()
	challenge, err := proof.NewChallenge(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	query := url.Values{"challenge": {challenge}, "session": {proof.SessionID(proof.SessionDigest(token))}}
	req, _ := http.NewRequestWithContext(callContext(t), http.MethodGet, base+"/api/v1/ping?"+query.Encode(), nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET ping: %v", err)
	}
	defer resp.Body.Close()
	var ping apitypes.Ping
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&ping) != nil || ping.Run == "" {
		return "", false
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	return proof.SessionCredential(token, ping.Run, u.Host)
}

// sessionWorks reports whether the daemon at addr takes the session token,
// as a credential of its run.
func sessionWorks(t *testing.T, addr, token string) bool {
	t.Helper()
	credential, ok := credentialOf(t, addr, token)
	if !ok {
		return false
	}
	req, _ := http.NewRequestWithContext(callContext(t), http.MethodGet, "http://"+addr+"/api/v1/meta", nil)
	req.Header.Set("Authorization", "Bearer "+credential)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET meta with the session: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode == http.StatusOK
}

// TestAStartRemovesTheStopRecordOfAnEarlierStop checks that the record of a
// stop goes when the next daemon starts, and that the command line has had
// its chance to read it by then.
func TestAStartRemovesTheStopRecordOfAnEarlierStop(t *testing.T) {
	opts := testOptions(t)
	first := start(t, opts)
	if err := first.stop(t); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(client.StopRecordFile(opts.Layout)); err != nil {
		t.Fatalf("the stop left no record: %v", err)
	}
	second := start(t, opts)
	if _, err := os.Stat(client.StopRecordFile(opts.Layout)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the start left the record of the earlier stop: %v", err)
	}
	if err := second.stop(t); err != nil {
		t.Fatal(err)
	}
}

func TestSessionsLiveThroughACleanStopAndEndAfterAStaleRunFile(t *testing.T) {
	opts := testOptions(t)
	first := start(t, opts)
	token := signIn(t, opts.Layout, first.info.ControlAddr)
	if !sessionWorks(t, first.info.ControlAddr, token) {
		t.Fatal("the new session does not work")
	}
	oldCredential, ok := credentialOf(t, first.info.ControlAddr, token)
	if !ok {
		t.Fatal("the new session gives no run")
	}
	if err := first.stop(t); err != nil {
		t.Fatal(err)
	}

	second := start(t, opts)
	if !sessionWorks(t, second.info.ControlAddr, token) {
		t.Error("the session ended with a clean stop")
	}
	// The credential of the run before the stop does not open the next run.
	req, _ := http.NewRequestWithContext(callContext(t), http.MethodGet, "http://"+second.info.ControlAddr+"/api/v1/meta", nil)
	req.Header.Set("Authorization", "Bearer "+oldCredential)
	if resp, err := http.DefaultClient.Do(req); err != nil {
		t.Fatalf("GET meta with the old credential: %v", err)
	} else {
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("the credential of the earlier run gets %d, want 401", resp.StatusCode)
		}
	}
	if err := second.stop(t); err != nil {
		t.Fatal(err)
	}

	// A daemon that was stopped by force leaves its run file.
	ended := endedProcess()
	stale := client.RunInfo{PID: ended.PID, Created: ended.Created, StartedAt: time.Unix(1000, 0).UTC(), ControlAddr: "127.0.0.1:1", Version: "0.0.1"}
	if err := client.WriteRunInfo(opts.Layout, stale); err != nil {
		t.Fatal(err)
	}
	var logged syncBuffer
	opts.Logger = slog.New(slog.NewJSONHandler(&logged, nil))
	third := start(t, opts)
	if third.info == stale || third.info.PID != os.Getpid() {
		t.Errorf("run file = %+v, want the file of the new daemon", third.info)
	}
	// The daemon writes the run file first and the log line after it, and
	// start returns as soon as it reads the run file.
	for deadline := time.Now().Add(waitLimit); !strings.Contains(logged.String(), "did not stop cleanly") && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(logged.String(), "did not stop cleanly") {
		t.Errorf("the log does not say that the run file was stale:\n%s", logged.String())
	}
	if sessionWorks(t, third.info.ControlAddr, token) {
		t.Error("the session still works after a daemon that did not stop cleanly")
	}
}

func TestAPortInUseIsReportedAfterTheRetry(t *testing.T) {
	lc := net.ListenConfig{Control: winsys.ControlExclusive}
	other, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	port := portOf(other.Addr().String())

	opts := testOptions(t)
	opts.ControlPort = &port
	clk := newFakeClock()
	err = run(callContext(t), opts, testSystem(clk))
	de := wantCode(t, err, CodePortInUse)
	if de.Detail["port"] != port || de.Detail["setting"] != "control.port" {
		t.Errorf("detail = %v, want the port %d and the setting control.port", de.Detail, port)
	}
	if want := int(bindRetryLimit / bindRetryStep); clk.count() != want {
		t.Errorf("the bind was tried after %d waits, want %d", clk.count(), want)
	}
	wantNoRunFile(t, opts.Layout)

	// A port that is freed during the retry is taken.
	clk = newFakeClock()
	clk.onSleep = func(n int) {
		if n == 2 {
			_ = other.Close()
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, opts, testSystem(clk)) }()
	waitForRunFile(t, opts.Layout, done)
	info, _ := client.ReadRunInfo(opts.Layout)
	if portOf(info.ControlAddr) != port {
		t.Errorf("control address = %s, want the port %d", info.ControlAddr, port)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run: %v", err)
	}
}

func TestSettingsWithProblemsAreRefusedBeforeTheLockAndTheBind(t *testing.T) {
	cases := map[string]struct {
		change func(*Options)
		code   string
	}{
		"a negative port": {func(o *Options) {
			n := -1
			o.ControlPort = &n
		}, config.CodePortOutOfRange},
		"two equal ports": {func(o *Options) {
			n := 41000
			o.ControlPort, o.GatewayPort = &n, &n
		}, config.CodePortsEqual},
		"control port 80 from a flag": {func(o *Options) {
			n := 80
			o.ControlPort = &n
		}, config.CodePortHTTPDefault},
		"gateway port 80 from a flag": {func(o *Options) {
			n := 80
			o.GatewayPort = &n
		}, config.CodePortHTTPDefault},
		"control port 80 in the config": {func(o *Options) {
			o.ControlPort = nil
			o.Config.Control.Port = 80
		}, config.CodePortHTTPDefault},
		"a zero flag does not hide port 80 in the config": {func(o *Options) {
			o.Config.Control.Port = 80
		}, config.CodePortHTTPDefault},
		"a problem in the config": {func(o *Options) {
			o.Config.Power.LidPolicy = "fold"
		}, config.CodeInvalidChoice},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			opts := testOptions(t)
			tc.change(&opts)
			err := Run(callContext(t), opts)
			de := wantCode(t, err, CodeInvalidConfig)
			if !strings.Contains(err.Error(), "["+tc.code+"]") {
				t.Errorf("message %q does not name the problem %s", err, tc.code)
			}
			if problems, _ := de.Detail["problems"].([]string); len(problems) == 0 {
				t.Errorf("detail = %v, want the problems", de.Detail)
			}
			// Without the home folder there is no lock and no run file, and
			// the listener comes after both.
			if _, err := os.Stat(opts.Layout.Home); err == nil {
				t.Error("Run made the home folder for settings that it refused")
			}
		})
	}
}

func TestLeftoverTemporaryFilesAreRemoved(t *testing.T) {
	opts := testOptions(t)
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	instance := filepath.Join(opts.Layout.InstancesDir(), "invented-instance")
	if err := os.MkdirAll(instance, 0o700); err != nil {
		t.Fatal(err)
	}
	var leftovers []string
	for _, dir := range []string{opts.Layout.Home, opts.Layout.RunDir(), opts.Layout.StateDir(), opts.Layout.RecipesDir(), instance} {
		path := filepath.Join(dir, "thing.json.spork-123456.tmp")
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
		leftovers = append(leftovers, path)
	}
	fresh := filepath.Join(opts.Layout.StateDir(), "fresh.json.spork-654321.tmp")
	if err := os.WriteFile(fresh, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	var logged syncBuffer
	opts.Logger = slog.New(slog.NewJSONHandler(&logged, nil))
	d := start(t, opts)
	for _, path := range leftovers {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s is still there", path)
		}
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("the fresh temporary file is gone: %v", err)
	}
	if !strings.Contains(logged.String(), `"count":5`) {
		t.Errorf("the log does not give the count 5:\n%s", logged.String())
	}
	if err := d.stop(t); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveStaleTempCleansTheInstanceFolders(t *testing.T) {
	layout := testOptions(t).Layout
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Minute)
	age := func(path string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("invented"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
		return path
	}
	instance := filepath.Join(layout.InstancesDir(), "invented-instance")
	stale := age(filepath.Join(instance, "fleet.key.spork-1.tmp"))
	kept := []string{
		filepath.Join(instance, "fleet.key"),
		filepath.Join(instance, "engine.log"),
	}
	for _, path := range kept {
		if err := os.WriteFile(path, []byte("invented"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sub := age(filepath.Join(instance, "sub", "x.spork-2.tmp"))
	direct := age(filepath.Join(layout.InstancesDir(), "y.spork-3.tmp"))

	if got := removeStaleTemp(layout); got != 1 {
		t.Errorf("removeStaleTemp = %d, want 1", got)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Errorf("%s is still there", stale)
	}
	for _, path := range append(kept, sub, direct) {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestRemoveStaleTempWithoutAnInstancesFolder(t *testing.T) {
	layout := testOptions(t).Layout
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(layout.InstancesDir()); err != nil {
		t.Fatal(err)
	}
	if got := removeStaleTemp(layout); got != 0 {
		t.Errorf("removeStaleTemp = %d, want 0", got)
	}
}

func TestAFailedServiceLeavesNoRunFileAndFreesTheLock(t *testing.T) {
	opts := testOptions(t)
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	// A folder in the place of the token file makes the control API fail.
	if err := os.Mkdir(opts.Layout.AdminTokenFile(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Run(callContext(t), opts); err == nil {
		t.Fatal("Run with a folder in the place of the token file: no error")
	}
	wantNoRunFile(t, opts.Layout)
	if err := os.Remove(opts.Layout.AdminTokenFile()); err != nil {
		t.Fatal(err)
	}
	d := start(t, opts)
	if err := d.stop(t); err != nil {
		t.Errorf("Run after the failure: %v", err)
	}
}

// An admin token file that cannot be read stops the start with its code. The
// folder in the place of the file makes the read fail on every system, and no
// test waits for it. Nothing is removed, and the next start after the folder
// is gone works.
func TestAnUnreadableAdminTokenStopsTheStart(t *testing.T) {
	opts := testOptions(t)
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(opts.Layout.AdminTokenFile(), 0o700); err != nil {
		t.Fatal(err)
	}

	err := Run(callContext(t), opts)
	de := wantCode(t, err, CodeStateUnreadable)
	if de.Detail["file"] != filepath.Join("run", "admin.token") {
		t.Errorf("detail = %v, want the token file in the home folder", de.Detail)
	}
	if strings.Contains(de.Message, opts.Layout.Home) {
		t.Errorf("message %q names the home folder", de.Message)
	}
	wantNoRunFile(t, opts.Layout)

	if err := os.Remove(opts.Layout.AdminTokenFile()); err != nil {
		t.Fatal(err)
	}
	d := start(t, opts)
	if err := d.stop(t); err != nil {
		t.Errorf("Run after the folder is gone: %v", err)
	}
}

// A state file of the fleet that cannot be read stops the start with its
// code. The folder in the place of the file makes the read fail on every
// system, and no test waits for it. Nothing is removed, and the next start
// after the folder is gone works.
func TestAnUnreadableFleetStateStopsTheStart(t *testing.T) {
	opts := testOptions(t)
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	stateFile := filepath.Join(opts.Layout.StateDir(), "fleet.json")
	if err := os.Mkdir(stateFile, 0o700); err != nil {
		t.Fatal(err)
	}
	instance := filepath.Join(opts.Layout.InstancesDir(), "i-kept0000")
	if err := os.MkdirAll(instance, 0o700); err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(instance, "fleet.key")
	if err := os.WriteFile(keyFile, []byte("a-pretend-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := Run(callContext(t), opts)
	de := wantCode(t, err, CodeStateUnreadable)
	if de.Detail["file"] != filepath.Join("state", "fleet.json") {
		t.Errorf("detail = %v, want the file in the home folder", de.Detail)
	}
	if strings.Contains(de.Message, opts.Layout.Home) {
		t.Errorf("message %q names the home folder", de.Message)
	}
	if _, err := os.Stat(keyFile); err != nil {
		t.Errorf("the key file of the instance is gone: %v", err)
	}
	wantNoRunFile(t, opts.Layout)

	if err := os.Remove(stateFile); err != nil {
		t.Fatal(err)
	}
	d := start(t, opts)
	if err := d.stop(t); err != nil {
		t.Errorf("Run after the state file was removed: %v", err)
	}
}

func TestTheLogRotatesAndHoldsNoSecret(t *testing.T) {
	opts := testOptions(t)
	opts.Config.Logs.MaxSizeMB = 1
	opts.Config.Logs.MaxFiles = 2
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(opts.Layout.LogsDir(), logFileName)
	// Fill the log to just under its limit, and leave rotated files that
	// the rotation must move on or remove.
	filler := bytes.Repeat([]byte("x"), 1<<20-10)
	if err := os.WriteFile(logPath, filler, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"1", "2"} {
		if err := os.WriteFile(logPath+"."+n, []byte("old "+n+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var console syncBuffer
	opts.Console = &console

	d := start(t, opts)
	c := newClient(t, opts.Layout)
	ctx := callContext(t)
	for range 5 {
		if _, err := c.Meta(ctx); err != nil {
			t.Fatal(err)
		}
	}
	nonce, err := c.Nonce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	token, err := os.ReadFile(opts.Layout.AdminTokenFile())
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if err := d.stop(t); err != nil {
		t.Fatal(err)
	}

	first, err := os.ReadFile(logPath + ".1")
	if err != nil {
		t.Fatalf("no rotated log: %v", err)
	}
	if !bytes.Equal(first, filler) {
		t.Errorf("daemon.log.1 holds %d bytes, want the %d bytes of the full log", len(first), len(filler))
	}
	if second, _ := os.ReadFile(logPath + ".2"); string(second) != "old 1\n" {
		t.Errorf("daemon.log.2 = %q, want the old first file", second)
	}
	if _, err := os.Stat(logPath + ".3"); err == nil {
		t.Error("daemon.log.3 exists, want two rotated files at most")
	}
	current, err := os.ReadFile(logPath)
	if err != nil || !strings.Contains(string(current), "the daemon is running") {
		t.Fatalf("the new log does not hold the start (%v):\n%s", err, current)
	}
	if !strings.Contains(console.String(), "the daemon is running") {
		t.Errorf("the console got no readable log:\n%s", console.String())
	}

	secrets := map[string]string{"the admin token": strings.TrimSpace(string(token)), "the login code": nonce.Nonce}
	for what, secret := range secrets {
		if secret == "" {
			t.Fatalf("%s is empty", what)
		}
		for name, text := range map[string]string{"daemon.log": string(current), "the console": console.String()} {
			if strings.Contains(text, secret) {
				t.Errorf("%s holds %s", name, what)
			}
		}
	}
}

func TestRotatingWriterKeepsTheSetNumberOfFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	w, err := openRotating(path, 10, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"aaaa\n", "bbbb\n", "cccc\n", "dddd\n", "eeee\n", "ffff\n", "gggggggggggggggg\n", "h\n"} {
		if _, err := w.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"x.log":   "h\n",
		"x.log.1": "gggggggggggggggg\n",
		"x.log.2": "eeee\nffff\n",
	}
	for name, content := range want {
		got, err := os.ReadFile(filepath.Join(filepath.Dir(path), name))
		if err != nil || string(got) != content {
			t.Errorf("%s = %q (%v), want %q", name, got, err, content)
		}
	}
	if _, err := os.Stat(path + ".3"); err == nil {
		t.Error("x.log.3 exists")
	}
	if _, err := w.Write([]byte("late\n")); err == nil {
		t.Error("a write after Close worked, want an error")
	}
}

// syncBuffer is a buffer that many goroutines can write.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A daemon that crashed left its run file, and another daemon holds the lock
// while it starts. The address of the dead daemon must not be reported: by
// now another program can hold it.
func TestAStaleRunFileBesideAHeldLockIsNotTrusted(t *testing.T) {
	opts := testOptions(t)
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	ended := endedProcess()
	stale := client.RunInfo{PID: ended.PID, Created: ended.Created, StartedAt: time.Unix(1000, 0).UTC(), ControlAddr: "127.0.0.1:1", Version: "0.0.1"}
	if err := client.WriteRunInfo(opts.Layout, stale); err != nil {
		t.Fatal(err)
	}
	unlock, err := winsys.LockFile(opts.Layout.DaemonLock())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unlock() }()

	clk := newFakeClock()
	err = run(callContext(t), opts, testSystem(clk))
	de := wantCode(t, err, CodeAlreadyRunning)
	if len(de.Detail) != 0 || strings.Contains(err.Error(), stale.ControlAddr) {
		t.Errorf("error = %v, detail %v: want no address, because the run file names a process that has ended", err, de.Detail)
	}
	if want := int(lockWait / lockRetryStep); clk.count() != want {
		t.Errorf("the daemon tried the lock after %d waits, want %d", clk.count(), want)
	}
}

// Ensure makes the home private before anything under it is read or made.
// When it fails, for example with the code home_unprotected, the daemon
// stops before the lock and before the admin token, and the problem reaches
// the caller as it is.
func TestAFailedEnsureStopsTheStartBeforeTheAdminToken(t *testing.T) {
	opts := testOptions(t)
	problem := config.Problem{Code: "home_unprotected", Message: "The home folder cannot be made private."}
	sys := testSystem(realClock{})
	sys.ensure = func(config.Layout) error { return problem }

	err := run(callContext(t), opts, sys)
	var got config.Problem
	if !errors.As(err, &got) || got != problem {
		t.Fatalf("error = %v, want the problem of Ensure as it is", err)
	}
	if _, err := os.Stat(opts.Layout.Home); err == nil {
		t.Error("the home folder exists: something under it was made after Ensure failed")
	}
	if _, err := os.Stat(opts.Layout.AdminTokenFile()); err == nil {
		t.Error("the admin token file exists")
	}
}

const (
	// childEnv makes TestChildProcess wait, as an engine that the daemon
	// started would.
	childEnv = "SPORK_DAEMON_TEST_CHILD"
	childRun = "-test.run=^TestChildProcess$"
)

// TestChildProcess is not a test. With childEnv set, it is a process that
// waits for a minute and ends.
func TestChildProcess(t *testing.T) {
	if os.Getenv(childEnv) == "" {
		return
	}
	time.Sleep(time.Minute)
	os.Exit(3)
}

// An engine that the daemon's process starts outlives the daemon. It must
// not hold the lock or the control listener then, or no new daemon could
// start while the engine runs.
func TestAChildOfTheDaemonHoldsNeitherTheLockNorTheListener(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("proc starts processes on Windows and Linux only")
	}
	opts := testOptions(t)
	d := start(t, opts)

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	procs := proc.New(nil)
	ctx := callContext(t)
	child, err := procs.Start(ctx, proc.Spec{
		Program: exe,
		Args:    []string{childRun},
		Env:     []string{childEnv + "=1", "SYSTEMROOT=" + os.Getenv("SYSTEMROOT")},
		LogFile: filepath.Join(t.TempDir(), "child.log"),
	})
	if err != nil {
		t.Fatalf("start a child: %v", err)
	}
	t.Cleanup(func() {
		if err := procs.Stop(context.Background(), child, proc.StopOptions{}); err != nil {
			t.Errorf("end the child: %v", err)
		}
	})

	if err := d.stop(t); err != nil {
		t.Fatal(err)
	}
	if !procs.Alive(child) {
		t.Fatal("the child ended with the daemon, so the test shows nothing")
	}
	unlock, err := winsys.LockFile(opts.Layout.DaemonLock())
	if err != nil {
		t.Errorf("lock the home while the child runs: %v", err)
	} else {
		_ = unlock()
	}
	lc := net.ListenConfig{Control: winsys.ControlExclusive}
	ln, err := lc.Listen(ctx, "tcp", d.info.ControlAddr)
	if err != nil {
		t.Errorf("bind %s while the child runs: %v", d.info.ControlAddr, err)
	} else {
		_ = ln.Close()
	}
}

// A start that fails after it found a stale run file leaves the file, the
// mark of the unclean stop, and does not log that it replaced it.
func TestAFailedStartKeepsAStaleRunFile(t *testing.T) {
	lc := net.ListenConfig{Control: winsys.ControlExclusive}
	other, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	port := portOf(other.Addr().String())

	opts := testOptions(t)
	opts.ControlPort = &port
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	ended := endedProcess()
	stale := client.RunInfo{PID: ended.PID, Created: ended.Created, StartedAt: time.Unix(1000, 0).UTC(), ControlAddr: "127.0.0.1:1", Version: "0.0.1"}
	if err := client.WriteRunInfo(opts.Layout, stale); err != nil {
		t.Fatal(err)
	}
	var logged syncBuffer
	opts.Logger = slog.New(slog.NewJSONHandler(&logged, nil))

	wantCode(t, run(callContext(t), opts, testSystem(newFakeClock())), CodePortInUse)
	if info, err := client.ReadRunInfo(opts.Layout); err != nil || info != stale {
		t.Errorf("run file = %+v (%v), want the stale file as it was", info, err)
	}
	if strings.Contains(logged.String(), "replaced") {
		t.Errorf("the log says that the run file was replaced:\n%s", logged.String())
	}
}

// TestTheRunFileNamesTheBoot: the run file holds the boot ID that the system gives.
// A system that cannot give one is not a failure: the daemon runs without the field.
func TestTheRunFileNamesTheBoot(t *testing.T) {
	want, err := proc.BootID()
	if err != nil {
		t.Skipf("the boot ID of this system is not readable: %v", err)
	}
	tests := []struct {
		name     string
		boot     func() (string, error)
		wantBoot string
	}{
		{"the boot ID of the system", func() (string, error) { return want, nil }, want},
		{"no boot ID", func() (string, error) { return "", errors.New("the boot ID file is missing") }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := testOptions(t)
			sys := realSystem()
			sys.checkUpdates = false
			sys.boot = tt.boot
			d := startWith(t, opts, sys)
			if d.info.Boot != tt.wantBoot {
				t.Errorf("run file boot = %q, want %q", d.info.Boot, tt.wantBoot)
			}
			if err := d.stop(t); err != nil {
				t.Fatalf("Run after the cancel: %v", err)
			}
		})
	}
}
