package doctor

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
)

// engRefs are the engines of the tests, the primary engine first.
var engRefs = []EngineRef{
	{ID: engine.Basalt, Name: "Basalt"},
	{ID: engine.LlamaCpp, Name: "llama.cpp"},
	{ID: engine.VLLM, Name: "vLLM"},
}

// engRecord returns a recorded copy in a folder under t.TempDir. The health
// and the problems are the ones that the probe of the engine gives for them.
func engRecord(t *testing.T, id engine.ID, name string, health engine.Health, version string, problems ...engine.Problem) enginemgr.Record {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	return enginemgr.Record{
		ID: enginemgr.RecordID(id, dir), Engine: id, Dir: dir, Root: dir,
		Executable: filepath.Join(dir, "program.exe"), Version: version, Health: health,
		Problems: problems, Checked: exampleTime,
	}
}

// Problems as the probes write them, for the codes of the tests.
var (
	basaltDLLMissing = engine.Problem{Code: "library_missing",
		Message: "The library cublas64_13.dll is not beside basalt.exe and not in a folder of the search path. Copy the cuBLAS 13 libraries for Windows on Arm next to basalt.exe, or let Spork repair the install."}
	basaltVision = engine.Problem{Code: "vision_sidecar_missing",
		Message: "basalt-vision.exe is missing from the bin folder. Models still serve, and images work with \"vision dynamic\" only."}
	llamaServerMissing = engine.Problem{Code: "server_library_missing",
		Message: "llama-server.exe is missing beside llama-server.exe, so the program cannot start. Install the copy again."}
	llamaCUDARuntime = engine.Problem{Code: "cuda_runtime_missing",
		Message: "The CUDA runtime libraries (cudart64_13.dll) are not beside llama-server.exe and not in a folder of PATH, so the GPU backend cannot load and the server runs on the CPU only. Copy them next to llama-server.exe."}
	vllmTorchMissing = engine.Problem{Code: "torch_missing",
		Message: "The torch package is missing from the environment. Install the port again."}
	llamaCUDABackend = engine.Problem{Code: "cuda_backend_missing",
		Message: "This copy has no CUDA backend (ggml-cuda.dll is not beside llama-server.exe), so it runs on the CPU only. Install a CUDA build of llama.cpp to use the GPU."}
)

// engSource returns a source with the copies of each engine. An engine
// without copies has none in the map.
func engSource(copies map[engine.ID][]enginemgr.Record, saved map[engine.ID]string) *EngineSource {
	return &EngineSource{
		Engines: engRefs,
		Copies: func(_ context.Context, id engine.ID) ([]enginemgr.Record, string, error) {
			return copies[id], saved[id], nil
		},
	}
}

// engRun runs the check of one engine of the source. The machine profile has
// no reader, so the driver is not checked.
func engRun(t *testing.T, src *EngineSource, id engine.ID) Result {
	t.Helper()
	return engRunProfile(t, src, newProfileSource(nil, nil), id)
}

// engRunOn runs the check of one engine of the source on the platform. The
// driver is not checked.
func engRunOn(t *testing.T, src *EngineSource, id engine.ID, platform string) Result {
	t.Helper()
	for _, c := range engineChecksOn(src, newProfileSource(nil, nil), platform) {
		if c.ID == "engine."+string(id) {
			return c.Run(context.Background())
		}
	}
	t.Fatalf("the source has no check for %s", id)
	return Result{}
}

// engRunProfile runs the check of one engine of the source with the profile.
func engRunProfile(t *testing.T, src *EngineSource, profile *profileSource, id engine.ID) Result {
	t.Helper()
	for _, c := range engineChecks(src, profile) {
		if c.ID == "engine."+string(id) {
			return c.Run(context.Background())
		}
	}
	t.Fatalf("the source has no check for %s", id)
	return Result{}
}

func TestEngineCheckNoEngineInstalled(t *testing.T) {
	src := engSource(nil, nil)
	basalt := engRun(t, src, engine.Basalt)
	if basalt.Status != apitypes.DoctorWarn || basalt.Summary != "No engine is installed." {
		t.Errorf("basalt = %s %q, want warn %q", basalt.Status, basalt.Summary, "No engine is installed.")
	}
	if !strings.Contains(basalt.Explanation, "install Basalt") {
		t.Errorf("explanation = %q, want it to name Basalt", basalt.Explanation)
	}
	for _, id := range []engine.ID{engine.LlamaCpp, engine.VLLM} {
		if r := engRun(t, src, id); r.Status != apitypes.DoctorOK || r.Summary != engNameOf(id)+" is not installed." {
			t.Errorf("%s = %s %q, want ok and not installed", id, r.Status, r.Summary)
		}
	}
}

