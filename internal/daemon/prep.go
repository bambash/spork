package daemon

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/models/checkpoint"
	"github.com/bambash/spork/internal/models/gguf"
	"github.com/bambash/spork/internal/prep"
	"github.com/bambash/spork/internal/telemetry"
	"github.com/bambash/spork/internal/winsys"
)

// prepDeps are the services of the daemon that the prep service reads.
type prepDeps struct {
	library *modelLibrary
	// installs finds the copy of Basalt.
	installs fleet.Installs
	// repos reads the repository of the engine copies. It may be nil, and
	// then a managed copy is not the default.
	repos repositoryReader
	fleet prepFleetDeps
	// sampler reads the free RAM.
	sampler *telemetry.Sampler
	// fetch is the fetch client that the Hub uses too. The converter files
	// are downloaded through it.
	fetch *fetch.Client
}

// prepFleetDeps is what prep needs of the fleet. *fleet.Manager has it.
type prepFleetDeps interface {
	// Occupied counts the instances that may run, plus one while a start is
	// under way.
	Occupied() int
	// SetPrepCheck gives the fleet the question whether a prep job runs.
	SetPrepCheck(check func() (busy bool, job string))
}

// repositoryReader reads the repository of an engine, as the engine installs
// report it.
type repositoryReader interface {
	Repository(ctx context.Context, engineID string) (apitypes.EngineRepository, error)
}

// buildPrep makes the prep service, cleans what a job of an earlier run left,
// and registers its shutdown. Demo mode has none, and a daemon whose service
// cannot be made still runs without it.
func buildPrep(ctx context.Context, w *wiring, deps prepDeps) error {
	if w.demo || w.library == nil || deps.library == nil || deps.installs == nil || deps.fetch == nil || deps.fleet == nil {
		return nil
	}
	opts, err := prepOptions(w, deps)
	if err != nil {
		w.log.WarnContext(ctx, "the prep service is not available", "error", err)
		return nil
	}
	svc, err := prep.New(opts)
	if err != nil {
		w.log.WarnContext(ctx, "the prep service is not available", "error", err)
		return nil
	}
	if err := svc.Recover(ctx); err != nil {
		w.log.WarnContext(ctx, "the prep jobs of an earlier run could not be settled", "error", err)
	}
	// The fleet asks the service before it starts an engine, and the service
	// asks the fleet before its converter starts. The fleet is wired here, and
	// before the service is offered.
	deps.fleet.SetPrepCheck(svc.Running)
	w.onShutdown("prep", svc.Close)
	w.services.Prep = svc
	return nil
}

// prepOptions returns the options of the prep service from the services of the
// daemon. The converter files are pinned in the prep package and downloaded
// through the shared fetch client.
func prepOptions(w *wiring, deps prepDeps) (prep.Options, error) {
	converters, err := prep.NewPinnedConverters(prep.PinnedOptions{
		Dir:      filepath.Join(w.layout.ToolsDir(), "basalt-convert"),
		Download: deps.fetch.Download,
		Logger:   w.log,
	})
	if err != nil {
		return prep.Options{}, fmt.Errorf("make the converters: %w", err)
	}
	return prep.Options{
		Layout:     w.layout,
		ModelsDir:  func() string { return managedModelsDir(w.layout) },
		Sources:    newPrepSources(deps.library),
		Engines:    prepEngines{installs: deps.installs, repos: deps.repos},
		Converters: converters,
		Procs:      w.procs,
		Fleet:      prepFleet{fleet: deps.fleet},
		Memory:     prepMemory{s: deps.sampler},
		System:     prepMemory{s: deps.sampler}.System,
		FreeSpace: func(dir string) (uint64, error) {
			space, err := winsys.DiskFreeSpace(dir)
			return space.FreeBytes, err
		},
		Events: w.hub,
		Clock:  prepClock{c: w.clock},
		Logger: w.log,
	}, nil
}

// managedModelsDir returns the models folder of the config file now, or "" when
// it is not an absolute path.
func managedModelsDir(layout config.Layout) string {
	cfg, err := config.Load(layout.ConfigFile())
	if err != nil || !filepath.IsAbs(cfg.Models.Dir) {
		return ""
	}
	return filepath.Clean(cfg.Models.Dir)
}

// maxArchReads bounds the architectures that the sources keep. At the bound, the entry that was written first leaves.
const maxArchReads = 512

