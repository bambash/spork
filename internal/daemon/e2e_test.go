package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/proc"
)

// TestMain makes the test program stand in for the Spork program, as in the
// tests of the fleet: the fleet starts the program with the hidden command
// of the fake engine, and with the hidden command of the stop helper. The
// test of the process checks starts it with wait-stdin, which runs until its
// standard input closes.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case fake.Command:
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			code := fake.Main(ctx, os.Args[2:], os.Stderr)
			stop()
			os.Exit(code)
		case "proc-signal":
			pid, err := strconv.Atoi(os.Args[len(os.Args)-1])
			if err != nil || proc.SendBreak(pid) != nil {
				os.Exit(1)
			}
			os.Exit(0)
		case "wait-stdin":
			_, _ = io.Copy(io.Discard, os.Stdin)
			os.Exit(0)
		}
	}
	os.Exit(m.Run())
}

// freePort returns a port that the system chose and that is free now.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// engineRangeSize is the number of ports that a test gives the engines. The
// system can give one port to another listener at once, so a range of one
// port can be taken before an engine asks for it.
const engineRangeSize = 8

// engineRange returns the first and the last port of a range of free ports
// for the engines of a test. A test sets the range in the configuration. It
// reads the port of an engine from the instance, not from the range.
func engineRange(t *testing.T) (int, int) {
	t.Helper()
	first := freePortRange(t, engineRangeSize)
	return first, first + engineRangeSize - 1
}

// control sends one request to the control API of the running daemon.
type control struct {
	t     *testing.T
	base  string
	host  string
	token string
	http  *http.Client
}

func (a *control) do(method, path, body, token string) (int, string) {
	a.t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, a.base+path, reader)
	if err != nil {
		a.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Origin", a.base)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := a.http.Do(req)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

func (a *control) json(method, path, body string, want int, out any) {
	a.t.Helper()
	status, data := a.do(method, path, body, a.token)
	if status != want {
		a.t.Fatalf("%s %s: status = %d, want %d: %s", method, path, status, want, data)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(data), out); err != nil {
			a.t.Fatalf("%s %s: decode %q: %v", method, path, data, err)
		}
	}
}

// chat sends a chat request and returns the status and the body. A stream
// is read to its end.
func chat(t *testing.T, url, token, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Origin", "http://"+req.URL.Host)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil}}).Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read the answer of %s: %v", url, err)
	}
	return resp.StatusCode, string(data)
}

// processExists reports whether the system still holds a process with the
// ID. That outlasts the end of the process: on Windows while a handle to it
// is open, and on Linux until its parent waits for it. Use it to wait, with
// a deadline, for a process to go. To check at one moment that a process
// has ended, use processIdentity and proc.Manager.Alive.
func processExists(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	defer p.Release()
	if runtime.GOOS == "windows" {
		// FindProcess opens the process. The open fails only when no handle
		// keeps the process object in the system.
		return true
	}
	return p.Signal(syscall.Signal(0)) == nil
}

// processIdentity returns the identity of the running process pid. Alive with
// that identity asks what the stop of the fleet asks: whether the process has
// ended. A process that has ended reads as ended also while a handle or its
// parent keeps it in the system, and so does an ID that a new process took.
func processIdentity(t *testing.T, pid int) proc.Identity {
	t.Helper()
	infos, err := proc.New(nil).Processes()
	if err != nil {
		t.Fatalf("list the processes: %v", err)
	}
	for _, info := range infos {
		if info.ID.PID == pid {
			return info.ID
		}
	}
	t.Fatalf("the process %d does not run", pid)
	return proc.Identity{}
}

