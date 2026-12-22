package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/config/configtest"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/prep"
)

// pairEngines reports the Basalt copy of the test, which needs no program.
type pairEngines struct{ root string }

func (e pairEngines) Basalt(context.Context) (prep.Engine, error) {
	return prep.Engine{Version: "v0.10.0", Root: e.root, Python: pythonPath(e.root, "windows"), Healthy: true, Default: true}, nil
}

// pairConverters reports a ready converter with no download.
type pairConverters struct{ script string }

func (c pairConverters) State(string, prep.Engine) string { return apitypes.PrepConverterReady }

func (c pairConverters) Ensure(context.Context, string, prep.Engine, func(done, total int64)) (prep.Converter, error) {
	return prep.Converter{Script: c.script, Version: "0.10.0", Commit: "0123456789abcdef0123456789abcdef01234567"}, nil
}

// pair is a real fleet and a real prep service, wired as the daemon wires
// them. Only the processes and the converter are fakes: the engine process
// table and the converter process table record and wait, and nothing runs.
type pair struct {
	mgr *fleet.Manager
	svc *prep.Service
	// engines is the process table of the engine, and converter that of the
	// conversion. recordingProcs satisfies both interfaces.
	engines   *recordingProcs
	converter *recordingProcs
	modelID   string
	// ended holds the IDs of the prep jobs that ended.
	mu    sync.Mutex
	ended map[string]bool
}

// newPair builds the pair. The prep service gets the fleet adapter of
// prepOptions, and the fleet gets the check of the service: the same two
// calls that buildPrep makes.
func newPair(t *testing.T) *pair {
	t.Helper()
	buf := &syncBuffer{}
	log := testLogger(buf)
	root := writeBasaltCopy(t)
	models := t.TempDir()
	writeTestPack(t, filepath.Join(models, "tern-9b.basalt"), testMeta("Tern 9B", "tern", 8192))
	src := newMachineSourcesWith(machineDeps{
		engines:    []engine.Engine{basaltFor(log)},
		engineDirs: []string{root},
		modelDirs:  []string{models},
		getenv:     func(string) string { return "" },
		log:        log,
	})
	p := &pair{engines: newRecordingProcs(), converter: newRecordingProcs(), ended: map[string]bool{}}
	p.mgr = machineFleet(t, src, p.engines, log)
	list, err := p.mgr.Models(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("models = %+v, %v; want one", list, err)
	}
	p.modelID = list[0].ID

	w := &wiring{layout: config.Layout{Home: configtest.Home(t)}, log: log, clock: realClock{}, hub: events.NewHubWithClock(time.Now)}
	if err := w.layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	opts, err := prepOptions(w, prepDeps{installs: fakeBasaltInstalls{}, fetch: fetch.New(fetch.Options{}), fleet: p.mgr})
	if err != nil {
		t.Fatalf("prepOptions: %v", err)
	}
	file := filepath.Join(t.TempDir(), "invented.gguf")
	writeFile(t, file, []byte("x"))
	opts.ModelsDir = func() string { return t.TempDir() }
	opts.Sources = oneSource{src: prep.Source{
		ModelID: "gguf-invented", Title: "Invented", Kind: prep.SourceGGUF, Path: file, Files: []string{file},
		Bytes: 1, Architecture: "deepseek41", Stamp: "1:1:0",
	}}
	opts.Engines = pairEngines{root: root}
	opts.Converters = pairConverters{script: filepath.Join(root, "convert.py")}
	opts.Procs = p.converter
	opts.Memory = idleMemory{}
	opts.System = idleSystem
	opts.FreeSpace = func(string) (uint64, error) { return 1 << 40, nil }
	opts.OnEnd = func(job apitypes.PrepJob) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.ended[job.ID] = true
	}
	svc, err := prep.New(opts)
	if err != nil {
		t.Fatalf("prep.New: %v", err)
	}
	p.svc = svc
	p.mgr.SetPrepCheck(svc.Running)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = svc.Close(ctx)
		_ = p.mgr.Close(ctx)
	})
	return p
}

// jobEnded reports whether the prep job has ended.
func (p *pair) jobEnded(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ended[id]
}

// waitUntil polls cond until it holds. It fails the test after ten seconds.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// startPrep starts a conversion of the test model.
func (p *pair) startPrep(t *testing.T) (apitypes.PrepJob, error) {
	t.Helper()
	return p.svc.Start(context.Background(), apitypes.PrepRequest{ModelID: "gguf-invented", RecipeID: "gguf-deepseek41"})
}

// startModel starts the test model on the fleet.
func (p *pair) startModel() (apitypes.Instance, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return p.mgr.Start(ctx, fleet.StartRequest{Model: p.modelID})
}

// stopModel stops an instance and waits until it has ended.
func (p *pair) stopModel(t *testing.T, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := p.mgr.Stop(ctx, id); err != nil {
		t.Fatalf("Stop %s: %v", id, err)
	}
	waitUntil(t, "the instance to end", func() bool {
		inst, ok := p.mgr.Get(id)
		return ok && inst.State != apitypes.InstanceStarting && inst.State != apitypes.InstanceLoading &&
			inst.State != apitypes.InstanceReady && inst.State != apitypes.InstanceStopping && inst.State != apitypes.InstanceQueued
	})
}