// prepSources lists the models of the library that a conversion can read: the
// GGUF files and the checkpoint folders. The architecture of a model is read
// once for each stamp of its files.
type prepSources struct {
	lib            *modelLibrary
	readGGUF       func(ctx context.Context, path string) (*gguf.Info, error)
	readCheckpoint func(ctx context.Context, dir string) (*checkpoint.Info, error)

	mu    sync.Mutex
	archs map[string]archRead // by model ID; guarded by mu
	next  uint64              // the number of the last write to archs; guarded by mu
}

// archRead is the architecture that a read gave, and the stamp of the files it read.
// order is the number of the write that stored it.
type archRead struct {
	stamp string
	arch  string
	order uint64
}

var _ prep.Sources = (*prepSources)(nil)

// newPrepSources returns the sources of the library, with the readers of the
// formats.
func newPrepSources(lib *modelLibrary) *prepSources {
	return &prepSources{
		lib:            lib,
		readGGUF:       gguf.Read,
		readCheckpoint: checkpoint.Read,
		archs:          map[string]archRead{},
	}
}

// List returns the GGUF models and the checkpoints of the library.
func (s *prepSources) List(ctx context.Context) ([]prep.Source, error) {
	entries, err := s.lib.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the models: %w", err)
	}
	out := []prep.Source{}
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		seen[e.Ref.ID] = true
		if src, ok := s.source(ctx, e); ok {
			out = append(out, src)
		}
	}
	s.forget(seen)
	return out, nil
}

// forget drops the architecture of every model that the library no longer lists.
func (s *prepSources) forget(seen map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.archs {
		if !seen[id] {
			delete(s.archs, id)
		}
	}
}

// Get returns the model with the ID. It wraps prep.ErrSourceNotFound when the
// library has no GGUF model or checkpoint with the ID.
func (s *prepSources) Get(ctx context.Context, modelID string) (prep.Source, error) {
	e, err := s.lib.Resolve(ctx, modelID)
	if errors.Is(err, fleet.ErrModelNotFound) {
		return prep.Source{}, fmt.Errorf("find the model: %w", prep.ErrSourceNotFound)
	}
	if err != nil {
		return prep.Source{}, fmt.Errorf("resolve the model: %w", err)
	}
	src, ok := s.source(ctx, e)
	if !ok {
		return prep.Source{}, fmt.Errorf("find the model: %w", prep.ErrSourceNotFound)
	}
	return src, nil
}

// source returns the conversion source of a library entry. It reports false
// for a format that prep does not convert.
func (s *prepSources) source(ctx context.Context, e fleet.ModelEntry) (prep.Source, bool) {
	var kind prep.SourceKind
	switch e.Ref.Format {
	case engine.FormatGGUF:
		kind = prep.SourceGGUF
	case engine.FormatSafetensors:
		kind = prep.SourceCheckpoint
	default:
		return prep.Source{}, false
	}
	files := []string{e.Ref.Path}
	for _, f := range e.Ref.Extra {
		files = append(files, f.Path)
	}
	return prep.Source{
		ModelID:      e.Ref.ID,
		Title:        e.Title,
		Kind:         kind,
		Path:         e.Ref.Path,
		Files:        files,
		Projector:    e.Ref.Projector(),
		Bytes:        e.SizeBytes,
		Architecture: s.architecture(ctx, e, kind),
		Stamp:        e.Stamp,
	}, true
}

// architecture returns the architecture of a model. It reads the file again
// only when the stamp of the model has changed. A file that cannot be read has
// no architecture, so no recipe applies to it.
func (s *prepSources) architecture(ctx context.Context, e fleet.ModelEntry, kind prep.SourceKind) string {
	s.mu.Lock()
	if got, ok := s.archs[e.Ref.ID]; ok && got.stamp == e.Stamp {
		s.mu.Unlock()
		return got.arch
	}
	s.mu.Unlock()

	var arch string
	switch kind {
	case prep.SourceGGUF:
		if info, err := s.readGGUF(ctx, e.Ref.Path); err == nil {
			arch = info.Architecture
		}
	case prep.SourceCheckpoint:
		if info, err := s.readCheckpoint(ctx, e.Ref.Path); err == nil {
			arch = info.ModelType
		}
	}
	s.mu.Lock()
	if _, ok := s.archs[e.Ref.ID]; !ok && len(s.archs) >= maxArchReads {
		s.dropOldestLocked()
	}
	s.next++
	s.archs[e.Ref.ID] = archRead{stamp: e.Stamp, arch: arch, order: s.next}
	s.mu.Unlock()
	return arch
}

