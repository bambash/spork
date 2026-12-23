package daemon

import (
	"encoding/json"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/proc"
)

// unload sends the unload of an instance and checks its status. The status is
// 202 for a stop that starts, when the instance is ready, and 200 for an
// instance that has ended, when its stop runs again. It returns the instance
// that the answer holds.
func unload(t *testing.T, a *control, id string, want int) apitypes.Instance {
	t.Helper()
	status, data := a.do(http.MethodDelete, "/api/v1/fleet/instances/"+id, "", a.token)
	if status != want {
		t.Fatalf("DELETE of %s: status = %d, want %d: %s", id, status, want, data)
	}
	var in apitypes.Instance
	if err := json.Unmarshal([]byte(data), &in); err != nil {
		t.Fatalf("DELETE of %s: the answer: %v: %s", id, err, data)
	}
	return in
}

// processRuns reports whether a process with the process ID runs. The
// process table is read as a whole, so the answer does not depend on the
// creation stamp that the test does not have.
func processRuns(t *testing.T, pid int) bool {
	t.Helper()
	infos, err := proc.New(nil).Processes()
	if err != nil {
		t.Fatalf("read the process table: %v", err)
	}
	for _, info := range infos {
		if info.ID.PID == pid {
			return true
		}
	}
	return false
}

// wantNoProcessMessage checks a message of the demo about an engine that has
// ended: it holds no process number of the engine, and it tells no person to
// end a process.
func wantNoProcessMessage(t *testing.T, what, msg string, pid int) {
	t.Helper()
	if strings.Contains(msg, strconv.Itoa(pid)) {
		t.Errorf("%s = %q, names the process number %d", what, msg, pid)
	}
	for _, words := range []string{"End the process", "yourself", "kill "} {
		if strings.Contains(msg, words) {
			t.Errorf("%s = %q, tells a person to end a process (%q)", what, msg, words)
		}
	}
}

// TestOnlyTheDemoReportsAFailedStop: a daemon that is not the demo uses its
// process manager as it is, and the demo wraps it.
func TestOnlyTheDemoReportsAFailedStop(t *testing.T) {
	m := proc.New(nil)
	if got := fleetProcs(false, m); got != fleet.Processes(m) {
		t.Errorf("fleetProcs(false) = %T, want the process manager itself", got)
	}
	if _, ok := fleetProcs(true, m).(*demoProcs); !ok {
		t.Errorf("fleetProcs(true) = %T, want the demo process manager", fleetProcs(true, m))
	}
}