func TestEngineCheckNoEngineCanRun(t *testing.T) {
	broken := engRecord(t, engine.LlamaCpp, "llama", engine.HealthBroken, "b5000", llamaServerMissing)
	src := engSource(map[engine.ID][]enginemgr.Record{engine.LlamaCpp: {broken}}, nil)
	if r := engRun(t, src, engine.Basalt); r.Status != apitypes.DoctorWarn || r.Summary != "No engine can run." {
		t.Errorf("basalt = %s %q, want warn %q", r.Status, r.Summary, "No engine can run.")
	}
	if r := engRun(t, src, engine.LlamaCpp); r.Status != apitypes.DoctorWarn {
		t.Errorf("llama.cpp = %s, want warn", r.Status)
	}
}

func TestEngineCheckHealthy(t *testing.T) {
	rec := engRecord(t, engine.Basalt, "basalt", engine.HealthOK, "0.10.0")
	rec.Managed = &enginemgr.Managed{Check: "passed", CheckAt: exampleTime}
	src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {rec}}, nil)
	r := engRun(t, src, engine.Basalt)
	if r.Status != apitypes.DoctorOK || r.Summary != "Basalt 0.10.0 can run." {
		t.Fatalf("result = %s %q, want ok and %q", r.Status, r.Summary, "Basalt 0.10.0 can run.")
	}
	if v, _ := evidenceOf(r, "version"); v != "0.10.0" {
		t.Errorf("version = %q, want 0.10.0", v)
	}
	if v, ok := evidenceOf(r, "engine check at install"); !ok || v != "passed on "+exampleTime.Format("2006-01-02") {
		t.Errorf("engine check at install = %q, %t", v, ok)
	}
	if v, _ := evidenceOf(r, "installed"); v != "yes, by Spork" {
		t.Errorf("installed = %q, want yes, by Spork", v)
	}
	assertNoFolder(t, r, rec.Dir)
}

func TestEngineCheckMissingLibrary(t *testing.T) {
	rec := engRecord(t, engine.Basalt, "basalt", engine.HealthBroken, "0.10.0", basaltDLLMissing,
		engine.Problem{Code: "library_missing",
			Message: "The library cublasLt64_13.dll is not beside basalt.exe and not in a folder of the search path."})
	src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {rec}}, nil)
	r := engRun(t, src, engine.Basalt)
	if r.Status != apitypes.DoctorWarn {
		t.Fatalf("status = %s, want warn", r.Status)
	}
	for _, name := range []string{"cublas64_13.dll", "cublasLt64_13.dll"} {
		if !strings.Contains(r.Summary, name) {
			t.Errorf("summary = %q, want %s", r.Summary, name)
		}
	}
	if v, _ := evidenceOf(r, "missing library"); v != "cublas64_13.dll, cublasLt64_13.dll" {
		t.Errorf("missing library = %q", v)
	}
	if r.FieldNote != "FN-32" {
		t.Errorf("field note = %q, want FN-32", r.FieldNote)
	}
	if !strings.Contains(r.Explanation, "install Basalt again") {
		t.Errorf("explanation = %q, want it to say install Basalt again", r.Explanation)
	}
}

// TestEngineCheckLlamaCppRuntimeMissingGivesFN50 uses the health that the
// llama.cpp probe gives for this code: degraded.
func TestEngineCheckLlamaCppRuntimeMissingGivesFN50(t *testing.T) {
	rec := engRecord(t, engine.LlamaCpp, "llama", engine.HealthDegraded, "b5000", llamaCUDARuntime)
	src := engSource(map[engine.ID][]enginemgr.Record{engine.LlamaCpp: {rec}}, nil)
	r := engRun(t, src, engine.LlamaCpp)
	if r.Status != apitypes.DoctorInfo {
		t.Errorf("status = %s, want info", r.Status)
	}
	if r.FieldNote != "FN-50" {
		t.Errorf("field note = %q, want FN-50", r.FieldNote)
	}
}

