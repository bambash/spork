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

// unload sends the unload of an instance. The answer is 200 with the
// snapshot when the stop has ended, and 202 when it runs.
func unload(t *testing.T, a *control, id string) {
	t.Helper()
	status, data := a.do(http.MethodDelete, "/api/v1/fleet/instances/"+id, "", a.token)
	if status != http.StatusOK && status != http.StatusAccepted {
		t.Fatalf("DELETE of %s: status = %d, want 200 or 202: %s", id, status, data)
	}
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
	unload(t, a, first.ID)
	stuck := waitFleet(t, a, "the first unload is not confirmed", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed != nil && !in.StopUnconfirmed.Retrying
	})
	if processRuns(t, ready.PID) {
		t.Errorf("the engine process %d runs after the failed stop", ready.PID)
	}
	if strings.Contains(stuck.StopUnconfirmed.Message, strconv.Itoa(ready.PID)) {
		t.Errorf("the message names the process number %d: %q", ready.PID, stuck.StopUnconfirmed.Message)
	}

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

	// The second unload is not confirmed either. The retry shows that it runs.
	unload(t, a, first.ID)
	waitFleet(t, a, "the second try runs", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed != nil && in.StopUnconfirmed.Retrying
	})
	waitFleet(t, a, "the second try is not confirmed", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed != nil && !in.StopUnconfirmed.Retrying
	})

	// The third unload works, and the field goes.
	unload(t, a, first.ID)
	waitFleet(t, a, "the third unload clears the field", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed == nil && in.State == apitypes.InstanceStopped
	})

	// A load works again.
	var again apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances", `{"model":"demo-mirepoix-9b","options":{"load-time":0.1}}`, http.StatusAccepted, &again)
	waitFleet(t, a, "a load works after the unload", func(in apitypes.Instance) bool {
		return in.ID == again.ID && in.State == apitypes.InstanceReady
	})
}

// TestDemoAFailedLoadWithAnUnconfirmedStop: a load that fails, and whose stop
// is not confirmed. The process ends, and the instance says both. The second
// retry works.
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
	a.json(http.MethodPost, "/api/v1/fleet/instances", `{"model":"demo-mirepoix-9b","options":{"fail":"load-stop","load-time":0.1}}`, http.StatusAccepted, &first)
	failed := waitFleet(t, a, "the load fails and its stop is not confirmed", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.State == apitypes.InstanceFailed && in.StopUnconfirmed != nil
	})
	// The code is the failure of the load. It is load_failed when the log
	// line of the engine is read before the process ends, and engine_exited
	// when the process ends first. The stop note does not change it.
	if failed.Failure == nil || (failed.Failure.Code != "load_failed" && failed.Failure.Code != "engine_exited") {
		t.Errorf("the failure = %+v, want the code load_failed or engine_exited", failed.Failure)
	}
	if processRuns(t, failed.PID) {
		t.Errorf("the engine process %d runs after the failed stop", failed.PID)
	}

	// The first retry is not confirmed, and the second works.
	unload(t, a, first.ID)
	waitFleet(t, a, "the first retry runs", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed != nil && in.StopUnconfirmed.Retrying
	})
	waitFleet(t, a, "the first retry is not confirmed", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed != nil && !in.StopUnconfirmed.Retrying
	})
	unload(t, a, first.ID)
	waitFleet(t, a, "the second retry clears the field", func(in apitypes.Instance) bool {
		return in.ID == first.ID && in.StopUnconfirmed == nil
	})
}
