package doctor

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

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

// engRecord returns a recorded copy in a folder under t.TempDir.
func engRecord(t *testing.T, id engine.ID, name string, health engine.Health, version string, problems ...engine.Problem) enginemgr.Record {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	return enginemgr.Record{
		ID: enginemgr.RecordID(id, dir), Engine: id, Dir: dir, Root: dir,
		Executable: filepath.Join(dir, "program.exe"), Version: version, Health: health,
		Problems: problems, Checked: exampleTime,
	}
}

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

// engRun runs the check of one engine of the source.
func engRun(t *testing.T, src *EngineSource, id engine.ID) Result {
	t.Helper()
	for _, c := range engineChecks(src) {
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
	broken := engRecord(t, engine.LlamaCpp, "llama", engine.HealthBroken, "b5000")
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
	rec := engRecord(t, engine.Basalt, "basalt", engine.HealthBroken, "0.10.0",
		engine.Problem{Code: "library_missing", Message: "The library cublas64_13.dll is missing."},
		engine.Problem{Code: "library_missing", Message: "The library cublasLt64_13.dll is missing."})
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

func TestEngineCheckLlamaCppRuntimeMissingGivesFN50(t *testing.T) {
	rec := engRecord(t, engine.LlamaCpp, "llama", engine.HealthBroken, "b5000",
		engine.Problem{Code: "cuda_runtime_missing", Message: "The CUDA runtime is missing."})
	src := engSource(map[engine.ID][]enginemgr.Record{engine.LlamaCpp: {rec}}, nil)
	if r := engRun(t, src, engine.LlamaCpp); r.FieldNote != "FN-50" {
		t.Errorf("field note = %q, want FN-50", r.FieldNote)
	}
}

func TestEngineCheckIsCalm(t *testing.T) {
	ok := engRecord(t, engine.Basalt, "basalt-ok", engine.HealthOK, "0.10.0")
	llama := engRecord(t, engine.LlamaCpp, "llama-ok", engine.HealthOK, "b5000")
	broken := engRecord(t, engine.Basalt, "basalt-broken", engine.HealthBroken, "0.9.0")
	degraded := engRecord(t, engine.Basalt, "basalt-degraded", engine.HealthDegraded, "0.10.0",
		engine.Problem{Code: "slow_disk", Message: "The folder is on a slow disk."})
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
	t.Run("a degraded copy gives its first problem as the explanation", func(t *testing.T) {
		src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {degraded}}, nil)
		if r := engRun(t, src, engine.Basalt); r.Explanation != "The folder is on a slow disk." {
			t.Errorf("explanation = %q", r.Explanation)
		}
	})
}

func TestEngineCheckHidesTheProbeFailedMessage(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "private", "basalt")
	rec := engRecord(t, engine.Basalt, "basalt", engine.HealthBroken, "0.10.0",
		engine.Problem{Code: "probe_failed", Message: "Spork could not start " + filepath.Join(folder, "basalt.exe")})
	src := engSource(map[engine.ID][]enginemgr.Record{engine.Basalt: {rec}}, nil)
	r := engRun(t, src, engine.Basalt)
	assertNoFolder(t, r, folder)
	if strings.Contains(r.Summary+r.Explanation, folder) {
		t.Errorf("summary or explanation holds the folder: %q %q", r.Summary, r.Explanation)
	}
	if v, _ := evidenceOf(r, "problem"); v != "probe_failed: "+probeFailedText {
		t.Errorf("problem = %q, want the fixed text", v)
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
	if got := engineChecks(nil); len(got) != 0 {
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
		{"none", []engine.Problem{{Code: "other", Message: "Something else."}}, nil},
		{"two names, once each", []engine.Problem{
			{Code: "library_missing", Message: "cublas64_13.dll is missing."},
			{Code: "library_missing", Message: "cublasLt64_13.dll and cublas64_13.dll are missing."},
		}, []string{"cublas64_13.dll", "cublasLt64_13.dll"}},
		{"a probe failure is left out", []engine.Problem{
			{Code: "probe_failed", Message: "Spork could not read " + filepath.Join("x", "hidden.dll")},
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

// assertNoFolder fails when an evidence value, the summary or the
// explanation holds the folder.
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