func TestEngineCheckIsCalm(t *testing.T) {
	ok := engRecord(t, engine.Basalt, "basalt-ok", engine.HealthOK, "0.10.0")
	llama := engRecord(t, engine.LlamaCpp, "llama-ok", engine.HealthOK, "b5000")
	broken := engRecord(t, engine.Basalt, "basalt-broken", engine.HealthBroken, "0.9.0", basaltDLLMissing)
	degraded := engRecord(t, engine.Basalt, "basalt-degraded", engine.HealthDegraded, "0.10.0", basaltVision)
	tests := []struct {
		name   string
		copies map[engine.ID][]enginemgr.Record
		saved  map[engine.ID]string
		want   map[engine.ID]apitypes.DoctorStatus
		grade  apitypes.DoctorGrade
	}{
		{"Basalt absent and llama.cpp working",
			map[engine.ID][]enginemgr.Record{engine.LlamaCpp: {llama}}, nil,
			map[engine.ID]apitypes.DoctorStatus{engine.Basalt: apitypes.DoctorOK, engine.LlamaCpp: apitypes.DoctorOK, engine.VLLM: apitypes.DoctorOK},
			apitypes.DoctorGradeA},
		{"a broken saved default beside a working copy",
			map[engine.ID][]enginemgr.Record{engine.Basalt: {broken, ok}}, map[engine.ID]string{engine.Basalt: broken.ID},
			map[engine.ID]apitypes.DoctorStatus{engine.Basalt: apitypes.DoctorOK, engine.LlamaCpp: apitypes.DoctorOK, engine.VLLM: apitypes.DoctorOK},
			apitypes.DoctorGradeA},
		{"a degraded copy",
			map[engine.ID][]enginemgr.Record{engine.Basalt: {degraded}}, nil,
			map[engine.ID]apitypes.DoctorStatus{engine.Basalt: apitypes.DoctorInfo, engine.LlamaCpp: apitypes.DoctorOK, engine.VLLM: apitypes.DoctorOK},
			apitypes.DoctorGradeA},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := engSource(tt.copies, tt.saved)
			var findings []apitypes.DoctorFinding
			for id, want := range tt.want {
				r := engRun(t, src, id)
				if r.Status != want {
					t.Errorf("%s = %s (%s), want %s", id, r.Status, r.Summary, want)
				}
				findings = append(findings, apitypes.DoctorFinding{Check: "engine." + string(id), Status: r.Status})
			}
			if grade, _, _ := Grade(findings); grade != tt.grade {
				t.Errorf("grade = %s, want %s", grade, tt.grade)
			}
		})
	}
	t.Run("the broken saved default counts in the evidence", func(t *testing.T) {
		src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {broken, ok}}, map[engine.ID]string{engine.Basalt: broken.ID})
		if v, _ := evidenceOf(engRun(t, src, engine.Basalt), "copies"); v != "2, 1 can run" {
			t.Errorf("copies = %q, want 2, 1 can run", v)
		}
	})
	t.Run("a degraded copy gives the message of its problem as the explanation", func(t *testing.T) {
		src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {degraded}}, nil)
		if r := engRun(t, src, engine.Basalt); r.Explanation != basaltVision.Message {
			t.Errorf("explanation = %q", r.Explanation)
		}
	})
}

// TestEngineCheckShowsOnlyTheCodeOfAnUnknownProblem checks that a message
// which is not fixed text never reaches the report: an unknown code, a
// self-check that holds a check's output, and a probe failure that holds a
// path.
func TestEngineCheckShowsOnlyTheCodeOfAnUnknownProblem(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "private", "basalt")
	tests := []struct {
		name    string
		problem engine.Problem
	}{
		{"an unknown code", engine.Problem{Code: "some_new_code", Message: "Spork found " + filepath.Join(folder, "x.exe")}},
		{"a self-check with its output", engine.Problem{Code: "self_check_vllm", Message: "The check found " + filepath.Join(folder, "vllm")}},
		{"a probe failure", engine.Problem{Code: "probe_failed", Message: "Spork could not start " + filepath.Join(folder, "basalt.exe")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := engRecord(t, engine.Basalt, "basalt", engine.HealthBroken, "0.10.0", tt.problem)
			src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {rec}}, nil)
			r := engRun(t, src, engine.Basalt)
			assertNoFolder(t, r, folder)
			if v, _ := evidenceOf(r, "problem"); v != tt.problem.Code {
				t.Errorf("problem = %q, want the code alone", v)
			}
		})
	}
}

func TestEngineCheckWithAnUnreadableRecord(t *testing.T) {
	src := &EngineSource{Engines: engRefs, Copies: func(context.Context, engine.ID) ([]enginemgr.Record, string, error) {
		return nil, "", errors.New("example")
	}}
	r := engRun(t, src, engine.Basalt)
	if r.Status != apitypes.DoctorWarn || !strings.Contains(r.Summary, "could not read the record") {
		t.Errorf("result = %s %q, want warn about the record", r.Status, r.Summary)
	}
}

func TestEngineCheckWithoutSourceHasNoChecks(t *testing.T) {
	if got := engineChecks(nil, newProfileSource(nil, nil)); len(got) != 0 {
		t.Errorf("engineChecks(nil) = %d checks, want none", len(got))
	}
}

