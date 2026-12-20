package daemon

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/proc"
)

// writeSavedFleet writes a saved fleet state that names the process as the
// ready engine of an instance of the fake engine, as a daemon that stopped
// leaves it. A daemon that restored it would take the process over or end
// it.
func writeSavedFleet(t *testing.T, path string, id proc.Identity, program string) string {
	t.Helper()
	state := fmt.Sprintf(`{"version":1,"instances":[{"instance":{"id":"i-k3v9x2ab","engine":"fake","model":"demo-mirepoix-9b",`+
		`"state":"ready","port":40123,"pid":%d,"started_at":"2026-01-02T03:04:05Z"},"process":{"pid":%d,"created":"%d"},`+
		`"from_start":true,"program":%q,"stop":{"grace":5000000000},"log_file":"","dir":"","files":[]}]}`,
		id.PID, id.PID, id.Created, program)
	if err := os.WriteFile(path, []byte(state), 0o600); err != nil {
		t.Fatalf("write the saved fleet state: %v", err)
	}
	return state
}

// A demo daemon restores no saved fleet state. The state names a live
// process that the test started; the demo neither lists it nor ends it, and
// it leaves the state file as it is.
func TestADemoDaemonRestoresNoSavedFleet(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("proc starts processes on Windows and Linux only")
	}
	opts := testOptions(t)
	opts.Demo = true
	opts.StopEngines = false
	if err := opts.Layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	procs := proc.New(nil)
	child, err := procs.Start(callContext(t), proc.Spec{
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
	statePath := filepath.Join(opts.Layout.StateDir(), "fleet.json")
	saved := writeSavedFleet(t, statePath, child, filepath.Base(exe))

	r := start(t, opts)
	var list apitypes.FleetResponse
	newControl(t, r).json(http.MethodGet, "/api/v1/fleet", "", http.StatusOK, &list)
	if len(list.Instances) != 0 {
		t.Errorf("the fleet of the demo daemon = %+v, want no instance", list.Instances)
	}
	if err := r.stop(t); err != nil {
		t.Fatalf("Run returned %v", err)
	}
	if !procs.Alive(child) {
		t.Error("the demo daemon ended a process that it did not start")
	}
	data, err := os.ReadFile(statePath)
	if err != nil || string(data) != saved {
		t.Errorf("the state file after the demo = %q (%v), want it as it was", data, err)
	}
}

// A demo daemon stops the engines that it started when it stops, also
// without StopEngines: nothing of a demo outlives its home folder.
func TestADemoDaemonStopsItsEnginesWhenItStops(t *testing.T) {
	opts := testOptions(t)
	opts.Demo = true
	opts.StopEngines = false
	opts.Config.Gateway.LoadOnDemand = false
	port := freePort(t)
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = port, port

	r := start(t, opts)
	ready := startReady(t, newControl(t, r))
	if err := r.stop(t); err != nil {
		t.Fatalf("Run returned %v", err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for processExists(ready.PID) {
		if time.Now().After(deadline) {
			t.Fatal("the engine of the demo daemon still runs after the daemon stopped")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Ready gets the run file of the daemon, once the daemon serves.
func TestReadyGetsTheRunFile(t *testing.T) {
	opts := testOptions(t)
	got := make(chan client.RunInfo, 1)
	opts.Ready = func(_ context.Context, info client.RunInfo) { got <- info }
	r := start(t, opts)
	select {
	case info := <-got:
		if info.ControlAddr != r.info.ControlAddr || info.GatewayAddr != r.info.GatewayAddr ||
			info.PID != r.info.PID || !info.StartedAt.Equal(r.info.StartedAt) {
			t.Errorf("Ready got %+v, want the run file %+v", info, r.info)
		}
	case <-time.After(waitLimit):
		t.Fatal("Ready was not called")
	}
}