// TestDemoAnUnloadThatIsNotConfirmed: a model that loads with the failure
// stop has an unload that is not confirmed twice. Each time the process is
// gone, and a load of another model is refused with the reason. The third
// unload works.
func TestDemoAnUnloadThatIsNotConfirmed(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("proc starts processes on Windows and Linux only")
	}
	opts := testOptions(t)
	opts.Demo = true
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = engineRange(t)
	r := start(t, opts)
	a := newControl(t, r)

	var first apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances", `{"model":"demo-mirepoix-9b","options":{"fail":"stop","load-time":0.1}}`, http.StatusAccepted, &first)
	ready := waitFleet(t, a, "the instance is ready", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.State == apitypes.InstanceReady
	})

	// The first unload: the process ends, and the stop is not confirmed.
	unload(t, a, first.ID, http.StatusAccepted)
	stuck := waitFleet(t, a, "the first unload is not confirmed", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed != nil && !in.StopUnconfirmed.Retrying
	})
	if processRuns(t, ready.PID) {
		t.Errorf("the engine process %d runs after the failed stop", ready.PID)
	}
	wantNoProcessMessage(t, "the message of the field", stuck.StopUnconfirmed.Message, ready.PID)
	if stuck.Failure == nil {
		t.Fatal("the stuck instance has no failure")
	}
	wantNoProcessMessage(t, "the failure message", stuck.Failure.Message, ready.PID)

	// A load of another model is refused, and the refusal gives the reason.
	status, data := a.do(http.MethodPost, "/api/v1/fleet/instances", `{"model":"demo-brioche-27b","options":{"load-time":0.1}}`, a.token)
	var body apitypes.ErrorBody
	if err := json.Unmarshal([]byte(data), &body); err != nil {
		t.Fatalf("the refused load: %v: %s", err, data)
	}
	if status != http.StatusConflict || body.Error.Code != apitypes.CodeBusy ||
		body.Error.Detail["reason"] != apitypes.BusyReasonStopUnconfirmed {
		t.Errorf("a load of another model = %d %+v, want 409 busy with the reason %q", status, body.Error, apitypes.BusyReasonStopUnconfirmed)
	}

	// The second unload runs again at once: the answer already says so. The
	// try then ends, and it is not confirmed.
	if got := unload(t, a, first.ID, http.StatusOK); got.StopUnconfirmed == nil || !got.StopUnconfirmed.Retrying {
		t.Errorf("the answer to the second unload = %+v, want a try that runs", got.StopUnconfirmed)
	}
	waitFleet(t, a, "the second try is not confirmed", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed != nil && !in.StopUnconfirmed.Retrying
	})

	// The third unload works, and the field goes.
	unload(t, a, first.ID, http.StatusOK)
	cleared := waitFleet(t, a, "the third unload clears the field", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed == nil && in.State == apitypes.InstanceStopped
	})
	if cleared.Failure != nil {
		wantNoProcessMessage(t, "the failure message after the third unload", cleared.Failure.Message, ready.PID)
	}

	// A load works again.
	var again apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances", `{"model":"demo-mirepoix-9b","options":{"load-time":0.1}}`, http.StatusAccepted, &again)
	waitFleet(t, a, "a load works after the unload", func(in apitypes.Instance) bool {
		return in.ID == again.ID && in.State == apitypes.InstanceReady
	})
}

// TestDemoAFailedLoadWithAnUnconfirmedStop: a load that fails, and whose stop
// is not confirmed. The process ends, and the instance says both. The second
// retry works, and the failure of the load keeps its message with no process
// number.
func TestDemoAFailedLoadWithAnUnconfirmedStop(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("proc starts processes on Windows and Linux only")
	}
	opts := testOptions(t)
	opts.Demo = true
	opts.Config.Engines.PortMin, opts.Config.Engines.PortMax = engineRange(t)
	r := start(t, opts)
	a := newControl(t, r)

	var first apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances", `{"model":"demo-mirepoix-9b","options":{"fail":"load-stop","load-time":6}}`, http.StatusAccepted, &first)
	failed := waitFleet(t, a, "the load fails and its stop is not confirmed", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.State == apitypes.InstanceFailed && in.StopUnconfirmed != nil
	})
	// The engine logs the failure of the load half way through the load time,
	// and the code is then load_failed. The failed phase lasts longer than the
	// longest pause between the questions of the fleet, so the log is read in
	// time.
	if failed.Failure == nil || failed.Failure.Code != "load_failed" {
		t.Errorf("the failure = %+v, want the code load_failed", failed.Failure)
	}
	if failed.Failure != nil {
		wantNoProcessMessage(t, "the failure message of the load", failed.Failure.Message, failed.PID)
	}
	if processRuns(t, failed.PID) {
		t.Errorf("the engine process %d runs after the failed stop", failed.PID)
	}

	// The first retry runs at once, and it is not confirmed.
	if got := unload(t, a, first.ID, http.StatusOK); got.StopUnconfirmed == nil || !got.StopUnconfirmed.Retrying {
		t.Errorf("the answer to the first retry = %+v, want a try that runs", got.StopUnconfirmed)
	}
	waitFleet(t, a, "the first retry is not confirmed", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed != nil && !in.StopUnconfirmed.Retrying
	})

	// The second retry works, and the field goes. The failure of the load
	// stays, and its message holds no process number after the stop works.
	unload(t, a, first.ID, http.StatusOK)
	cleared := waitFleet(t, a, "the second retry clears the field", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed == nil
	})
	if cleared.Failure == nil {
		t.Fatal("the failed load has no failure after the stop works")
	}
	wantNoProcessMessage(t, "the failure message after the stop works", cleared.Failure.Message, failed.PID)
}
