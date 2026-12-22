package bench

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine/fake"
)

func TestResultsAreListedNewestFirstAndTheOldestRemoved(t *testing.T) {
	clock := fake.NewManualClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	h := engineHandler(t, fake.Config{Speed: 25, PromptSpeed: 500, Clock: clock})
	s := newService(t, h, &fakeInstances{ready: true, target: exampleTarget()}, clock,
		func(o *Options) { o.Keep = 2; o.Runs = 1 })

	var ids []string
	for range 3 {
		// The clock moves on between the runs, so the IDs differ in their time.
		clock.Advance(time.Minute)
		run, err := s.Start(context.Background())
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		waitEnded(t, s, run.ID)
		ids = append(ids, run.ID)
	}

	list, err := s.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list.Keep != 2 {
		t.Errorf("keep = %d, want 2", list.Keep)
	}
	if len(list.Results) != 2 {
		t.Fatalf("results = %d, want 2", len(list.Results))
	}
	if list.Results[0].ID != ids[2] || list.Results[1].ID != ids[1] {
		t.Errorf("results = %s, %s; want %s, %s (newest first)", list.Results[0].ID, list.Results[1].ID, ids[2], ids[1])
	}
	_, err = s.Get(context.Background(), ids[0])
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeBenchNotFound {
		t.Errorf("Get of the oldest run = %v, want code %s", err, apitypes.CodeBenchNotFound)
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatalf("read the folder: %v", err)
	}
	jsons := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			jsons++
		}
	}
	if jsons != 2 {
		t.Errorf("the folder holds %d result files, want 2", jsons)
	}
}

func TestGetRefusesANameThatIsNoRunID(t *testing.T) {
	clock := fake.NewManualClock(time.Unix(0, 0))
	s := newService(t, engineHandler(t, fake.Config{Clock: clock}), &fakeInstances{ready: true, target: exampleTarget()}, clock)
	for _, id := range []string{"../x", "b-1", "b-20260101-000000-ZZZZZZZZ", ""} {
		_, err := s.Get(context.Background(), id)
		var coded *Error
		if !errors.As(err, &coded) || coded.Code != apitypes.CodeBenchNotFound {
			t.Errorf("Get(%q) = %v, want code %s", id, err, apitypes.CodeBenchNotFound)
		}
	}
}

func TestListSkipsAFileThatCannotBeRead(t *testing.T) {
	clock := fake.NewManualClock(time.Unix(0, 0))
	s := newService(t, engineHandler(t, fake.Config{Clock: clock}), &fakeInstances{ready: true, target: exampleTarget()}, clock)
	if err := os.WriteFile(filepath.Join(s.dir, "b-20260101-000000-0a0b0c0d.json"), []byte("not json"), 0o600); err != nil {
		t.Fatalf("write the broken file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "notes.txt"), []byte("notes"), 0o600); err != nil {
		t.Fatalf("write the notes: %v", err)
	}
	list, err := s.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list.Results) != 0 {
		t.Errorf("results = %d, want none", len(list.Results))
	}
}

// TestAnOldRunWithoutTheLoadTimeReadsAndSaysNotRecorded reads a run that was
// saved before Spork stored the load time. The run has no load_seconds field,
// so the report writes the value as not recorded.
func TestAnOldRunWithoutTheLoadTimeReadsAndSaysNotRecorded(t *testing.T) {
	clock := fake.NewManualClock(time.Unix(0, 0))
	s := newService(t, engineHandler(t, fake.Config{Clock: clock}), &fakeInstances{ready: true, target: exampleTarget()}, clock)
	old := `{"id":"b-20260101-000000-0a0b0c0d","state":"done","started_at":"2026-01-01T00:00:00Z",` +
		`"suite":"spork-bench-1","target":{"instance_id":"i-gone0001","model":"demo-chat",` +
		`"model_name":"Demo Chat 1B","served_name":"demo-chat","engine":"fake","engine_name":"Fake engine",` +
		`"engine_version":"0.0.1-test","context_length":8192,"launch_settings":{}},` +
		`"machine":{"driver_version":"600.01"},"cases":[]}`
	if err := os.WriteFile(filepath.Join(s.dir, "b-20260101-000000-0a0b0c0d.json"), []byte(old), 0o600); err != nil {
		t.Fatalf("write the old run: %v", err)
	}
	run, err := s.Get(context.Background(), "b-20260101-000000-0a0b0c0d")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if run.State != apitypes.BenchDone {
		t.Errorf("state = %q, want done", run.State)
	}
	if run.Target.LoadSeconds != nil {
		t.Errorf("LoadSeconds = %v, want nil for a run saved before the load time", *run.Target.LoadSeconds)
	}
	got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Runs: []ReportRun{{Run: run}}})
	wantContains(t, got.Markdown, "| "+notRecorded+" | 600.01 |")
}