// cancelJob cancels a prep job and waits until it has ended.
func (p *pair) cancelJob(t *testing.T, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := p.svc.Cancel(ctx, id); err != nil {
		t.Fatalf("Cancel %s: %v", id, err)
	}
	waitUntil(t, "the job to end", func() bool { return p.jobEnded(id) })
}

// wantFleetCode checks that err is a fleet error with the code, and returns it.
func wantFleetCode(t *testing.T, err error, code string) *fleet.Error {
	t.Helper()
	var fe *fleet.Error
	if !errors.As(err, &fe) || fe.Code != code {
		t.Fatalf("error = %v, want a fleet error with the code %s", err, code)
	}
	return fe
}

// prepRefusedByFleet reports whether a conversion was refused because a model
// is in use or a model start is under way.
func prepRefusedByFleet(err error) bool {
	var perr *prep.Error
	return errors.As(err, &perr) && (perr.Code == apitypes.CodePrepJobRunning || perr.Code == apitypes.CodePrepModelLoaded)
}

// wantPrepCode checks that err is a prep error with the code.
func wantPrepCode(t *testing.T, err error, code string) {
	t.Helper()
	var perr *prep.Error
	if !errors.As(err, &perr) || perr.Code != code {
		t.Fatalf("error = %v, want the prep code %s", err, code)
	}
}

// TestPrepJobRefusesAModelStartAndNoEngineStarts: while a conversion runs, a
// model start is refused with prep_job_running, the job as its detail, and no
// engine process starts.
func TestPrepJobRefusesAModelStartAndNoEngineStarts(t *testing.T) {
	p := newPair(t)
	job, err := p.startPrep(t)
	if err != nil {
		t.Fatalf("prep Start: %v", err)
	}
	waitUntil(t, "the converter to start", func() bool { return len(p.converter.started()) == 1 })

	_, err = p.startModel()
	coded := wantFleetCode(t, err, apitypes.CodePrepJobRunning)
	if coded.Detail["job"] != job.ID {
		t.Errorf("detail = %v, want the job %s", coded.Detail, job.ID)
	}
	if n := len(p.engines.started()); n != 0 {
		t.Errorf("%d engine processes started while a conversion runs, want none", n)
	}
	p.cancelJob(t, job.ID)
}

// TestAModelStartRefusesAPrepJob: while a model start is under way, a
// conversion is refused before any converter starts.
func TestAModelStartRefusesAPrepJob(t *testing.T) {
	p := newPair(t)
	inst, err := p.startModel()
	if err != nil {
		t.Fatalf("model Start: %v", err)
	}
	if _, err := p.startPrep(t); err == nil {
		t.Fatal("prep Start succeeded while a model runs")
	} else {
		wantPrepCode(t, err, apitypes.CodePrepModelLoaded)
	}
	if n := len(p.converter.started()); n != 0 {
		t.Errorf("%d converters started, want none", n)
	}
	p.stopModel(t, inst.ID)
}

// TestPrepAndModelStartsAtOnceNeverBothRun: in each round, a conversion and a
// model start are asked at the same moment. In no round do both go ahead, and
// the rounds show each outcome.
func TestPrepAndModelStartsAtOnceNeverBothRun(t *testing.T) {
	p := newPair(t)
	const rounds = 50
	var prepRuns, modelRuns, bothRefused int
	for round := range rounds {
		before := len(p.converter.started())
		var job apitypes.PrepJob
		var prepErr, modelErr error
		var inst apitypes.Instance
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			job, prepErr = p.startPrep(t)
		}()
		go func() {
			defer wg.Done()
			<-start
			inst, modelErr = p.startModel()
		}()
		close(start)
		wg.Wait()

		if modelErr != nil {
			wantFleetCode(t, modelErr, apitypes.CodePrepJobRunning)
		}
		// A conversion that got past its start runs until the converter starts
		// or the check of the fleet refuses it.
		if prepErr == nil {
			waitUntil(t, "the conversion to reach the converter or to end", func() bool {
				return len(p.converter.started()) > before || p.jobEnded(job.ID)
			})
		} else if !prepRefusedByFleet(prepErr) {
			t.Fatalf("round %d: the conversion was refused with %v, want the fleet to have the model or the job", round, prepErr)
		}
		prepRan := len(p.converter.started()) > before
		modelRan := modelErr == nil
		if prepRan && modelRan {
			t.Fatalf("round %d: a conversion and a model both went ahead", round)
		}
		switch {
		case prepRan:
			prepRuns++
		case modelRan:
			modelRuns++
		default:
			bothRefused++
		}

		if prepErr == nil && !p.jobEnded(job.ID) {
			p.cancelJob(t, job.ID)
		}
		if modelRan {
			p.stopModel(t, inst.ID)
		}
		if prepErr == nil {
			waitUntil(t, "the job to end", func() bool { return p.jobEnded(job.ID) })
		}
	}
	t.Logf("%d rounds: conversion ran %d, model ran %d, both refused %d", rounds, prepRuns, modelRuns, bothRefused)
	if prepRuns+modelRuns == 0 {
		t.Error("no round had a side that ran")
	}
	if bothRefused == rounds {
		t.Error("every round refused both sides")
	}
}
