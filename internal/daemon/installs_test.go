package daemon

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"spork/internal/engine"
	"spork/internal/fleet"
)

// probeEngine is an adapter that knows a fixed set of copies. It answers ID,
// Probe, Capabilities and Candidates; any other method panics.
type probeEngine struct {
	engine.Engine
	id         engine.ID
	copies     map[string]engine.Installation // by folder; a folder that is not here holds no copy
	capsErr    map[string]error               // by folder
	candidates func(env func(string) string) []string

	mu        sync.Mutex
	probed    []string
	capsCalls int
}

func (p *probeEngine) ID() engine.ID { return p.id }

func (p *probeEngine) Probe(ctx context.Context, dir string) (engine.Installation, error) {
	p.mu.Lock()
	p.probed = append(p.probed, dir)
	p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return engine.Installation{}, err
	}
	if inst, ok := p.copies[dir]; ok {
		return inst, nil
	}
	return engine.Installation{}, engine.NewError(engine.CodeNotAnInstall, "", "no copy here")
}

func (p *probeEngine) Capabilities(_ context.Context, inst engine.Installation) (engine.Capabilities, error) {
	p.mu.Lock()
	p.capsCalls++
	p.mu.Unlock()
	if err := p.capsErr[inst.Root]; err != nil {
		return engine.Capabilities{}, err
	}
	return engine.NewCapabilities([]string{"port"}, nil, nil), nil
}

func (p *probeEngine) Candidates(env func(string) string) []string {
	if p.candidates == nil {
		return nil
	}
	return p.candidates(env)
}

// probes returns the folders that were probed, in order.
func (p *probeEngine) probes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.probed)
}

// okCopy is a copy in dir that can run.
func okCopy(dir string) engine.Installation {
	return engine.Installation{Engine: engine.Basalt, Root: dir, Version: "0.8.0", Health: engine.HealthOK}
}

func noEnv(string) string { return "" }

func TestFoundInstallsTakesTheFirstCopyThatCanRun(t *testing.T) {
	d1, d2, d3, d4 := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	broken := okCopy(d2)
	broken.Health = engine.HealthBroken
	degraded := okCopy(d3)
	degraded.Health = engine.HealthDegraded
	p := &probeEngine{id: engine.Basalt, copies: map[string]engine.Installation{d2: broken, d3: degraded, d4: okCopy(d4)}}
	f := newFoundInstalls([]engine.Engine{p}, []string{d1, d2, d3, d4}, noEnv, testLogger(&syncBuffer{}))
	ctx := context.Background()

	inst, caps, err := f.Installation(ctx, engine.Basalt)
	if err != nil {
		t.Fatal(err)
	}
	if inst.Root != d3 {
		t.Errorf("copy root = %q, want %q", inst.Root, d3)
	}
	if !slices.Contains(caps.Options, "port") {
		t.Errorf("capabilities = %+v, want the port option", caps)
	}
	if want := []string{d1, d2, d3}; !slices.Equal(p.probes(), want) {
		t.Errorf("probed = %q, want %q", p.probes(), want)
	}

	again, _, err := f.Installation(ctx, engine.Basalt)
	if err != nil {
		t.Fatal(err)
	}
	if again.Root != d3 {
		t.Errorf("second copy root = %q, want %q", again.Root, d3)
	}
	if want := []string{d1, d2, d3}; !slices.Equal(p.probes(), want) {
		t.Errorf("a second call probed again: %q", p.probes())
	}
	if p.capsCalls != 1 {
		t.Errorf("capabilities read %d times, want 1", p.capsCalls)
	}
}

