package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"spork/internal/api/apitypes"
	"spork/internal/config"
	"spork/internal/engine"
	"spork/internal/engine/basalt"
	"spork/internal/fleet"
	"spork/internal/proc"
)

// writeBasaltCopy writes the files that a copy of Basalt has, empty. Nothing
// runs these files: the tests answer for the program.
func writeBasaltCopy(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{
		"bin/basalt.exe",
		"bin/basalt-vision.exe",
		"bin/cublas64_13.dll",
		"bin/cublasLt64_13.dll",
		".venv/Scripts/python.exe",
	} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), nil)
	}
	return root
}

// scriptRunner answers the questions that the adapter asks of the program.
type scriptRunner struct{}

func (scriptRunner) Run(ctx context.Context, c basalt.Command) (basalt.Result, error) {
	if err := ctx.Err(); err != nil {
		return basalt.Result{}, err
	}
	switch strings.Join(c.Args, " ") {
	case "--version":
		return basalt.Result{Stdout: []byte("0.8.0\n")}, nil
	case "--help":
		return basalt.Result{Stderr: []byte(testMainHelp)}, nil
	case "serve --help":
		return basalt.Result{Stdout: []byte(testServeHelp)}, nil
	}
	return basalt.Result{}, fmt.Errorf("the test runner does not answer %q", c.Args)
}

const testMainHelp = "options:\n  --ctx N               the context length\n"

const testServeHelp = "options:\n" +
	"  --model MODEL         the pack\n" +
	"  --alias ALIAS         the served name\n" +
	"  --host HOST           the address\n" +
	"  --port PORT           the port\n" +
	"  --api-key-file FILE   the key file\n" +
	"  --image-remote-only   images by address only\n"

// refuseDoer answers no HTTP request, so Ready never reaches the network.
type refuseDoer struct{}

func (refuseDoer) Do(*http.Request) (*http.Response, error) {
	return nil, errors.New("no engine answers in this test")
}

// recordingProcs is a process table for the fleet. It starts no program: it
// records the specs, and a process ends when the test or the fleet stops it.
type recordingProcs struct {
	mu    sync.Mutex
	specs []proc.Spec
	done  map[proc.Identity]chan struct{}
	next  int
}

var _ fleet.Processes = (*recordingProcs)(nil)

func newRecordingProcs() *recordingProcs {
	return &recordingProcs{done: make(map[proc.Identity]chan struct{})}
}

// Start records the spec and returns a new identity.
func (p *recordingProcs) Start(_ context.Context, spec proc.Spec) (proc.Identity, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.specs = append(p.specs, spec)
	p.next++
	id := proc.Identity{PID: 4000 + p.next, Created: int64(p.next)}
	p.done[id] = make(chan struct{})
	return id, nil
}

// Stop ends the process.
func (p *recordingProcs) Stop(_ context.Context, id proc.Identity, _ proc.StopOptions) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ch, ok := p.done[id]; ok {
		select {
		case <-ch:
		default:
			close(ch)
		}
	}
	return nil
}

// Wait blocks until the process ends or ctx ends.
func (p *recordingProcs) Wait(ctx context.Context, id proc.Identity) (int, bool, error) {
	p.mu.Lock()
	ch, ok := p.done[id]
	p.mu.Unlock()
	if !ok {
		return 0, false, nil
	}
	select {
	case <-ch:
		return 0, true, nil
	case <-ctx.Done():
		return 0, false, ctx.Err()
	}
}

// Alive reports whether the process runs.
func (p *recordingProcs) Alive(id proc.Identity) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	ch, ok := p.done[id]
	if !ok {
		return false
	}
	select {
	case <-ch:
		return false
	default:
		return true
	}
}

// started returns the specs that the table started.
func (p *recordingProcs) started() []proc.Spec {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.specs)
}