// TestAnOldRunKeepsItsSystemNotRecorded reads a run that was saved before the
// system fields. Spork reads it, lists it, and does not rewrite its file.
func TestAnOldRunKeepsItsSystemNotRecorded(t *testing.T) {
	clock := fake.NewManualClock(time.Unix(0, 0))
	s := newService(t, engineHandler(t, fake.Config{Clock: clock}), &fakeInstances{ready: true, target: exampleTarget()}, clock)
	const id = "b-20260101-000000-0a0b0c0d"
	old := `{"id":"` + id + `","state":"done","started_at":"2026-01-01T00:00:00Z",` +
		`"suite":"spork-bench-1","target":{"instance_id":"i-gone0001","model":"demo-chat",` +
		`"model_name":"Demo Chat 1B","served_name":"demo-chat","engine":"fake","engine_name":"Fake engine",` +
		`"engine_version":"0.0.1-test","context_length":8192,"launch_settings":{}},` +
		`"machine":{"maker":"Example Maker","product":"Example Laptop 14","gpu":"Example GPU",` +
		`"driver_version":"600.01","gpu_memory_share_bytes":68719476736},"cases":[]}`
	path := filepath.Join(s.dir, id+".json")
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatalf("write the old run: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the old run: %v", err)
	}

	run, err := s.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	wantMachine := apitypes.BenchMachine{Maker: "Example Maker", Product: "Example Laptop 14", GPU: "Example GPU",
		DriverVersion: "600.01", GPUMemoryShareBytes: 64 << 30}
	if !reflect.DeepEqual(run.Machine, wantMachine) {
		t.Errorf("machine = %+v, want %+v", run.Machine, wantMachine)
	}
	list, err := s.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list.Results) != 1 || !reflect.DeepEqual(list.Results[0].Machine, wantMachine) {
		t.Errorf("list = %+v, want one run with machine %+v", list.Results, wantMachine)
	}
	data, err := json.Marshal(run.Machine)
	if err != nil {
		t.Fatalf("marshal the machine: %v", err)
	}
	for _, key := range []string{`"os"`, `"arch"`, `"wsl2"`, `"ram_bytes"`, `"memory_kind"`} {
		if strings.Contains(string(data), key) {
			t.Errorf("the machine of an old run holds the key %s: %s", key, data)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the old run again: %v", err)
	}
	if string(before) != string(after) {
		t.Error("reading the old run rewrote its file")
	}
}

// TestARunWithAFieldOfALaterVersionReads reads a run file that holds a field
// this version does not know. The run opens and keeps the fields it knows.
func TestARunWithAFieldOfALaterVersionReads(t *testing.T) {
	clock := fake.NewManualClock(time.Unix(0, 0))
	s := newService(t, engineHandler(t, fake.Config{Clock: clock}), &fakeInstances{ready: true, target: exampleTarget()}, clock)
	const id = "b-20260101-000000-0a0b0c0d"
	later := `{"id":"` + id + `","state":"done","started_at":"2026-01-01T00:00:00Z",` +
		`"suite":"spork-bench-1","future_top_field":true,` +
		`"target":{"instance_id":"i-gone0001","model":"demo-chat",` +
		`"model_name":"Demo Chat 1B","served_name":"demo-chat","engine":"fake","engine_name":"Fake engine",` +
		`"engine_version":"0.0.1-test","context_length":8192,"launch_settings":{}},` +
		`"machine":{"product":"Example Laptop 14","os":"linux","future_machine_field":"example","wsl2":true},` +
		`"cases":[]}`
	if err := os.WriteFile(filepath.Join(s.dir, id+".json"), []byte(later), 0o600); err != nil {
		t.Fatalf("write the run: %v", err)
	}
	run, err := s.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if run.Machine.Product != "Example Laptop 14" || run.Machine.OS != "linux" || run.Machine.WSL2 == nil || !*run.Machine.WSL2 {
		t.Errorf("machine = %+v, want the known fields", run.Machine)
	}
}

// TestAStoredNegativeLoadTimeReadsAndSaysNotRecorded reads a hand-written run
// whose load time is negative. The report does not show the value.
func TestAStoredNegativeLoadTimeReadsAndSaysNotRecorded(t *testing.T) {
	clock := fake.NewManualClock(time.Unix(0, 0))
	s := newService(t, engineHandler(t, fake.Config{Clock: clock}), &fakeInstances{ready: true, target: exampleTarget()}, clock)
	bad := `{"id":"b-20260101-000000-0a0b0c0d","state":"done","started_at":"2026-01-01T00:00:00Z",` +
		`"suite":"spork-bench-1","target":{"instance_id":"i-gone0001","model":"demo-chat",` +
		`"model_name":"Demo Chat 1B","served_name":"demo-chat","engine":"fake","engine_name":"Fake engine",` +
		`"engine_version":"0.0.1-test","context_length":8192,"launch_settings":{},"load_seconds":-5},` +
		`"machine":{"driver_version":"600.01"},"cases":[]}`
	if err := os.WriteFile(filepath.Join(s.dir, "b-20260101-000000-0a0b0c0d.json"), []byte(bad), 0o600); err != nil {
		t.Fatalf("write the run: %v", err)
	}
	run, err := s.Get(context.Background(), "b-20260101-000000-0a0b0c0d")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got := RenderReport(ReportInput{Now: reportNow, Version: reportVersion, Runs: []ReportRun{{Run: run}}})
	wantContains(t, got.Markdown, "| "+notRecorded+" | 600.01 |")
}