func TestStartCopyFollowsTheSavedDefault(t *testing.T) {
	ok1 := enginemgr.Record{ID: "ok1", Health: engine.HealthOK}
	ok2 := enginemgr.Record{ID: "ok2", Health: engine.HealthDegraded}
	bad := enginemgr.Record{ID: "bad", Health: engine.HealthBroken}
	tests := []struct {
		name    string
		records []enginemgr.Record
		saved   string
		want    string
	}{
		{"no copy", nil, "", ""},
		{"the saved default when it can run", []enginemgr.Record{ok1, ok2}, "ok2", "ok2"},
		{"the first that can run when the saved one is broken", []enginemgr.Record{bad, ok2}, "bad", "ok2"},
		{"the first that can run without a saved default", []enginemgr.Record{bad, ok1}, "", "ok1"},
		{"the first copy when none can run", []enginemgr.Record{bad}, "", "bad"},
		{"a saved default that is not a copy", []enginemgr.Record{ok1}, "gone", "ok1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := startCopy(tt.records, tt.saved)
			if !found {
				if tt.want != "" {
					t.Fatalf("no copy found, want %s", tt.want)
				}
				return
			}
			if got.ID != tt.want {
				t.Errorf("start copy = %s, want %s", got.ID, tt.want)
			}
		})
	}
}

func TestMissingLibraries(t *testing.T) {
	tests := []struct {
		name     string
		problems []engine.Problem
		want     []string
	}{
		{"none", []engine.Problem{{Code: "not_runnable", Message: "llama-server.exe did not run."}}, nil},
		{"two names, once each", []engine.Problem{
			{Code: "library_missing", Message: "cublas64_13.dll is missing."},
			{Code: "cuda_libraries_missing", Message: "The CUDA libraries of torch are missing (cublasLt64_13.dll, cublas64_13.dll)."},
		}, []string{"cublas64_13.dll", "cublasLt64_13.dll"}},
		{"a code that is not fixed text is left out", []engine.Problem{
			{Code: "some_new_code", Message: "Spork read hidden.dll."},
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := missingLibraries(tt.problems); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("missingLibraries = %v, want %v", got, tt.want)
			}
		})
	}
}

// assertNoFolder fails when an evidence value, the summary or the explanation
// holds the folder.
func assertNoFolder(t *testing.T, r Result, folder string) {
	t.Helper()
	if folder == "" {
		return
	}
	for _, e := range r.Evidence {
		if strings.Contains(e.Value, folder) {
			t.Errorf("evidence %s holds the folder %q", e.Label, folder)
		}
	}
	if strings.Contains(r.Summary, folder) || strings.Contains(r.Explanation, folder) {
		t.Errorf("text holds the folder %q", folder)
	}
}

// engNameOf returns the name of an engine of the tests.
func engNameOf(id engine.ID) string {
	for _, r := range engRefs {
		if r.ID == id {
			return r.Name
		}
	}
	return ""
}

// sparkWithDriver returns a profile of an RTX Spark with the driver version.
func sparkWithDriver(version string) *profileSource {
	p := sparkProfile()
	p.GPU.DriverVersion = version
	return fixedProfile(p)
}

// engGrade returns the grade of the findings of the results, as the report
// grades them.
func engGrade(results ...Result) apitypes.DoctorGrade {
	var findings []apitypes.DoctorFinding
	for _, r := range results {
		findings = append(findings, apitypes.DoctorFinding{Check: "engine.basalt", Status: r.Status})
	}
	grade, _, _ := Grade(findings)
	return grade
}

// TestEngineCheckOldDriver checks that an old driver is counted once. The
// engine check of a copy that can run gives info, not warn, because the
// finding of driver.version already fails for the driver.
func TestEngineCheckOldDriver(t *testing.T) {
	healthy := engRecord(t, engine.Basalt, "basalt", engine.HealthOK, "0.10.0")
	src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {healthy}}, nil)
	tests := []struct {
		name    string
		profile *profileSource
		status  apitypes.DoctorStatus
		driver  string
		note    string
	}{
		{"an old driver", sparkWithDriver("600.10"), apitypes.DoctorInfo, "600.10, R616 or newer needed", "FN-32"},
		{"a current driver", sparkWithDriver("621.12"), apitypes.DoctorOK, "621.12, R616 or newer needed", ""},
		{"a profile that cannot be read", failingProfile(), apitypes.DoctorOK, "not checked on this machine", ""},
		{"not an RTX Spark", fixedProfile(notSparkProfile()), apitypes.DoctorOK, "not checked on this machine", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := engRunProfile(t, src, tt.profile, engine.Basalt)
			if r.Status != tt.status {
				t.Errorf("status = %s (%s), want %s", r.Status, r.Summary, tt.status)
			}
			if v, _ := evidenceOf(r, "driver"); v != tt.driver {
				t.Errorf("driver = %q, want %q", v, tt.driver)
			}
			if r.FieldNote != tt.note {
				t.Errorf("field note = %q, want %q", r.FieldNote, tt.note)
			}
			if tt.status == apitypes.DoctorInfo {
				want := "Basalt 0.10.0 is installed, and the NVIDIA driver 600.10 is older than R616."
				if r.Summary != want {
					t.Errorf("summary = %q, want %q", r.Summary, want)
				}
				if r.Explanation != "Update the NVIDIA driver. The finding of the driver check has the steps." {
					t.Errorf("explanation = %q", r.Explanation)
				}
			}
			if g := engGrade(r); g != apitypes.DoctorGradeA {
				t.Errorf("grade = %s, want A: the engine finding must not lower it", g)
			}
		})
	}
}