func TestFoundInstallsProbesTheConfigFoldersBeforeTheCandidates(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	const name = "SPORK_TEST_FAKE_PATH"
	getenv := func(key string) string {
		if key == name {
			return d2
		}
		return ""
	}
	candidates := func(env func(string) string) []string { return []string{env(name)} }
	p := &probeEngine{id: engine.Basalt, copies: map[string]engine.Installation{d2: okCopy(d2)}, candidates: candidates}

	f := newFoundInstalls([]engine.Engine{p}, []string{d1}, getenv, testLogger(&syncBuffer{}))
	inst, _, err := f.Installation(context.Background(), engine.Basalt)
	if err != nil {
		t.Fatal(err)
	}
	if inst.Root != d2 {
		t.Errorf("copy root = %q, want %q", inst.Root, d2)
	}
	if want := []string{d1, d2}; !slices.Equal(p.probes(), want) {
		t.Errorf("probed = %q, want %q", p.probes(), want)
	}

	// A folder that is both a config folder and a candidate is probed once.
	p2 := &probeEngine{id: engine.Basalt, copies: map[string]engine.Installation{d2: okCopy(d2)}, candidates: candidates}
	f2 := newFoundInstalls([]engine.Engine{p2}, []string{d2}, getenv, testLogger(&syncBuffer{}))
	if _, _, err := f2.Installation(context.Background(), engine.Basalt); err != nil {
		t.Fatal(err)
	}
	if want := []string{d2}; !slices.Equal(p2.probes(), want) {
		t.Errorf("probed = %q, want %q", p2.probes(), want)
	}
}

func TestFoundInstallsWithoutACopyIsNotInstalled(t *testing.T) {
	d1 := t.TempDir()
	p := &probeEngine{id: engine.Basalt}
	f := newFoundInstalls([]engine.Engine{p}, []string{d1}, noEnv, testLogger(&syncBuffer{}))
	ctx := context.Background()

	_, _, err := f.Installation(ctx, engine.Basalt)
	if !errors.Is(err, fleet.ErrNotInstalled) {
		t.Fatalf("err = %v, want ErrNotInstalled", err)
	}
	if n := len(p.probes()); n != 1 {
		t.Fatalf("probes after one call = %d, want 1", n)
	}

	// Nothing is kept, so the next start searches again.
	if _, _, err := f.Installation(ctx, engine.Basalt); !errors.Is(err, fleet.ErrNotInstalled) {
		t.Fatalf("second err = %v, want ErrNotInstalled", err)
	}
	if n := len(p.probes()); n != 2 {
		t.Errorf("probes after two calls = %d, want 2", n)
	}

	_, _, err = f.Installation(ctx, "other")
	if !errors.Is(err, fleet.ErrNotInstalled) {
		t.Errorf("an engine with no adapter: err = %v, want ErrNotInstalled", err)
	}
	if n := len(p.probes()); n != 2 {
		t.Errorf("an engine with no adapter probed a folder: %d probes, want 2", n)
	}
}

func TestFoundInstallsSkipsACopyWhoseCapabilitiesCannotBeRead(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	buf := &syncBuffer{}
	p := &probeEngine{
		id:      engine.Basalt,
		copies:  map[string]engine.Installation{d1: okCopy(d1), d2: okCopy(d2)},
		capsErr: map[string]error{d1: errors.New("no help")},
	}
	f := newFoundInstalls([]engine.Engine{p}, []string{d1, d2}, noEnv, testLogger(buf))

	inst, _, err := f.Installation(context.Background(), engine.Basalt)
	if err != nil {
		t.Fatal(err)
	}
	if inst.Root != d2 {
		t.Errorf("copy root = %q, want %q", inst.Root, d2)
	}
	if !strings.Contains(buf.String(), "what a copy of the engine can do could not be read") {
		t.Errorf("no WARN for the skipped copy; log:\n%s", buf.String())
	}
}

