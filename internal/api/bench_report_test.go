package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/bench"
)

// The values of these tests are invented. A path is built from pieces, so
// that no literal of a user folder stands in the source.
var reportSep = `\`

// reportPrivate are the words that a device report of these tests must not
// hold. Invented names.
func reportPrivate() []string { return []string{"quillon", "QUILLON-DESK"} }

// reportHarness builds a server whose device report keeps the invented
// private words out.
func reportHarness(t *testing.T, changes ...func(*Options)) *harness {
	t.Helper()
	all := append([]func(*Options){func(o *Options) { o.PrivateWords = reportPrivate }}, changes...)
	return newHarness(t, all...)
}

// reportBody is the body of a report request.
func reportBody(ids ...string) string {
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = `"` + id + `"`
	}
	return `{"runs":[` + strings.Join(quoted, ",") + `]}`
}

// postReport sends a device report request.
func postReport(h *harness, body string) *http.Request {
	return request(http.MethodPost, "/api/v1/bench/report", withBearer(h.token), withHost(h.host), withJSON(body))
}

// doneRun is a finished run of the tests, on the instance i-1.
func doneRun() apitypes.BenchRun {
	run := benchRun()
	run.State = apitypes.BenchDone
	run.Suite = "spork-bench-1"
	run.Target = apitypes.BenchTarget{
		InstanceID:    "i-1",
		ModelName:     "Example Model 7B",
		EngineName:    "Basalt",
		EngineVersion: "0.10.0",
		ContextLength: 32768,
	}
	run.Machine = apitypes.BenchMachine{Maker: "Example Maker", Product: "Example Laptop", DriverVersion: "618.03"}
	return run
}

// listFleet is a fleet that lists the instances of the tests.
type listFleet struct {
	Fleet
	instances []apitypes.Instance
}

func (f listFleet) List() []apitypes.Instance { return f.instances }

// reportEnginesFake answers the engines of the tests.
type reportEnginesFake struct {
	resp apitypes.EnginesResponse
	err  error
}

func (f *reportEnginesFake) Engines(context.Context) (apitypes.EnginesResponse, error) {
	return f.resp, f.err
}

// invented load time of the instance of a run.
const reportLoad = 15.0

func TestBenchReportAnswersTheReport(t *testing.T) {
	load := reportLoad
	service := &fakeBench{run: doneRun()}
	h := reportHarness(t, func(o *Options) {
		o.Services.Bench = service
		o.Services.Fleet = listFleet{instances: []apitypes.Instance{{ID: "i-1", LoadSeconds: &load}}}
	})
	rec := h.serve(postReport(h, reportBody("b-20260101-000000-0a0b0c0d")))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.BenchReport](t, rec)
	if !strings.Contains(got.Markdown, "Example Model 7B") || !strings.Contains(got.Markdown, "15.0 s") {
		t.Errorf("Markdown lacks the model or the load time:\n%s", got.Markdown)
	}
	if !strings.HasPrefix(got.FormURL, "https://github.com/bambash/spork/issues/new?") {
		t.Errorf("FormURL = %q, want the device report form", got.FormURL)
	}
	if service.id != "b-20260101-000000-0a0b0c0d" {
		t.Errorf("Get got the ID %q, want the ID of the request", service.id)
	}
}

func TestBenchReportWithoutRunsNamesTheMachine(t *testing.T) {
	h := reportHarness(t, func(o *Options) {
		o.Services.Bench = &fakeBench{}
		o.Services.Machine = &fakeMachine{profile: fullProfile()}
		o.Services.Engines = &reportEnginesFake{resp: apitypes.EnginesResponse{Engines: []apitypes.Engine{
			{ID: "basalt", Name: "Basalt", State: apitypes.EngineStateWorking, Version: "0.10.0"},
		}}}
		o.Services.Doctor = &fakeDoctor{report: apitypes.DoctorReport{Grade: apitypes.DoctorGradeA, GradeReason: "Every check passed."}}
	})
	rec := h.serve(postReport(h, `{"runs":[]}`))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.BenchReport](t, rec)
	if !strings.Contains(got.Markdown, "No benchmark results.") {
		t.Errorf("Markdown lacks the line of no results:\n%s", got.Markdown)
	}
	if !strings.Contains(got.Markdown, "Example Maker Example Laptop") {
		t.Errorf("Markdown lacks the laptop:\n%s", got.Markdown)
	}
}

func TestBenchReportRefusesARunThatDidNotFinish(t *testing.T) {
	run := doneRun()
	run.State = apitypes.BenchCancelled
	h := reportHarness(t, func(o *Options) { o.Services.Bench = &fakeBench{run: run} })
	rec := h.serve(postReport(h, reportBody(run.ID)))
	wantError(t, rec, http.StatusConflict, apitypes.CodeBenchNotDone)
}

func TestBenchReportRefusesTooManyRuns(t *testing.T) {
	var ids []string
	for i := range bench.MaxReportRuns + 1 {
		ids = append(ids, fmt.Sprintf("b-20260101-000000-%08x", i))
	}
	h := reportHarness(t, func(o *Options) { o.Services.Bench = &fakeBench{run: doneRun()} })
	rec := h.serve(postReport(h, reportBody(ids...)))
	wantError(t, rec, http.StatusBadRequest, apitypes.CodeBenchReportTooMany)
}

func TestBenchReportCountsARepeatedIDOnce(t *testing.T) {
	ids := make([]string, bench.MaxReportRuns+1)
	for i := range ids {
		ids[i] = doneRun().ID
	}
	h := reportHarness(t, func(o *Options) { o.Services.Bench = &fakeBench{run: doneRun()} })
	rec := h.serve(postReport(h, reportBody(ids...)))
	wantStatus(t, rec, http.StatusOK)
}

func TestBenchReportKeepsNotFound(t *testing.T) {
	h := reportHarness(t, func(o *Options) {
		o.Services.Bench = &fakeBench{err: &bench.Error{Code: apitypes.CodeBenchNotFound, Message: "example"}}
	})
	rec := h.serve(postReport(h, reportBody("b-20260101-000000-0a0b0c0d")))
	wantError(t, rec, http.StatusNotFound, apitypes.CodeBenchNotFound)
}

func TestBenchReportWithoutTheBenchIsNotAvailable(t *testing.T) {
	h := reportHarness(t)
	rec := h.serve(postReport(h, reportBody("b-20260101-000000-0a0b0c0d")))
	info := wantError(t, rec, http.StatusServiceUnavailable, "not_available")
	if info.Detail["feature"] != benchFeature {
		t.Errorf("detail %v, want feature %s", info.Detail, benchFeature)
	}
}

func TestBenchReportLeavesOutPartsThatFail(t *testing.T) {
	// The run names no machine, so the device has no source but the profile.
	run := doneRun()
	run.Machine = apitypes.BenchMachine{DriverVersion: "618.03"}
	h := reportHarness(t, func(o *Options) {
		o.Services.Bench = &fakeBench{run: run}
		o.Services.Machine = &fakeMachine{err: errors.New("example failure")}
		o.Services.Doctor = &fakeDoctor{err: errors.New("example failure")}
	})
	rec := h.serve(postReport(h, reportBody("b-20260101-000000-0a0b0c0d")))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.BenchReport](t, rec)
	if !strings.Contains(got.Markdown, "| Device | Not read |") {
		t.Errorf("Markdown lacks the missing device:\n%s", got.Markdown)
	}
	if !strings.Contains(got.Markdown, "Doctor did not run.") {
		t.Errorf("Markdown lacks the line of the missing Doctor:\n%s", got.Markdown)
	}
}

func TestBenchReportHoldsNothingPrivate(t *testing.T) {
	userPath := "C:" + reportSep + "Us" + "ers" + reportSep + "quillon" + reportSep + "models"
	run := doneRun()
	run.Target.ModelName = "quillon finetune 7B"
	run.Target.LaunchSettings = map[string]any{"chat-template-file": userPath + reportSep + "chat.jinja"}
	load := reportLoad
	h := reportHarness(t, func(o *Options) {
		o.Services.Bench = &fakeBench{run: run}
		o.Services.Fleet = listFleet{instances: []apitypes.Instance{{
			ID: "i-1", LoadSeconds: &load, CommandLine: "engine --model " + userPath,
		}}}
		profile := fullProfile()
		profile.Device.Model = "Book QUILLON-DESK"
		o.Services.Machine = &fakeMachine{profile: profile}
	})
	rec := h.serve(postReport(h, reportBody(run.ID)))
	wantStatus(t, rec, http.StatusOK)
	body := strings.ToLower(rec.Body.String())
	for _, bad := range []string{"quillon", `\users\`, `:\`, "quillon-desk"} {
		if strings.Contains(body, bad) {
			t.Errorf("the answer holds %q: %s", bad, rec.Body.String())
		}
	}
}

func TestBenchReportShowsTheStoredLoadTimeWhenTheInstanceIsGone(t *testing.T) {
	run := doneRun()
	stored := 22.5
	run.Target.LoadSeconds = &stored
	h := reportHarness(t, func(o *Options) {
		o.Services.Bench = &fakeBench{run: run}
		o.Services.Fleet = listFleet{}
	})
	rec := h.serve(postReport(h, reportBody(run.ID)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.BenchReport](t, rec)
	if !strings.Contains(got.Markdown, "| 22.5 s | 618.03 |") {
		t.Errorf("Markdown lacks the stored load time:\n%s", got.Markdown)
	}
}

func TestBenchReportPrefersTheStoredLoadTime(t *testing.T) {
	run := doneRun()
	stored := 22.5
	run.Target.LoadSeconds = &stored
	load := reportLoad
	h := reportHarness(t, func(o *Options) {
		o.Services.Bench = &fakeBench{run: run}
		o.Services.Fleet = listFleet{instances: []apitypes.Instance{{ID: "i-1", LoadSeconds: &load}}}
	})
	rec := h.serve(postReport(h, reportBody(run.ID)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.BenchReport](t, rec)
	if !strings.Contains(got.Markdown, "| 22.5 s | 618.03 |") {
		t.Errorf("Markdown lacks the stored load time:\n%s", got.Markdown)
	}
	if strings.Contains(got.Markdown, "15.0 s") {
		t.Errorf("Markdown shows the fleet load time, want the stored one:\n%s", got.Markdown)
	}
}

func TestBenchReportWithoutALoadTimeSaysNotRecorded(t *testing.T) {
	run := doneRun()
	h := reportHarness(t, func(o *Options) {
		o.Services.Bench = &fakeBench{run: run}
		o.Services.Fleet = listFleet{}
	})
	rec := h.serve(postReport(h, reportBody(run.ID)))
	wantStatus(t, rec, http.StatusOK)
	got := decode[apitypes.BenchReport](t, rec)
	if !strings.Contains(got.Markdown, "| Not recorded | 618.03 |") {
		t.Errorf("Markdown lacks the not recorded load time:\n%s", got.Markdown)
	}
}