// TestEngineCheckOldDriverBesideBrokenCopy checks that a copy that cannot run
// keeps warn, and that its summary and explanation name the driver too.
func TestEngineCheckOldDriverBesideBrokenCopy(t *testing.T) {
	broken := engRecord(t, engine.Basalt, "basalt", engine.HealthBroken, "0.10.0", basaltDLLMissing)
	src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {broken}}, nil)
	r := engRunProfile(t, src, sparkWithDriver("600.10"), engine.Basalt)
	if r.Status != apitypes.DoctorWarn {
		t.Fatalf("status = %s, want warn", r.Status)
	}
	for _, want := range []string{"cublas64_13.dll", "600.10"} {
		if !strings.Contains(r.Summary, want) {
			t.Errorf("summary = %q, want %q", r.Summary, want)
		}
	}
	if !strings.Contains(r.Explanation, "install Basalt again") || !strings.Contains(r.Explanation, "Update the NVIDIA driver.") {
		t.Errorf("explanation = %q, want the install and the driver", r.Explanation)
	}
	if r.FieldNote != "FN-32" {
		t.Errorf("field note = %q, want FN-32", r.FieldNote)
	}
}

// releasesOf returns a release list of the tests with the latest version.
func releasesOf(latest string, releases ...apitypes.EngineRelease) apitypes.EngineReleases {
	checked := exampleTime
	return apitypes.EngineReleases{CheckedAt: &checked, DefaultComparable: true, Latest: latest, Releases: releases}
}

// TestEngineCheckUpdateAvailable checks that a newer stable release is an
// update: info, with the version, and no effect on the grade.
func TestEngineCheckUpdateAvailable(t *testing.T) {
	healthy := engRecord(t, engine.Basalt, "basalt", engine.HealthOK, "0.10.0")
	src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {healthy}}, nil)
	src.Releases = func(context.Context, engine.ID) (apitypes.EngineReleases, error) {
		return releasesOf("0.11.0", apitypes.EngineRelease{Version: "0.11.0", Newer: true}), nil
	}
	r := engRunProfile(t, src, sparkWithDriver("621.12"), engine.Basalt)
	if r.Status != apitypes.DoctorInfo {
		t.Fatalf("status = %s, want info", r.Status)
	}
	if r.Summary != "Basalt 0.10.0 can run. Version 0.11.0 is available." {
		t.Errorf("summary = %q", r.Summary)
	}
	if r.Explanation != "Open the Engines tab of the Models page to install it." {
		t.Errorf("explanation = %q", r.Explanation)
	}
	if v, _ := evidenceOf(r, "update"); v != "0.11.0 available" {
		t.Errorf("update = %q, want 0.11.0 available", v)
	}
	if g := engGrade(r); g != apitypes.DoctorGradeA {
		t.Errorf("grade = %s, want A", g)
	}
}

