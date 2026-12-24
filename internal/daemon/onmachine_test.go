package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/engine/llamacpp"
	"github.com/bambash/spork/internal/engine/vllm"
	"github.com/bambash/spork/internal/fleet"
	gw "github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/proc"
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
// Processes lists no process: these tests never start a fleet on a state
// file with a running engine.
func (p *recordingProcs) Processes() ([]proc.Info, error) { return nil, nil }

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
		GOOS:    "windows",
		Runner:  scriptRunner{},
		HTTP:    refuseDoer{},
		Environ: func() []string { return nil },
		Logger:  log,
	})
}

// llamaRunner answers the questions that the llama.cpp adapter asks of the
// program.
type llamaRunner struct{}

func (llamaRunner) Run(ctx context.Context, c llamacpp.Command) (llamacpp.Output, error) {
	if err := ctx.Err(); err != nil {
		return llamacpp.Output{}, err
	}
	switch strings.Join(c.Args, " ") {
	case "--version":
		return llamacpp.Output{Stderr: []byte("version: 1.0.0 (build 100, commit abc1234)\n")}, nil
	case "--help":
		return llamacpp.Output{Stdout: []byte(testLlamaHelp())}, nil
	}
	return llamacpp.Output{}, fmt.Errorf("the test runner does not answer %q", c.Args)
}

// testLlamaHelp returns a short help text of llama-server. The description
// starts at column 40, as the adapter's parser expects.
func testLlamaHelp() string {
	return fmt.Sprintf("%-40s%s\n%-40s%s\n%-40s%s\n",
		"-c,    --ctx-size N", "size of the prompt context",
		"-m,    --model FNAME", "model path",
		"--no-webui", "turn off the web UI")
}

// writeLlamaCopy writes the files that a copy of llama.cpp has, empty.
// Nothing runs these files: llamaRunner answers for the program.
func writeLlamaCopy(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{
		"llama-server.exe", "llama-server-impl.dll", "ggml-cuda.dll",
		"cudart64_13.dll", "cublas64_13.dll", "cublasLt64_13.dll",
	} {
		writeFile(t, filepath.Join(root, name), nil)
	}
	return root
}

// llamaFor returns the llama.cpp adapter that the tests use: it runs the
// scripted program and sends no HTTP.
func llamaFor(log *slog.Logger) *llamacpp.Adapter {
	return llamacpp.New(llamacpp.Deps{
		Runner:  llamaRunner{},
		HTTP:    refuseDoer{},
		Environ: func() []string { return nil },
		Logger:  log,
	})
}

// vllmRunner answers the help question that the vLLM adapter asks of the
// program.
type vllmRunner struct{}

func (vllmRunner) Run(ctx context.Context, spec vllm.RunSpec) (vllm.RunResult, error) {
	if err := ctx.Err(); err != nil {
		return vllm.RunResult{}, err
	}
	if len(spec.Args) == 2 && spec.Args[0] == "serve" && strings.HasPrefix(spec.Args[1], "--help") {
		return vllm.RunResult{Stdout: []byte(testVLLMHelp)}, nil
	}
	return vllm.RunResult{}, fmt.Errorf("the test runner does not answer %q", spec.Args)
}

const testVLLMHelp = "options:\n" +
	"  --max-model-len MAX_MODEL_LEN\n" +
	"                        Model context length.\n"

// writeVLLMCopy writes the files that a copy of the vLLM port has: a Python
// environment with the vllm and torch packages. Nothing runs these files:
// vllmRunner answers for the program. python.exe is empty, so the probe
// cannot read its processor and the copy is degraded, which can run.
func writeVLLMCopy(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	home := t.TempDir()
	venv := filepath.Join(root, ".venv")
	site := filepath.Join(venv, "Lib", "site-packages")
	writeFile(t, filepath.Join(venv, "Scripts", "vllm.exe"), nil)
	writeFile(t, filepath.Join(venv, "Scripts", "python.exe"), nil)
	writeFile(t, filepath.Join(venv, "pyvenv.cfg"), []byte("home = "+home+"\nversion = 3.13.1\n"))
	writeFile(t, filepath.Join(site, "vllm-1.0.0.dist-info", "METADATA"), []byte("Name: vllm\nVersion: 1.0.0\n\n"))
	writeFile(t, filepath.Join(site, "vllm", "__init__.py"), nil)
	writeFile(t, filepath.Join(site, "torch", "lib", "cudart64_13.dll"), nil)
	writeFile(t, filepath.Join(site, "torch", "lib", "cublas64_13.dll"), nil)
	return root
}