// dropOldestLocked removes the entry that was written first. The caller holds s.mu.
func (s *prepSources) dropOldestLocked() {
	oldest, found := "", false
	for id, r := range s.archs {
		if !found || r.order < s.archs[oldest].order {
			oldest, found = id, true
		}
	}
	if found {
		delete(s.archs, oldest)
	}
}

// prepEngines reports the Basalt copy that a conversion uses.
type prepEngines struct {
	installs fleet.Installs
	repos    repositoryReader
}

var _ prep.Engines = prepEngines{}

// Basalt returns the copy of Basalt. It returns an Engine with no version when
// no copy is installed.
func (e prepEngines) Basalt(ctx context.Context) (prep.Engine, error) {
	in, _, err := e.installs.Installation(ctx, engine.Basalt)
	if errors.Is(err, fleet.ErrNotInstalled) {
		return prep.Engine{}, nil
	}
	if err != nil {
		return prep.Engine{}, fmt.Errorf("read the Basalt copy: %w", err)
	}
	return prep.Engine{
		Version: in.Version,
		Root:    in.Root,
		Python:  pythonPath(in.Root, runtime.GOOS),
		Healthy: in.Health != engine.HealthBroken,
		Default: e.isDefault(ctx, in),
	}, nil
}

// isDefault reports whether the copy follows the default repository. An adopted
// copy counts as default: the pinned converter checks the converter files, and
// Spork never changes an adopted copy.
func (e prepEngines) isDefault(ctx context.Context, in engine.Installation) bool {
	if !in.Managed {
		return true
	}
	if e.repos == nil {
		return false
	}
	repo, err := e.repos.Repository(ctx, string(engine.Basalt))
	return err == nil && repo.Problem == "" && repo.Effective == repo.Default
}

// pythonPath returns the Python of the environment of a Basalt copy, on the
// system goos names.
func pythonPath(root, goos string) string {
	if goos == "windows" {
		return filepath.Join(root, ".venv", "Scripts", "python.exe")
	}
	return filepath.Join(root, ".venv", "bin", "python")
}

// prepFleet counts the engine instances that may run, and a start under way.
type prepFleet struct{ fleet prepFleetDeps }

// Busy returns the number of instances that may run, plus one while a start is
// under way.
func (f prepFleet) Busy() int { return f.fleet.Occupied() }

// prepMemory reports the free RAM from the vitals sampler.
type prepMemory struct{ s *telemetry.Sampler }

// AvailableRAM returns the free RAM in bytes. The bool is false until the
// sampler has a sample with the figure.
func (m prepMemory) AvailableRAM() (int64, bool) {
	sample, ok := m.s.Latest()
	if !ok || sample.Memory.AvailableBytes == nil {
		return 0, false
	}
	return *sample.Memory.AvailableBytes, true
}

// System returns the system of the memory counters, or "" until the sampler has
// a sample. It reads the same sample as AvailableRAM. A nil sampler names no
// system, so a test that replaces the memory reader does not need one.
func (m prepMemory) System() apitypes.MemorySystem {
	if m.s == nil {
		return ""
	}
	sample, ok := m.s.Latest()
	return memorySystemOf(sample, ok)
}

// memorySystemOf returns the system that a sample names, or "" when there is no
// sample.
func memorySystemOf(sample telemetry.Sample, ok bool) apitypes.MemorySystem {
	if !ok {
		return ""
	}
	return sample.Memory.System
}

// prepClock is the clock of the daemon as the prep service reads it. Now and
// Sleep follow the daemon clock; the timers use the system clock.
type prepClock struct{ c clock }

// Now returns the time of the daemon clock.
func (p prepClock) Now() time.Time { return p.c.Now() }

// Sleep waits for d on the daemon clock. It returns at once when the daemon
// clock fails.
func (p prepClock) Sleep(d time.Duration) {
	_ = p.c.Sleep(context.Background(), d)
}

// After returns a channel that receives once after d.
func (p prepClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Every returns a channel that receives every d, and the function that stops it.
func (p prepClock) Every(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}