// TestEngineCheckUpdateIsCalm checks that the update read never makes the
// check worse than ok: a read that is missing, failed, slow or not comparable
// shows not checked, or no update, and the status stays ok.
func TestEngineCheckUpdateIsCalm(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	newer := apitypes.EngineRelease{Version: "0.11.0", Newer: true}
	tests := []struct {
		name     string
		releases func(context.Context, engine.ID) (apitypes.EngineReleases, error)
		nilRead  bool
		limit    time.Duration
		want     string
	}{
		{"no check yet", func(context.Context, engine.ID) (apitypes.EngineReleases, error) {
			res := releasesOf("0.11.0", newer)
			res.CheckedAt = nil
			return res, nil
		}, false, 0, "not checked"},
		{"a read that fails", func(context.Context, engine.ID) (apitypes.EngineReleases, error) {
			return apitypes.EngineReleases{}, errors.New("example: the cache is unreadable")
		}, false, 0, "not checked"},
		{"no reader", nil, true, 0, "not checked"},
		{"a read past the limit", func(context.Context, engine.ID) (apitypes.EngineReleases, error) {
			<-release
			return releasesOf("0.11.0", newer), nil
		}, false, 10 * time.Millisecond, "not checked"},
		{"a copy from another repository", func(context.Context, engine.ID) (apitypes.EngineReleases, error) {
			res := releasesOf("0.11.0", newer)
			res.DefaultComparable = false
			return res, nil
		}, false, 0, "not compared: the copy comes from another repository"},
		{"a newer pre-release only", func(context.Context, engine.ID) (apitypes.EngineReleases, error) {
			return releasesOf("", apitypes.EngineRelease{Version: "0.11.0-rc.1", Prerelease: true, Newer: true}), nil
		}, false, 0, "no newer release"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			healthy := engRecord(t, engine.Basalt, "basalt", engine.HealthOK, "0.10.0")
			src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {healthy}}, nil)
			src.ReleaseLimit = tt.limit
			if !tt.nilRead {
				src.Releases = tt.releases
			}
			r := engRunProfile(t, src, sparkWithDriver("621.12"), engine.Basalt)
			if r.Status != apitypes.DoctorOK || r.Summary != "Basalt 0.10.0 can run." {
				t.Errorf("result = %s %q, want ok and %q", r.Status, r.Summary, "Basalt 0.10.0 can run.")
			}
			if v, _ := evidenceOf(r, "update"); v != tt.want {
				t.Errorf("update = %q, want %q", v, tt.want)
			}
		})
	}
}

// TestEngineCheckDriverAndUpdateOnlyForCopies checks that a missing engine
// has no driver or update evidence: no copy, nothing to compare.
func TestEngineCheckDriverAndUpdateOnlyForCopies(t *testing.T) {
	src := engSource(nil, nil)
	r := engRunProfile(t, src, sparkWithDriver("600.10"), engine.Basalt)
	for _, label := range []string{"driver", "update"} {
		if _, ok := evidenceOf(r, label); ok {
			t.Errorf("evidence %q present for a missing engine", label)
		}
	}
}

// TestEngineCheckDriverOnLinux checks the driver of an engine on Linux with an
// RTX GPU. Basalt needs the branch R580 there (FN-49), and another engine gets
// the version alone, because no source names a floor for it.
func TestEngineCheckDriverOnLinux(t *testing.T) {
	no := false
	healthy := engRecord(t, engine.Basalt, "basalt", engine.HealthOK, "0.10.0")
	llama := engRecord(t, engine.LlamaCpp, "llama", engine.HealthOK, "b5000")
	src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {healthy}, engine.LlamaCpp: {llama}}, nil)
	t.Run("Basalt with an old driver", func(t *testing.T) {
		r := engRunProfile(t, src, fixedProfile(rtxLinuxWith("575.64.03", &no)), engine.Basalt)
		if r.Status != apitypes.DoctorInfo || !strings.Contains(r.Summary, "older than R580") {
			t.Errorf("result = %s %q, want info that says the driver is older than R580", r.Status, r.Summary)
		}
		if r.FieldNote != "FN-49" {
			t.Errorf("field note = %q, want FN-49", r.FieldNote)
		}
		if v, _ := evidenceOf(r, "driver"); v != "575.64.03, R580 or newer needed" {
			t.Errorf("driver = %q", v)
		}
	})
	t.Run("Basalt with 580.95.05", func(t *testing.T) {
		r := engRunProfile(t, src, fixedProfile(rtxLinuxWith("580.95.05", &no)), engine.Basalt)
		if r.Status != apitypes.DoctorOK {
			t.Errorf("status = %s (%s), want ok", r.Status, r.Summary)
		}
	})
	t.Run("llama.cpp with an old driver: the version alone", func(t *testing.T) {
		r := engRunProfile(t, src, fixedProfile(rtxLinuxWith("575.64.03", &no)), engine.LlamaCpp)
		if r.Status != apitypes.DoctorOK {
			t.Errorf("status = %s (%s), want ok: no floor for llama.cpp on Linux", r.Status, r.Summary)
		}
		if v, _ := evidenceOf(r, "driver"); v != "575.64.03" {
			t.Errorf("driver = %q, want the version alone", v)
		}
	})
}

// TestEngineCheckDriverOnSparkWSL2 checks the driver row of Basalt under WSL2:
// the floor is R616, the branch of Windows on Arm (D1573).
func TestEngineCheckDriverOnSparkWSL2(t *testing.T) {
	healthy := engRecord(t, engine.Basalt, "basalt", engine.HealthOK, "0.10.0")
	src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {healthy}}, nil)
	for version, want := range map[string]string{"615.10": "615.10, R616 or newer needed", "621.12": "621.12, R616 or newer needed"} {
		p := sparkWSL2Profile()
		p.GPU.DriverVersion = version
		r := engRunProfile(t, src, fixedProfile(p), engine.Basalt)
		if v, _ := evidenceOf(r, "driver"); v != want {
			t.Errorf("driver of %s = %q, want %q (%s)", version, v, want, r.Summary)
		}
	}
}