// machineFleet builds a fleet over the sources, with a process table that
// records.
func machineFleet(t *testing.T, src *machineSources, procs fleet.Processes, log *slog.Logger) *fleet.Manager {
	t.Helper()
	registry, err := engine.NewRegistry(src.engines...)
	if err != nil {
		t.Fatal(err)
	}
	layout := config.Layout{Home: filepath.Join(t.TempDir(), "home")}
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	mgr, err := fleet.New(fleet.Deps{
		Engines:     registry,
		Models:      src.models,
		Installs:    src.installs,
		Procs:       procs,
		Layout:      layout,
		Ports:       config.Engines{PortMin: 40100, PortMax: 40101},
		PortFree:    func(int) bool { return true },
		Self:        filepath.Join(t.TempDir(), "spork.exe"),
		Logger:      log,
		StopOnClose: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return mgr
}

// basaltFor returns the Basalt adapter that the tests use: it runs the
// scripted program and sends no HTTP.
func basaltFor(log *slog.Logger) *basalt.Adapter {
	return basalt.New(basalt.Options{
		Runner:  scriptRunner{},
		HTTP:    refuseDoer{},
		Environ: func() []string { return nil },
		Logger:  log,
	})
}

func TestMachineSourcesListAPackAndAStartReachesThePlan(t *testing.T) {
	buf := &syncBuffer{}
	log := testLogger(buf)
	root := writeBasaltCopy(t)
	models := t.TempDir()
	pack := filepath.Join(models, "tern-9b.basalt")
	writeTestPack(t, pack, testMeta("Tern 9B", "tern", 8192))

	src := newMachineSourcesWith(machineDeps{
		engines:    []engine.Engine{basaltFor(log)},
		engineDirs: []string{root},
		modelDirs:  []string{models},
		getenv:     func(string) string { return "" },
		log:        log,
	})
	procs := newRecordingProcs()
	mgr := machineFleet(t, src, procs, log)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	list, err := mgr.Models(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("models = %+v, want one", list)
	}
	m := list[0]
	if m.Engine != "basalt" || m.Format != "basalt_pack" || m.Name != "Tern 9B" || m.ContextLength != 8192 || m.Demo {
		t.Errorf("model = %+v", m)
	}

	inst, err := mgr.Start(ctx, fleet.StartRequest{Model: m.ID})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if inst.State != apitypes.InstanceStarting {
		t.Errorf("state = %q, want starting", inst.State)
	}
	if inst.ServedName != "tern-9b" {
		t.Errorf("served name = %q, want tern-9b", inst.ServedName)
	}

	specs := procs.started()
	if len(specs) != 1 {
		t.Fatalf("started %d processes, want 1", len(specs))
	}
	spec := specs[0]
	if spec.Program != filepath.Join(root, "bin", "basalt.exe") || spec.Dir != root {
		t.Errorf("program = %q in %q", spec.Program, spec.Dir)
	}
	if len(spec.Args) < 2 || spec.Args[0] != "serve" || spec.Args[1] != pack {
		t.Errorf("args = %q, want serve and the pack", spec.Args)
	}
	if i := slices.Index(spec.Args, "--alias"); i < 0 || i+1 >= len(spec.Args) || spec.Args[i+1] != "tern-9b" {
		t.Errorf("args = %q, want --alias tern-9b", spec.Args)
	}

	if err := mgr.Close(ctx); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestMachineSourcesWithoutACopyListThePackAndRefuseTheStart(t *testing.T) {
	log := testLogger(&syncBuffer{})
	models := t.TempDir()
	writeTestPack(t, filepath.Join(models, "tern-9b.basalt"), testMeta("Tern 9B", "tern", 8192))

	src := newMachineSourcesWith(machineDeps{
		engines:   []engine.Engine{basaltFor(log)},
		modelDirs: []string{models},
		getenv:    func(string) string { return "" },
		log:       log,
	})
	procs := newRecordingProcs()
	mgr := machineFleet(t, src, procs, log)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	list, err := mgr.Models(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("models = %+v, want the pack", list)
	}
	_, err = mgr.Start(ctx, fleet.StartRequest{Model: list[0].ID})
	var fe *fleet.Error
	if !errors.As(err, &fe) || fe.Code != apitypes.CodeEngineUnknown {
		t.Fatalf("Start: err = %v, want a fleet error with the code %s", err, apitypes.CodeEngineUnknown)
	}
	if n := len(procs.started()); n != 0 {
		t.Errorf("started %d processes, want none", n)
	}
	if err := mgr.Close(ctx); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestMachineSourcesOfTheSettings(t *testing.T) {
	a, b, c := t.TempDir(), t.TempDir(), t.TempDir()
	cfg := config.Default()
	cfg.Models.Dir = a
	cfg.Models.ExtraDirs = []string{b}
	cfg.Engines.Dirs = []string{c}

	src := newMachineSources(cfg, testLogger(&syncBuffer{}), func(string) string { return "" })
	if len(src.engines) != 1 || src.engines[0].ID() != engine.Basalt {
		t.Fatalf("engines = %v, want the Basalt adapter", src.engines)
	}
	if want := []string{a, b}; !slices.Equal(src.models.dirs, want) {
		t.Errorf("model folders = %q, want %q", src.models.dirs, want)
	}
	if want := []string{c}; !slices.Equal(src.installs.dirs, want) {
		t.Errorf("engine folders = %q, want %q", src.installs.dirs, want)
	}
}