// The demo runs end to end: the daemon starts a demo model as a real engine
// process, the gateway and the workbench route answer a chat from it, and
// the daemon leaves no engine behind.
func TestDemoServesAChatEndToEnd(t *testing.T) {
	opts := testOptions(t)
	// With load on demand, the gateway would load the stopped model again.
	// This test checks the answer of a gateway without a model.
	opts.Config.Gateway.LoadOnDemand = false
	opts.Demo = true
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = engineRange(t)
	r := start(t, opts)

	a := &control{t: t, base: "http://" + r.info.ControlAddr, host: r.info.ControlAddr, http: &http.Client{Transport: &http.Transport{Proxy: nil}}}
	tokenFile, err := os.ReadFile(opts.Layout.AdminTokenFile())
	if err != nil {
		t.Fatal(err)
	}
	a.token = strings.TrimSpace(string(tokenFile))

	var models apitypes.ModelsResponse
	a.json(http.MethodGet, "/api/v1/models", "", http.StatusOK, &models)
	if len(models.Models) == 0 || !models.Models[0].Demo {
		t.Fatalf("models = %+v, want the demo models", models)
	}
	model := models.Models[0]

	// The settings of the demo engine. A value out of range starts nothing.
	var settings apitypes.ModelSettingsResponse
	a.json(http.MethodGet, "/api/v1/models/"+model.ID+"/settings", "", http.StatusOK, &settings)
	if settings.ContextKey != "context" || len(settings.Settings) == 0 {
		t.Fatalf("settings = %+v, want the schema of the fake engine", settings)
	}
	status, refused := a.do(http.MethodPost, "/api/v1/fleet/instances",
		fmt.Sprintf(`{"model":%q,"options":{"context":1}}`, model.ID), a.token)
	if status != http.StatusBadRequest || !strings.Contains(refused, `"option_value_invalid"`) || !strings.Contains(refused, `"key":"context"`) {
		t.Fatalf("a start with a context of 1 token: %d %s, want 400 option_value_invalid for the key context", status, refused)
	}
	var none apitypes.FleetResponse
	a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &none)
	if len(none.Instances) != 0 {
		t.Fatalf("a refused start left %d instances", len(none.Instances))
	}

	var started apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances", fmt.Sprintf(`{"model":%q,"options":{"load-time":0.5}}`, model.ID), http.StatusAccepted, &started)
	var ready apitypes.Instance
	deadline := time.Now().Add(60 * time.Second)
	for {
		var list apitypes.FleetResponse
		a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
		for _, in := range list.Instances {
			if in.ID == started.ID {
				ready = in
			}
		}
		if ready.State == apitypes.InstanceReady {
			break
		}
		if ready.State == apitypes.InstanceFailed || time.Now().After(deadline) {
			t.Fatalf("the instance did not get ready: %+v", ready)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if ready.PID == 0 {
		t.Fatal("the instance has no process ID")
	}
	pid := ready.PID
	t.Cleanup(func() {
		// A failed test must not leave an engine.
		if p, err := os.FindProcess(pid); err == nil && processExists(pid) {
			_ = p.Kill()
		}
	})
	if got, ok := ready.Settings["load-time"].(float64); !ok || got != 0.5 {
		t.Errorf("settings = %v, want load-time 0.5", ready.Settings)
	}
	engineKey, err := os.ReadFile(filepath.Join(opts.Layout.InstancesDir(), started.ID, engine.KeyFileName))
	if err != nil {
		t.Fatalf("read the engine key: %v", err)
	}
	switch {
	case !strings.Contains(ready.CommandLine, "--load-time 0.5"):
		t.Error("the command line does not hold the setting of the start")
	case strings.Contains(ready.CommandLine, strings.TrimSpace(string(engineKey))):
		t.Error("the command line holds the engine key")
	case strings.Contains(ready.CommandLine, a.token):
		t.Error("the command line holds the admin token")
	}

	gateway := "http://" + r.info.GatewayAddr + "/v1/chat/completions"
	body := func(stream bool) string {
		return fmt.Sprintf(`{"model":%q,"stream":%v,"max_tokens":8,"messages":[{"role":"user","content":"hello"}]}`, ready.ServedName, stream)
	}

	status, out := chat(t, gateway, "", body(false))
	var reply struct {
		Choices []struct {
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
	}
	if status != http.StatusOK || json.Unmarshal([]byte(out), &reply) != nil || len(reply.Choices) == 0 || reply.Choices[0].Message.Content == "" {
		t.Fatalf("gateway, plain: status = %d, body = %s", status, out)
	}

	status, out = chat(t, gateway, "", body(true))
	if status != http.StatusOK || !strings.Contains(out, "data: ") || !strings.Contains(out, "data: [DONE]") {
		t.Fatalf("gateway, streamed: status = %d, body = %s", status, out)
	}

	// The workbench route, with a session.
	var nonce apitypes.NonceResponse
	a.json(http.MethodPost, "/api/v1/auth/nonce", "", http.StatusOK, &nonce)
	var session apitypes.SessionResponse
	a.json(http.MethodPost, "/api/v1/auth/session", fmt.Sprintf(`{"code":%q}`, nonce.Nonce), http.StatusOK, &session)
	workbench := a.base + "/api/v1/chat/completions"
	credential, ok := credentialOf(t, a.host, session.Token)
	if !ok {
		t.Fatal("the ping gives no run for the session")
	}
	for _, stream := range []bool{false, true} {
		status, out = chat(t, workbench, credential, body(stream))
		if status != http.StatusOK || len(out) < 40 {
			t.Fatalf("workbench route, stream %v: status = %d, body = %s", stream, status, out)
		}
		if stream {
			sc := bufio.NewScanner(strings.NewReader(out))
			data := 0
			for sc.Scan() {
				if strings.HasPrefix(sc.Text(), "data: ") {
					data++
				}
			}
			if data < 2 {
				t.Errorf("the workbench stream has %d events: %s", data, out)
			}
		}
	}

	// Stop the instance: the gateway then has no model.
	first := started.ID
	a.json(http.MethodDelete, "/api/v1/fleet/instances/"+started.ID, "", http.StatusAccepted, nil)
	deadline = time.Now().Add(30 * time.Second)
	for processExists(pid) {
		if time.Now().After(deadline) {
			t.Fatal("the engine process still runs after the stop of the instance")
		}
		time.Sleep(50 * time.Millisecond)
	}
	for {
		var list apitypes.FleetResponse
		a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
		stopped := false
		for _, in := range list.Instances {
			stopped = stopped || in.ID == first && in.State == apitypes.InstanceStopped
		}
		if stopped {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the instance did not reach the state stopped")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if status, out = chat(t, gateway, "", body(false)); status != http.StatusServiceUnavailable {
		t.Errorf("gateway after the stop: status = %d, want 503: %s", status, out)
	}

	// Start again and leave the instance running: the shutdown of the daemon
	// must stop it.
	a.json(http.MethodPost, "/api/v1/fleet/instances", fmt.Sprintf(`{"model":%q}`, model.ID), http.StatusAccepted, &started)
	var second apitypes.Instance
	for second.PID == 0 {
		var list apitypes.FleetResponse
		a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
		for _, in := range list.Instances {
			if in.ID == started.ID {
				second = in
			}
		}
		if time.Now().After(deadline.Add(60 * time.Second)) {
			t.Fatal("the second instance has no process")
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Cleanup(func() {
		if p, err := os.FindProcess(second.PID); err == nil && processExists(second.PID) {
			_ = p.Kill()
		}
	})
	secondID := processIdentity(t, second.PID)
	a.json(http.MethodPost, "/api/v1/daemon/stop", "", http.StatusAccepted, nil)
	if err := r.wait(t); err != nil {
		t.Fatalf("Run returned %v", err)
	}
	// Run returns after the fleet has seen the engine end. The system can
	// keep the process object a moment longer while a handle to it is open,
	// so the check asks whether the process has ended, at once and with no
	// wait: a wait would hide a stop that ends the engine after Run returns.
	if proc.New(nil).Alive(secondID) {
		t.Error("an engine process is left after the daemon stopped")
	}
}

// TestDemoLoadsAModelOnDemand checks the load on demand of the gateway: with
// nothing loaded, a chat request for a demo model loads it.
func TestDemoLoadsAModelOnDemand(t *testing.T) {
	opts := testOptions(t)
	opts.Demo = true
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = engineRange(t)
	r := start(t, opts)

	a := &control{t: t, base: "http://" + r.info.ControlAddr, host: r.info.ControlAddr, http: &http.Client{Transport: &http.Transport{Proxy: nil}}}
	tokenFile, err := os.ReadFile(opts.Layout.AdminTokenFile())
	if err != nil {
		t.Fatal(err)
	}
	a.token = strings.TrimSpace(string(tokenFile))

	var models apitypes.ModelsResponse
	a.json(http.MethodGet, "/api/v1/models", "", http.StatusOK, &models)
	if len(models.Models) == 0 {
		t.Fatal("no demo models")
	}
	model := models.Models[0]

	gateway := "http://" + r.info.GatewayAddr + "/v1/chat/completions"
	body := fmt.Sprintf(`{"model":%q,"max_tokens":8,"messages":[{"role":"user","content":"hello"}]}`, model.ID)
	if status, out := chat(t, gateway, "", body); status != http.StatusOK {
		t.Fatalf("gateway with nothing loaded: status = %d, want 200: %s", status, out)
	}

	var fleet apitypes.FleetResponse
	a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &fleet)
	ready := 0
	for _, in := range fleet.Instances {
		if in.Model == model.ID && in.State == apitypes.InstanceReady {
			ready++
		}
	}
	if len(fleet.Instances) != 1 || ready != 1 {
		t.Errorf("fleet = %+v, want one instance of %s in the state ready", fleet.Instances, model.ID)
	}
}

// Acceptance: a daemon restart keeps the demo model serving. The first
// daemon stops and leaves the ready engine running. The second one takes it
// over, and its gateway answers from that engine. Load on demand is off, so
// the answer cannot come from a new load.
func TestDemoKeepsTheModelServingAcrossARestart(t *testing.T) {
	opts := testOptions(t)
	opts.Demo = true
	opts.StopEngines = false
	opts.Config.Gateway.LoadOnDemand = false
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = engineRange(t)
	// A demo daemon restores no state and stops its engines at its end.
	// Only a test system lets it take over, to test the take-over.
	sys := realSystem()
	sys.checkUpdates = false
	sys.demoTakesOver = true

	first := startWith(t, opts, sys)
	ready := startReady(t, newControl(t, first))
	if err := first.stop(t); err != nil {
		t.Fatalf("the first daemon: Run returned %v", err)
	}
	if !processExists(ready.PID) {
		t.Fatal("the engine ended with the daemon")
	}

	second := startWith(t, opts, sys)
	b := newControl(t, second)
	var list apitypes.FleetResponse
	b.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
	if len(list.Instances) != 1 || list.Instances[0].ID != ready.ID ||
		list.Instances[0].State != apitypes.InstanceReady || list.Instances[0].PID != ready.PID {
		t.Fatalf("the fleet of the second daemon = %+v, want the instance %s ready", list.Instances, ready.ID)
	}
	body := fmt.Sprintf(`{"model":%q,"stream":false,"max_tokens":8,"messages":[{"role":"user","content":"hello"}]}`, ready.ServedName)
	if status, out := chat(t, "http://"+second.info.GatewayAddr+"/v1/chat/completions", "", body); status != http.StatusOK {
		t.Fatalf("chat through the second daemon: status = %d: %s", status, out)
	}

	// A stop in the second daemon ends the engine. Both daemons run in the
	// test process, so the test process stays the parent of the engine, and
	// no daemon collects the engine after its end. Alive sees the end of a
	// process that its parent has not collected.
	engine := processIdentity(t, ready.PID)
	procs := proc.New(nil)
	b.json(http.MethodDelete, "/api/v1/fleet/instances/"+ready.ID, "", http.StatusAccepted, nil)
	deadline := time.Now().Add(30 * time.Second)
	for procs.Alive(engine) {
		if time.Now().After(deadline) {
			t.Fatal("the engine still runs after the stop of the instance")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A start that cannot read the state file is refused, and the engine that runs
// stays. When the file can be read again, the next start takes the engine over
// and reports the instance ready. The file is made unreadable with a folder in
// its place, because the read fails on every system.
func TestAnUnreadableStateKeepsTheEngineForTheNextStart(t *testing.T) {
	opts := testOptions(t)
	opts.Demo = true
	opts.StopEngines = false
	opts.Config.Gateway.LoadOnDemand = false
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = engineRange(t)
	sys := realSystem()
	sys.checkUpdates = false
	sys.demoTakesOver = true

	first := startWith(t, opts, sys)
	ready := startReady(t, newControl(t, first))
	if err := first.stop(t); err != nil {
		t.Fatalf("the first daemon: Run returned %v", err)
	}
	identity := processIdentity(t, ready.PID)

	statePath := filepath.Join(opts.Layout.StateDir(), "fleet.json")
	saved, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(opts.Layout.InstancesDir(), ready.ID, "fleet.key")
	kept := statePath + ".kept"
	if err := os.Rename(statePath, kept); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(statePath, 0o700); err != nil {
		t.Fatal(err)
	}

	err = run(callContext(t), opts, sys)
	wantCode(t, err, CodeStateUnreadable)
	wantNoRunFile(t, opts.Layout)
	if got, err := os.ReadFile(kept); err != nil || string(got) != string(saved) {
		t.Errorf("the state file changed during the refused start: %v", err)
	}
	if _, err := os.Stat(keyFile); err != nil {
		t.Errorf("the key file of the instance is gone after the refused start: %v", err)
	}
	if !processExists(ready.PID) {
		t.Fatal("the engine ended with the refused start")
	}

	// The file can be read again: the folder goes, and the file comes back.
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(kept, statePath); err != nil {
		t.Fatal(err)
	}

	second := startWith(t, opts, sys)
	b := newControl(t, second)
	var list apitypes.FleetResponse
	b.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
	if len(list.Instances) != 1 || list.Instances[0].ID != ready.ID ||
		list.Instances[0].State != apitypes.InstanceReady || list.Instances[0].PID != ready.PID {
		t.Fatalf("the fleet of the next start = %+v, want the instance %s ready", list.Instances, ready.ID)
	}

	// Stop the engine, as the restart test does, and wait for its end.
	procs := proc.New(nil)
	b.json(http.MethodDelete, "/api/v1/fleet/instances/"+ready.ID, "", http.StatusAccepted, nil)
	deadline := time.Now().Add(30 * time.Second)
	for procs.Alive(identity) {
		if time.Now().After(deadline) {
			t.Fatal("the engine still runs after the stop of the instance")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// The saved launch settings of a model outlive the daemon, and the settings
// route reports them and what a start with no settings sends.
func TestDemoKeepsTheSavedSettingsOfAModelAcrossARestart(t *testing.T) {
	opts := testOptions(t)
	opts.Demo = true
	opts.Config.Gateway.LoadOnDemand = false

	first := start(t, opts)
	a := newControl(t, first)
	var models apitypes.ModelsResponse
	a.json(http.MethodGet, "/api/v1/models", "", http.StatusOK, &models)
	if len(models.Models) == 0 {
		t.Fatal("no demo model")
	}
	path := "/api/v1/models/" + models.Models[0].ID + "/settings"
	var saved apitypes.ModelSettingsResponse
	a.json(http.MethodPut, path, `{"options":{"load-time":0.5}}`, http.StatusOK, &saved)
	if saved.Saved["load-time"] != 0.5 {
		t.Fatalf("the answer of the save = %+v, want load-time 0.5", saved.Saved)
	}
	if err := first.stop(t); err != nil {
		t.Fatalf("the first daemon: Run returned %v", err)
	}

	second := start(t, opts)
	b := newControl(t, second)
	var again apitypes.ModelSettingsResponse
	b.json(http.MethodGet, path, "", http.StatusOK, &again)
	if again.Saved["load-time"] != 0.5 || len(again.SavedProblems) != 0 {
		t.Fatalf("the settings after the restart = %+v, want load-time 0.5 and no problem", again)
	}
	want := apitypes.EffectiveSetting{Key: "load-time", Value: 0.5, Source: apitypes.SettingSourceSaved}
	if !slices.Contains(again.Effective, want) {
		t.Errorf("effective = %+v, want %+v", again.Effective, want)
	}
	// A new value: decoding into again would keep the map of the GET above.
	var cleared apitypes.ModelSettingsResponse
	b.json(http.MethodDelete, path, "", http.StatusOK, &cleared)
	if len(cleared.Saved) != 0 {
		t.Errorf("saved after the clear = %v, want none", cleared.Saved)
	}
}

// demoServing starts a demo daemon with load on demand off and one ready
// instance of the first demo model, which writes speed tokens a second.
func demoServing(t *testing.T, speed float64) (*running, *control, apitypes.Instance) {
	t.Helper()
	return demoServingPorts(t, speed, engineRangeSize)
}

// demoServingPorts is demoServing with a range of ports of the given size. A
// replacement needs two free ports, because the fleet picks the port of the
// new model while the old model still runs. The test holds the range until the
// daemon listens, so the listeners of the daemon take none of it.
func demoServingPorts(t *testing.T, speed float64, ports int) (*running, *control, apitypes.Instance) {
	t.Helper()
	opts := testOptions(t)
	opts.Demo = true
	opts.Config.Gateway.LoadOnDemand = false
	engines := holdPortRange(t, ports)
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = engines.first, engines.last
	r := start(t, opts)
	for _, addr := range []string{r.info.ControlAddr, r.info.GatewayAddr} {
		if p := portOf(addr); p >= engines.first && p <= engines.last {
			t.Fatalf("the daemon listens on %s, inside the engine range %d to %d", addr, engines.first, engines.last)
		}
	}
	engines.release()
	a := &control{t: t, base: "http://" + r.info.ControlAddr, host: r.info.ControlAddr, http: &http.Client{Transport: &http.Transport{Proxy: nil}}}
	tokenFile, err := os.ReadFile(opts.Layout.AdminTokenFile())
	if err != nil {
		t.Fatal(err)
	}
	a.token = strings.TrimSpace(string(tokenFile))
	var models apitypes.ModelsResponse
	a.json(http.MethodGet, "/api/v1/models", "", http.StatusOK, &models)
	var started apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances",
		fmt.Sprintf(`{"model":%q,"options":{"load-time":0.1,"speed":%v}}`, models.Models[0].ID, speed), http.StatusAccepted, &started)
	deadline := time.Now().Add(60 * time.Second)
	for {
		in := fleetInstance(a, started.ID)
		if in.State == apitypes.InstanceReady {
			return r, a, in
		}
		if in.State == apitypes.InstanceFailed || time.Now().After(deadline) {
			t.Fatalf("the instance did not get ready: %+v", in)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// fleetInstance returns the instance with the ID from the fleet list.
func fleetInstance(a *control, id string) apitypes.Instance {
	var list apitypes.FleetResponse
	a.json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
	for _, in := range list.Instances {
		if in.ID == id {
			return in
		}
	}
	return apitypes.Instance{}
}

// openGatewayStream sends a streamed chat to the gateway and returns its
// body after the first data line.
func openGatewayStream(t *testing.T, r *running, served string, maxTokens int) (*http.Response, *bufio.Reader) {
	t.Helper()
	body := fmt.Sprintf(`{"model":%q,"stream":true,"max_tokens":%d,"messages":[{"role":"user","content":"hello"}]}`, served, maxTokens)
	req, err := http.NewRequest(http.MethodPost, "http://"+r.info.GatewayAddr+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Transport: &http.Transport{Proxy: nil}}).Do(req)
	if err != nil {
		t.Fatalf("open the stream: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream: status %d, want 200", resp.StatusCode)
	}
	br := bufio.NewReader(resp.Body)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read the stream: %v", err)
		}
		if strings.HasPrefix(line, "data: ") {
			return resp, br
		}
	}
}

// TestDemoStopWaitsForAReplyInFlight: a stop with a wait lets a reply that
// runs end whole, and the daemon stops after it.
func TestDemoStopWaitsForAReplyInFlight(t *testing.T) {
	r, a, in := demoServing(t, 10)
	_, br := openGatewayStream(t, r, in.ServedName, 20)
	var answer apitypes.DaemonStopAnswer
	a.json(http.MethodPost, "/api/v1/daemon/stop", `{"wait_seconds":60}`, http.StatusAccepted, &answer)
	if answer != (apitypes.DaemonStopAnswer{InFlight: 1, WaitSeconds: 60}) {
		t.Fatalf("answer = %+v, want 1 in flight and a wait of 60", answer)
	}
	rest, err := io.ReadAll(br)
	if err != nil {
		t.Fatalf("read the rest of the stream: %v", err)
	}
	if !strings.Contains(string(rest), "data: [DONE]") || strings.Contains(string(rest), "gateway_stopping") {
		t.Errorf("the rest of the stream = %q, want the whole reply", rest)
	}
	if err := r.wait(t); err != nil {
		t.Fatal(err)
	}
}

// TestDemoASecondStopCutsAReplyWithAnErrorEvent: a second stop cuts the
// reply in flight with an error event, and refuses new requests while it
// runs.
func TestDemoASecondStopCutsAReplyWithAnErrorEvent(t *testing.T) {
	r, a, in := demoServing(t, 2)
	_, br := openGatewayStream(t, r, in.ServedName, 200)
	deadline := time.Now().Add(5 * time.Second)
	for fleetInstance(a, in.ID).InFlight != 1 {
		if time.Now().After(deadline) {
			t.Fatal("the fleet does not count the reply in flight")
		}
		time.Sleep(50 * time.Millisecond)
	}
	var first apitypes.DaemonStopAnswer
	a.json(http.MethodPost, "/api/v1/daemon/stop", `{"wait_seconds":600}`, http.StatusAccepted, &first)
	if first != (apitypes.DaemonStopAnswer{InFlight: 1, WaitSeconds: 600}) {
		t.Fatalf("first stop = %+v, want 1 in flight and a wait of 600", first)
	}
	gatewayURL := "http://" + r.info.GatewayAddr
	plain := fmt.Sprintf(`{"model":%q,"stream":false,"max_tokens":4,"messages":[{"role":"user","content":"hello"}]}`, in.ServedName)
	status, refused := chat(t, gatewayURL+"/v1/chat/completions", "", plain)
	if status != http.StatusServiceUnavailable || !strings.Contains(refused, `"code":"gateway_stopping"`) {
		t.Errorf("a request while the stop waits: %d %s, want 503 gateway_stopping", status, refused)
	}
	for _, path := range []string{"/health", "/v1/models"} {
		resp, err := (&http.Client{Transport: &http.Transport{Proxy: nil}}).Get(gatewayURL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s while the stop waits: status %d, want 200", path, resp.StatusCode)
		}
	}
	var second apitypes.DaemonStopAnswer
	a.json(http.MethodPost, "/api/v1/daemon/stop", "", http.StatusAccepted, &second)
	if second.WaitSeconds != 0 {
		t.Errorf("second stop = %+v, want no wait", second)
	}
	rest, err := io.ReadAll(br)
	if err != nil {
		t.Fatalf("read the rest of the stream: %v", err)
	}
	if !strings.Contains(string(rest), `"code":"gateway_stopping"`) || strings.Contains(string(rest), "[DONE]") {
		t.Errorf("the rest of the stream = %q, want an error event with the code gateway_stopping and no end", rest)
	}
	if err := r.wait(t); err != nil {
		t.Fatal(err)
	}
}

// TestAliveSeesTheEndOfAProcessThatTheSystemStillHolds: a child that has
// ended reads as ended to Alive while the test still holds it, through its
// handle on Windows and as an unreaped child on Linux. processExists still
// finds it then. So the last check of the end-to-end test uses Alive, and
// processExists serves only waits with a deadline.
func TestAliveSeesTheEndOfAProcessThatTheSystemStillHolds(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	stdin, feed, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer feed.Close()
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		stdin.Close()
		t.Fatal(err)
	}
	child, err := os.StartProcess(exe, []string{exe, "wait-stdin"}, &os.ProcAttr{Files: []*os.File{stdin, null, null}})
	// The child has its own copies of the files.
	stdin.Close()
	null.Close()
	if err != nil {
		t.Fatalf("start the child: %v", err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = child.Kill()
			_, _ = child.Wait()
		}
	})

	procs := proc.New(nil)
	id := processIdentity(t, child.Pid)
	if !procs.Alive(id) {
		t.Fatal("Alive reports false for a child that runs")
	}
	// The child ends when its input closes. The test does not wait for it,
	// so the system keeps it.
	feed.Close()
	deadline := time.Now().Add(waitLimit)
	for procs.Alive(id) {
		if time.Now().After(deadline) {
			t.Fatal("the child did not end after its input closed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !processExists(child.Pid) {
		t.Error("processExists does not find a child that has ended and that the test has not waited for")
	}
	waited = true
	if _, err := child.Wait(); err != nil {
		t.Errorf("wait for the child: %v", err)
	}
}