// TestInstallsEngine checks which engines Spork installs on each system. The
// channels of llama.cpp and vLLM cover Windows on Arm64 only, and Basalt
// covers every system.
func TestInstallsEngine(t *testing.T) {
	tests := []struct {
		name     string
		id       engine.ID
		platform string
		want     bool
	}{
		{"Basalt on Windows on Arm64", engine.Basalt, "windows-arm64", true},
		{"llama.cpp on Windows on Arm64", engine.LlamaCpp, "windows-arm64", true},
		{"vLLM on Windows on Arm64", engine.VLLM, "windows-arm64", true},
		{"Basalt on Linux x86-64", engine.Basalt, "linux-x64", true},
		{"llama.cpp on Linux x86-64", engine.LlamaCpp, "linux-x64", false},
		{"vLLM on Linux x86-64", engine.VLLM, "linux-x64", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := installsEngine(tt.id, tt.platform); got != tt.want {
				t.Errorf("installsEngine(%s, %s) = %t, want %t", tt.id, tt.platform, got, tt.want)
			}
		})
	}
}

// TestEngineCheckBrokenCopyAdvice checks the explanation of a copy that cannot
// run, word for word, on each system. Where Spork does not install the engine,
// the advice is to remove the copy from Spork.
func TestEngineCheckBrokenCopyAdvice(t *testing.T) {
	const basaltAdvice = "Open the Engines tab of the Models page and install Basalt again. The install puts the missing libraries beside the program."
	tests := []struct {
		name     string
		id       engine.ID
		platform string
		problem  engine.Problem
		want     string
	}{
		{"llama.cpp on Linux x86-64", engine.LlamaCpp, "linux-x64", llamaServerMissing,
			"Spork does not install llama.cpp on this system. To clear this finding, open the Engines tab of the Models page. Under Details and sources of llama.cpp, select Remove from Spork."},
		{"vLLM on Linux x86-64", engine.VLLM, "linux-x64", vllmTorchMissing,
			"Spork does not install vLLM on this system. To clear this finding, open the Engines tab of the Models page. Under Details and sources of vLLM, select Remove from Spork."},
		{"Basalt on Linux x86-64", engine.Basalt, "linux-x64", basaltDLLMissing, basaltAdvice},
		{"llama.cpp on Windows on Arm64", engine.LlamaCpp, "windows-arm64",
			engine.Problem{Code: "not_runnable", Message: "llama-server.exe did not run."},
			"Open the Engines tab of the Models page and install llama.cpp again."},
		{"vLLM on Windows on Arm64", engine.VLLM, "windows-arm64", vllmTorchMissing,
			"Open the Engines tab of the Models page and install vLLM again."},
		{"Basalt on Windows on Arm64", engine.Basalt, "windows-arm64", basaltDLLMissing, basaltAdvice},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := engRecord(t, tt.id, "copy", engine.HealthBroken, "b5000", tt.problem)
			src := engSource(map[engine.ID][]enginemgr.Record{tt.id: {rec}}, nil)
			r := engRunOn(t, src, tt.id, tt.platform)
			if r.Status != apitypes.DoctorWarn {
				t.Errorf("status = %s, want warn", r.Status)
			}
			if r.Explanation != tt.want {
				t.Errorf("explanation = %q\nwant %q", r.Explanation, tt.want)
			}
		})
	}
}