func TestFoundInstallsStopsWhenTheContextEnds(t *testing.T) {
	d1 := t.TempDir()
	p := &probeEngine{id: engine.Basalt, copies: map[string]engine.Installation{d1: okCopy(d1)}}
	f := newFoundInstalls([]engine.Engine{p}, []string{d1}, noEnv, testLogger(&syncBuffer{}))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := f.Installation(ctx, engine.Basalt)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if errors.Is(err, fleet.ErrNotInstalled) {
		t.Errorf("a cancelled search reports ErrNotInstalled: %v", err)
	}

	// Nothing was kept: a call with a live context probes and finds the copy.
	inst, _, err := f.Installation(context.Background(), engine.Basalt)
	if err != nil {
		t.Fatal(err)
	}
	if inst.Root != d1 {
		t.Errorf("copy root = %q, want %q", inst.Root, d1)
	}
}

func TestFoundInstallsSetDirsSearchesTheNewFolders(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	p := &probeEngine{id: engine.Basalt, copies: map[string]engine.Installation{d1: okCopy(d1), d2: okCopy(d2)}}
	f := newFoundInstalls([]engine.Engine{p}, []string{d1}, noEnv, testLogger(&syncBuffer{}))
	ctx := context.Background()
	first, _, err := f.Installation(ctx, engine.Basalt)
	if err != nil || first.Root != d1 {
		t.Fatalf("Installation = %+v, %v; want the copy in %s", first, err, d1)
	}

	f.setDirs([]string{d2, "relative", d2})
	if want := []string{d2}; !slices.Equal(f.dirs, want) {
		t.Errorf("dirs = %q, want %q", f.dirs, want)
	}
	second, _, err := f.Installation(ctx, engine.Basalt)
	if err != nil || second.Root != d2 {
		t.Errorf("Installation after setDirs = %+v, %v; want the copy in %s", second, err, d2)
	}
	// The copy that an instance started with is a value: it does not change.
	if first.Root != d1 {
		t.Errorf("the first copy changed to %s", first.Root)
	}
}

// The folders change while starts and lists run. Run with -race on Linux.
func TestFoundInstallsSetDirsWhileSearchesRun(t *testing.T) {
	d1, d2 := t.TempDir(), t.TempDir()
	p := &probeEngine{id: engine.Basalt, copies: map[string]engine.Installation{d1: okCopy(d1), d2: okCopy(d2)}}
	f := newFoundInstalls([]engine.Engine{p}, []string{d1}, noEnv, testLogger(&syncBuffer{}))
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 20 {
				if _, _, err := f.Installation(context.Background(), engine.Basalt); err != nil {
					t.Error(err)
					return
				}
				if _, _, err := f.listCopy(context.Background(), p); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	for i := range 20 {
		if i%2 == 0 {
			f.setDirs([]string{d2})
		} else {
			f.setDirs([]string{d1, d2})
		}
	}
	wg.Wait()
}

func TestFoundInstallsKnownNeverSearches(t *testing.T) {
	d1 := t.TempDir()
	p := &probeEngine{id: engine.Basalt, copies: map[string]engine.Installation{d1: okCopy(d1)}}
	f := newFoundInstalls([]engine.Engine{p}, []string{d1}, noEnv, testLogger(&syncBuffer{}))

	// Nothing is kept yet: known answers false and runs no probe.
	if _, ok := f.known(engine.Basalt); ok {
		t.Fatal("known found a copy that nothing kept")
	}
	if got := p.probes(); len(got) != 0 {
		t.Errorf("known probed %q, want no probe", got)
	}

	// A start keeps the copy; known returns it without another probe.
	if _, _, err := f.Installation(context.Background(), engine.Basalt); err != nil {
		t.Fatal(err)
	}
	probedBefore := len(p.probes())
	inst, ok := f.known(engine.Basalt)
	if !ok || inst.Root != d1 {
		t.Fatalf("known = %+v, %v; want the copy in %s", inst, ok, d1)
	}
	if got := len(p.probes()); got != probedBefore {
		t.Errorf("known probed the folders again: %d probes, want %d", got, probedBefore)
	}

	// A change of the folders forgets the kept copy.
	f.setDirs(nil)
	if _, ok := f.known(engine.Basalt); ok {
		t.Error("known still found the copy after setDirs")
	}
}
