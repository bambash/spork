package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/notify"
	"github.com/bambash/spork/internal/prep"
)

// TestAFailedConversionRaisesANotification: a conversion that fails on the
// daemon's own wiring raises one prep_failed, and the file of the
// notifications holds no path of a folder.
func TestAFailedConversionRaisesANotification(t *testing.T) {
	home := t.TempDir()
	models := t.TempDir()
	file := filepath.Join(t.TempDir(), "invented.gguf")
	writeFile(t, file, []byte("x"))
	w := &wiring{
		layout: config.Layout{Home: home},
		log:    testLogger(&syncBuffer{}),
		clock:  realClock{},
		hub:    events.NewHub(),
	}
	if err := os.MkdirAll(w.layout.StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	// The followers write the notices to the state folder. They must end
	// before the temporary folder is removed, also when the test fails.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
		defer cancel()
		if err := w.shutdownServices(ctx); err != nil {
			t.Errorf("shut the followers down: %v", err)
		}
	})
	center := startNotifications(t.Context(), w)

	opts, err := prepOptions(w, prepDeps{installs: fakeBasaltInstalls{}, fetch: fetch.New(fetch.Options{}), fleet: &fakePrepFleet{}})
	if err != nil {
		t.Fatalf("prepOptions: %v", err)
	}
	opts.ModelsDir = func() string { return models }
	opts.Sources = oneSource{src: prep.Source{
		ModelID: "gguf-invented", Title: "Invented", Kind: prep.SourceGGUF, Path: file, Files: []string{file},
		Bytes: 1, Architecture: "deepseek41", Stamp: "1:1:0",
	}}
	opts.Engines = prepEngines{installs: fakeBasaltInstalls{in: engine.Installation{Version: "v0.10.0", Root: home, Health: engine.HealthOK}}}
	opts.Converters = readyConverter{script: filepath.Join(home, "convert.py")}
	opts.Procs = &startRecorder{}
	opts.Fleet = idleFleet{}
	opts.Memory = idleMemory{}
	opts.System = idleSystem
	opts.FreeSpace = func(string) (uint64, error) { return 1 << 40, nil }
	svc, err := prep.New(opts)
	if err != nil {
		t.Fatalf("prep.New: %v", err)
	}
	w.onShutdown("prep", svc.Close)
	if _, err := svc.Start(t.Context(), apitypes.PrepRequest{ModelID: "gguf-invented", RecipeID: "gguf-deepseek41"}); err != nil {
		t.Fatalf("Start: %v", err)
	}

	// The fake converter refuses to start, so the job fails with a fixed
	// message. The notice arrives through the hub and the follower.
	const wantReason = "The converter did not start."
	deadline := time.Now().Add(10 * time.Second)
	for {
		list := center.List(t.Context()).Notifications
		if len(list) == 1 {
			n := list[0]
			if n.Kind != apitypes.NotifyKindPrepFailed || n.Params[apitypes.NotifyParamMessage] != wantReason {
				t.Fatalf("notification = %+v, want prep_failed with the reason of the converter", n)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("notifications = %+v, want one prep_failed", list)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// A notice is in the list before it is in the file. The shutdown waits
	// for the write.
	if err := w.shutdownServices(t.Context()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(w.layout.StateDir(), notify.FileName))
	if err != nil {
		t.Fatalf("read the notifications: %v", err)
	}
	if !strings.Contains(string(raw), "prep_failed") {
		t.Fatalf("the file has no prep_failed: %s", raw)
	}
	for _, folder := range []string{home, models} {
		escaped, err := json.Marshal(folder)
		if err != nil {
			t.Fatal(err)
		}
		for _, form := range []string{folder, string(escaped[1 : len(escaped)-1])} {
			if strings.Contains(string(raw), form) {
				t.Errorf("the file of the notifications holds the folder %q", form)
			}
		}
	}
}

// TestAnInterruptedConversionRaisesOneNotification: a conversion that was running
// when Spork stopped without a stop raises one prep_interrupted at the next start.
// A later start that finds the same job raises nothing new.
func TestAnInterruptedConversionRaisesOneNotification(t *testing.T) {
	home := t.TempDir()
	models := t.TempDir()
	const jobID = "p-0123456789ab"
	layout := config.Layout{Home: home}
	if err := os.MkdirAll(layout.StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	// The state of a job that was running: no converter process was saved, so
	// the start settles it without a signal.
	running := map[string]any{
		"running": map[string]any{
			"job_id":   jobID,
			"work_dir": filepath.Join(models, ".spork-prep", jobID),
			"record": map[string]any{
				"job_id":       jobID,
				"model_id":     "gguf-invented",
				"source_title": "Invented",
				"output_name":  "Example-27B-NVFP4",
				"state":        apitypes.PrepJobRunning,
			},
		},
	}
	saveRunningState := func() {
		raw, err := json.Marshal(running)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(layout.StateDir(), "prep.json"), raw)
	}
	// oneStart runs the start of the daemon on the same home: the notifications,
	// then the prep service and its recovery, in the order of buildServices.
	oneStart := func(t *testing.T) (*wiring, *notify.Center) {
		t.Helper()
		w := &wiring{
			layout: layout,
			log:    testLogger(&syncBuffer{}),
			clock:  realClock{},
			hub:    events.NewHub(),
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
			defer cancel()
			if err := w.shutdownServices(ctx); err != nil {
				t.Errorf("shut the followers down: %v", err)
			}
		})
		center := startNotifications(t.Context(), w)
		opts, err := prepOptions(w, prepDeps{installs: fakeBasaltInstalls{}, fetch: fetch.New(fetch.Options{}), fleet: &fakePrepFleet{}})
		if err != nil {
			t.Fatalf("prepOptions: %v", err)
		}
		opts.ModelsDir = func() string { return models }
		opts.Sources = oneSource{src: prep.Source{
			ModelID: "gguf-invented", Title: "Invented", Kind: prep.SourceGGUF, Path: filepath.Join(home, "invented.gguf"),
			Bytes: 1, Architecture: "deepseek41", Stamp: "1:1:0",
		}}
		opts.Engines = prepEngines{installs: fakeBasaltInstalls{in: engine.Installation{Version: "v0.10.0", Root: home, Health: engine.HealthOK}}}
		opts.Converters = readyConverter{script: filepath.Join(home, "convert.py")}
		opts.Procs = &startRecorder{}
		opts.Fleet = idleFleet{}
		opts.Memory = idleMemory{}
		opts.System = idleSystem
		opts.FreeSpace = func(string) (uint64, error) { return 1 << 40, nil }
		svc, err := prep.New(opts)
		if err != nil {
			t.Fatalf("prep.New: %v", err)
		}
		w.onShutdown("prep", svc.Close)
		if err := svc.Recover(t.Context()); err != nil {
			t.Fatalf("Recover: %v", err)
		}
		return w, center
	}

	saveRunningState()
	w, center := oneStart(t)
	deadline := time.Now().Add(10 * time.Second)
	for len(center.List(t.Context()).Notifications) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the interrupted conversion raised no notification")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := w.shutdownServices(t.Context()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(layout.StateDir(), notify.FileName))
	if err != nil {
		t.Fatalf("read the notifications: %v", err)
	}
	if !strings.Contains(string(raw), "prep_interrupted") {
		t.Fatalf("the file has no prep_interrupted: %s", raw)
	}
	for _, folder := range []string{home, models} {
		escaped, err := json.Marshal(folder)
		if err != nil {
			t.Fatal(err)
		}
		for _, form := range []string{folder, string(escaped[1 : len(escaped)-1])} {
			if strings.Contains(string(raw), form) {
				t.Errorf("the file of the notifications holds the folder %q", form)
			}
		}
	}

	// The same job found again at a later start: the key of the job keeps one
	// notification.
	saveRunningState()
	w, center = oneStart(t)
	if err := w.shutdownServices(t.Context()); err != nil {
		t.Fatal(err)
	}
	list := center.List(t.Context()).Notifications
	if len(list) != 1 || list[0].Kind != apitypes.NotifyKindPrepInterrupted {
		t.Errorf("after a second start, notifications = %+v, want one prep_interrupted", list)
	}
}