// TestEngineCheckNeverSaysToInstallAnUncoveredEngine checks that a check on
// Linux x86-64 never tells the user to install an engine that Spork does not
// install there. The text of a problem stays out of the evidence, and the
// Windows half shows that the same problem keeps its text where Spork installs
// the engine.
func TestEngineCheckNeverSaysToInstallAnUncoveredEngine(t *testing.T) {
	installSentence := regexp.MustCompile(`(?i)\binstall\b`)
	tests := []struct {
		name        string
		id          engine.ID
		health      engine.Health
		problem     engine.Problem
		explanation string
	}{
		{"a broken llama.cpp", engine.LlamaCpp, engine.HealthBroken, llamaServerMissing,
			"Spork does not install llama.cpp on this system. To clear this finding, open the Engines tab of the Models page. Under Details and sources of llama.cpp, select Remove from Spork."},
		{"a broken vLLM", engine.VLLM, engine.HealthBroken, vllmTorchMissing,
			"Spork does not install vLLM on this system. To clear this finding, open the Engines tab of the Models page. Under Details and sources of vLLM, select Remove from Spork."},
		{"a llama.cpp with a missing library", engine.LlamaCpp, engine.HealthBroken,
			engine.Problem{Code: "server_library_missing", Message: "llama-server-impl.dll is missing beside llama-server.exe, so the program cannot start. Install the copy again."},
			"Spork does not install llama.cpp on this system. To clear this finding, open the Engines tab of the Models page. Under Details and sources of llama.cpp, select Remove from Spork."},
		{"a degraded llama.cpp", engine.LlamaCpp, engine.HealthDegraded, llamaCUDABackend,
			"Open the Engines tab of the Models page to see the problem."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := engRecord(t, tt.id, "copy", tt.health, "b5000", tt.problem)
			src := engSource(map[engine.ID][]enginemgr.Record{tt.id: {rec}}, nil)

			r := engRunOn(t, src, tt.id, "linux-x64")
			if r.Explanation != tt.explanation {
				t.Errorf("explanation = %q, want %q", r.Explanation, tt.explanation)
			}
			if v, _ := evidenceOf(r, "problem"); v != tt.problem.Code {
				t.Errorf("problem = %q, want the code alone", v)
			}
			text := strings.Join([]string{r.Summary, r.Explanation}, "\n")
			for _, e := range r.Evidence {
				text += "\n" + e.Value
			}
			text = strings.ReplaceAll(text, "Spork does not install "+engNameOf(tt.id)+" on this system.", "")
			if installSentence.MatchString(text) {
				t.Errorf("text says to install %s: %q", engNameOf(tt.id), text)
			}

			w := engRunOn(t, src, tt.id, "windows-arm64")
			want := tt.problem.Code + ": " + tt.problem.Message
			if v, _ := evidenceOf(w, "problem"); v != want {
				t.Errorf("windows problem = %q, want %q", v, want)
			}
		})
	}
}

// TestEngineChecksUseThisSystem checks that the checks of the engines use the
// system that Spork runs on. CI runs this test on Linux x86-64 and on Windows
// on Arm64, so a fixed system fails on one of them.
func TestEngineChecksUseThisSystem(t *testing.T) {
	rec := engRecord(t, engine.VLLM, "vllm", engine.HealthBroken, "0.10.0", vllmTorchMissing)
	src := engSource(map[engine.ID][]enginemgr.Record{engine.VLLM: {rec}}, nil)
	got := engRun(t, src, engine.VLLM)
	want := engRunOn(t, src, engine.VLLM, enginemgr.Platform())
	if got.Explanation != want.Explanation {
		t.Errorf("explanation = %q, want %q on %s", got.Explanation, want.Explanation, enginemgr.Platform())
	}
}

// TestEngineCheckShowsTheAgeOfKeptFacts checks that the check of an engine
// shows the age of the kept GPU facts as one row after the driver row. The
// status and the summary do not change. A profile with its own devices has the
// rows of before, and a profile that cannot be read has no such row (D1560).
func TestEngineCheckShowsTheAgeOfKeptFacts(t *testing.T) {
	healthy := engRecord(t, engine.Basalt, "basalt", engine.HealthOK, "0.10.0")
	src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {healthy}}, nil)
	fresh := engRunProfile(t, src, fixedProfile(sparkProfile()), engine.Basalt)
	kept := engRunProfile(t, src, fixedProfile(keptProfile()), engine.Basalt)

	if kept.Status != fresh.Status || kept.Summary != fresh.Summary {
		t.Errorf("kept = %s %q, want the status and summary of the fresh read, %s %q",
			kept.Status, kept.Summary, fresh.Status, fresh.Summary)
	}
	labels := func(r Result) []string {
		var out []string
		for _, e := range r.Evidence {
			out = append(out, e.Label)
		}
		return out
	}
	var want []string
	for _, label := range labels(fresh) {
		want = append(want, label)
		if label == "driver" {
			want = append(want, "GPU facts")
		}
	}
	if got := labels(kept); !reflect.DeepEqual(got, want) {
		t.Errorf("kept labels = %q, want %q", got, want)
	}
	if v, _ := evidenceOf(kept, "GPU facts"); v != "3 minutes old, because the NVIDIA tool did not answer in time" {
		t.Errorf("GPU facts = %q", v)
	}
	if _, ok := evidenceOf(fresh, "GPU facts"); ok {
		t.Errorf("a read with its own devices has a row about kept facts: %q", labels(fresh))
	}

	unread := engRunProfile(t, src, failingProfile(), engine.Basalt)
	if _, ok := evidenceOf(unread, "GPU facts"); ok {
		t.Errorf("a profile that cannot be read has a row about kept facts: %q", labels(unread))
	}
}