// vllmFor returns the vLLM adapter that the tests use: it runs the scripted
// program and sends no HTTP.
func vllmFor(log *slog.Logger) *vllm.Adapter {
	return vllm.New(vllm.Options{
		Runner:  vllmRunner{},
		HTTP:    refuseDoer{},
		BaseEnv: func() []string { return nil },
		Logger:  log,
	})
}

// argAfter returns the argument after the flag, or an empty text when the
// flag is not there or is the last argument.
func argAfter(args []string, flag string) string {
	i := slices.Index(args, flag)
	if i < 0 || i+1 >= len(args) {
		return ""
	}
	return args[i+1]
}

func TestMachineSourcesServeAGGUFModelWithLlamaCpp(t *testing.T) {
	log := testLogger(&syncBuffer{})
	root := writeLlamaCopy(t)
	models := t.TempDir()
	path := filepath.Join(models, "plover-3b.gguf")
	writeGGUF(t, path, ggufModel("Plover 3B", "plover", 4096)...)

	src := newMachineSourcesWith(machineDeps{
		engines:    []engine.Engine{basaltFor(log), llamaFor(log)},
		engineDirs: []string{root},
		modelDirs:  []string{models},
		getenv:     noEnv,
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
	if m.Engine != "llamacpp" || m.Format != "gguf" || m.Name != "Plover 3B" || m.ContextLength != 4096 {
		t.Errorf("model = %+v", m)
	}
	inst, err := mgr.Start(ctx, fleet.StartRequest{Model: m.ID})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if inst.ServedName != "plover-3b" {
		t.Errorf("served name = %q, want plover-3b", inst.ServedName)
	}
	specs := procs.started()
	if len(specs) != 1 {
		t.Fatalf("started %d processes, want 1", len(specs))
	}
	spec := specs[0]
	if spec.Program != filepath.Join(root, "llama-server.exe") || spec.Dir != root {
		t.Errorf("program = %q in %q", spec.Program, spec.Dir)
	}
	if len(spec.Args) < 2 || spec.Args[0] != "--model" || spec.Args[1] != path {
		t.Errorf("args = %q, want --model and the file", spec.Args)
	}
	if got := argAfter(spec.Args, "--alias"); got != "plover-3b" {
		t.Errorf("--alias = %q, want plover-3b", got)
	}
	if err := mgr.Close(ctx); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestMachineSourcesServeTheThreeFormats(t *testing.T) {
	log := testLogger(&syncBuffer{})
	basaltRoot, llamaRoot, vllmRoot := writeBasaltCopy(t), writeLlamaCopy(t), writeVLLMCopy(t)
	models := t.TempDir()
	pack := filepath.Join(models, "tern-9b.basalt")
	writeTestPack(t, pack, testMeta("Tern 9B", "tern", 8192))
	ggufPath := filepath.Join(models, "plover-3b.gguf")
	writeGGUF(t, ggufPath, ggufModel("Plover 3B", "plover", 4096)...)
	ckpt := filepath.Join(models, "gull-1b")
	writeCheckpoint(t, ckpt, 2048)

	src := newMachineSourcesWith(machineDeps{
		engines:    []engine.Engine{basaltFor(log), llamaFor(log), vllmFor(log)},
		engineDirs: []string{basaltRoot, llamaRoot, vllmRoot},
		modelDirs:  []string{models},
		getenv:     noEnv,
		log:        log,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	tests := []struct {
		format, engine, name string
		program              string
		head                 []string
		nameFlag             string
	}{
		{"basalt_pack", "basalt", "tern-9b", filepath.Join(basaltRoot, "bin", "basalt.exe"), []string{"serve", pack}, "--alias"},
		{"gguf", "llamacpp", "plover-3b", filepath.Join(llamaRoot, "llama-server.exe"), []string{"--model", ggufPath}, "--alias"},
		{"safetensors", "vllm", "gull-1b", filepath.Join(vllmRoot, ".venv", "Scripts", "vllm.exe"), []string{"serve", ckpt}, "--served-model-name"},
	}
	for _, tc := range tests {
		t.Run(tc.format, func(t *testing.T) {
			// The fleet runs one instance at a time, so each format gets
			// its own fleet over the same sources.
			procs := newRecordingProcs()
			mgr := machineFleet(t, src, procs, log)
			list, err := mgr.Models(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(list) != 3 {
				t.Fatalf("models = %+v, want three", list)
			}
			var model *apitypes.Model
			for i := range list {
				if list[i].Format == tc.format {
					model = &list[i]
				}
			}
			if model == nil || model.Engine != tc.engine {
				t.Fatalf("models = %+v, want one of the format %s with the engine %s", list, tc.format, tc.engine)
			}
			inst, err := mgr.Start(ctx, fleet.StartRequest{Model: model.ID})
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			if inst.ServedName != tc.name {
				t.Errorf("served name = %q, want %q", inst.ServedName, tc.name)
			}
			specs := procs.started()
			if len(specs) != 1 {
				t.Fatalf("started %d processes, want 1", len(specs))
			}
			spec := specs[0]
			if spec.Program != tc.program {
				t.Errorf("program = %q, want %q", spec.Program, tc.program)
			}
			if len(spec.Args) < len(tc.head) || !slices.Equal(spec.Args[:len(tc.head)], tc.head) {
				t.Errorf("args = %q, want them to start with %q", spec.Args, tc.head)
			}
			if got := argAfter(spec.Args, tc.nameFlag); got != tc.name {
				t.Errorf("%s = %q, want %q", tc.nameFlag, got, tc.name)
			}
			if err := mgr.Close(ctx); err != nil {
				t.Errorf("Close: %v", err)
			}
		})
	}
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

	src := newMachineSources(cfg, "", "", "", testLogger(&syncBuffer{}), func(string) string { return "" })
	ids := make([]engine.ID, 0, len(src.engines))
	for _, e := range src.engines {
		ids = append(ids, e.ID())
	}
	if want := []engine.ID{engine.Basalt, engine.LlamaCpp, engine.VLLM}; !slices.Equal(ids, want) {
		t.Fatalf("engines = %v, want %v", ids, want)
	}
	if want := []string{a, b}; !slices.Equal(src.models.dirs, want) {
		t.Errorf("model folders = %q, want %q", src.models.dirs, want)
	}
	if want := []string{c}; !slices.Equal(src.installs.dirs, want) {
		t.Errorf("engine folders = %q, want %q", src.installs.dirs, want)
	}
}

// TestMachineSourcesPassTheCublasSetting checks that engines.cublas_dir
// reaches the adapter of Basalt. The setting applies on Linux only.
func TestMachineSourcesPassTheCublasSetting(t *testing.T) {
	cfg := config.Default()
	cfg.Engines.CublasDir = t.TempDir()

	src := newMachineSources(cfg, "", "", "", testLogger(&syncBuffer{}), func(string) string { return "" })
	var found bool
	for _, e := range src.engines {
		a, ok := e.(*basalt.Adapter)
		if !ok {
			continue
		}
		found = true
		if want := runtime.GOOS == "linux"; a.HasCublasDir() != want {
			t.Errorf("HasCublasDir = %v on %s, want %v", a.HasCublasDir(), runtime.GOOS, want)
		}
	}
	if !found {
		t.Fatal("the engines hold no adapter of Basalt")
	}
}

func TestMachineSourcesNeverServeAFileOfAnUnknownType(t *testing.T) {
	log := testLogger(&syncBuffer{})
	root := writeLlamaCopy(t)
	models := t.TempDir()
	modelPath := filepath.Join(models, "plover-3b.gguf")
	writeGGUF(t, modelPath, ggufModel("Plover 3B", "plover", 4096)...)
	otherPath := filepath.Join(models, "invented-stats.gguf")
	writeGGUF(t, otherPath, ggufOther("seasoning")...)

	src := newMachineSourcesWith(machineDeps{
		engines:    []engine.Engine{basaltFor(log), llamaFor(log)},
		engineDirs: []string{root},
		modelDirs:  []string{models},
		getenv:     noEnv,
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
	var otherID, modelID string
	for _, m := range list {
		switch m.Kind {
		case apitypes.ModelKindOther:
			otherID = m.ID
		case apitypes.ModelKindModel:
			modelID = m.ID
		}
	}
	if len(list) != 2 || otherID == "" || modelID == "" {
		t.Fatalf("Models = %+v, want the model and the file of the unknown type", list)
	}

	servable, err := mgr.Servable(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(servable) != 1 || servable[0].Ref.ID != modelID {
		t.Errorf("Servable = %+v, want only the model", servable)
	}
	gateway, err := demandFleet{servingTargets{mgr}}.Models(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(gateway) != 1 || gateway[0].ID != modelID {
		t.Errorf("gateway models = %+v, want only the model", gateway)
	}

	if _, err := mgr.Start(ctx, fleet.StartRequest{Model: otherID}); fleet.CodeOf(err) != apitypes.CodeModelNotFound {
		t.Errorf("Start of the file = %v, want %s", err, apitypes.CodeModelNotFound)
	}
	if _, err := mgr.Settings(ctx, otherID); fleet.CodeOf(err) != apitypes.CodeModelNotFound {
		t.Errorf("Settings of the file = %v, want %s", err, apitypes.CodeModelNotFound)
	}
	if _, err := mgr.Facts(ctx, otherID); fleet.CodeOf(err) != apitypes.CodeModelNotFound {
		t.Errorf("Facts of the file = %v, want %s", err, apitypes.CodeModelNotFound)
	}

	inst, err := mgr.Start(ctx, fleet.StartRequest{Model: modelID})
	if err != nil {
		t.Fatalf("Start of the model: %v", err)
	}
	before, ok := mgr.Get(inst.ID)
	if !ok {
		t.Fatal("the started instance is gone")
	}
	if _, err := mgr.Swap(ctx, fleet.Want{Model: otherID}, inst.ID); fleet.CodeOf(err) != apitypes.CodeModelNotFound {
		t.Errorf("Swap to the file = %v, want %s", err, apitypes.CodeModelNotFound)
	}
	if n := len(procs.started()); n != 1 {
		t.Errorf("started %d processes, want the one model", n)
	}
	after, ok := mgr.Get(inst.ID)
	if !ok || after.State != before.State {
		t.Errorf("instance after the refused swap = %+v, want it as it was: %+v", after, before)
	}
}

// TestDemandFleetPreparesALoadWithASearch checks that PrepareLoad finds the
// engine copy of a model and keeps it for the start. The copy holds no
// architecture table, so the answer is nil. No process starts.
func TestDemandFleetPreparesALoadWithASearch(t *testing.T) {
	log := testLogger(&syncBuffer{})
	root := writeLlamaCopy(t)
	models := t.TempDir()
	writeGGUF(t, filepath.Join(models, "plover-3b.gguf"), ggufModel("Plover 3B", "plover", 4096)...)

	src := newMachineSourcesWith(machineDeps{
		engines:    []engine.Engine{basaltFor(log), llamaFor(log)},
		engineDirs: []string{root},
		modelDirs:  []string{models},
		getenv:     noEnv,
		log:        log,
	})
	procs := newRecordingProcs()
	mgr := machineFleet(t, src, procs, log)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	servable, err := mgr.Servable(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(servable) != 1 {
		t.Fatalf("Servable = %+v, want the one model", servable)
	}
	if _, kept := src.installs.Kept(engine.LlamaCpp); kept {
		t.Fatal("a copy is kept before the preparation")
	}

	if err := (demandFleet{servingTargets{mgr}}).PrepareLoad(ctx, gw.Want{ModelID: servable[0].Ref.ID}); err != nil {
		t.Fatalf("PrepareLoad = %v, want nil: the copy holds no table, so the fleet cannot tell", err)
	}
	if _, kept := src.installs.Kept(engine.LlamaCpp); !kept {
		t.Error("no copy is kept after the preparation, so the start would search again")
	}
	if n := len(procs.started()); n != 0 {
		t.Errorf("started %d processes, want none", n)
	}
}
