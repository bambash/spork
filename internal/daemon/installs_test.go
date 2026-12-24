package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/fleet"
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

func TestFoundInstallsLogsTheTimeOfAFoundCopy(t *testing.T) {
	d1 := t.TempDir()
	p := &probeEngine{id: engine.Basalt, copies: map[string]engine.Installation{d1: okCopy(d1)}}
	buf := &syncBuffer{}
	f := newFoundInstalls([]engine.Engine{p}, []string{d1}, noEnv, testLogger(buf))

	if _, _, err := f.Installation(context.Background(), engine.Basalt); err != nil {
		t.Fatal(err)
	}
	var line string
	for _, ln := range strings.Split(buf.String(), "\n") {
		if strings.Contains(ln, "found a copy of the engine") {
			line = ln
		}
	}
	if line == "" {
		t.Fatalf("the log has no line of the found copy:\n%s", buf.String())
	}
	for _, want := range []string{"probe=", "capabilities="} {
		if !strings.Contains(line, want) {
			t.Errorf("the line of the found copy lacks %q:\n%s", want, line)
		}
	}
}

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
				if _, err := f.listCopies(context.Background(), p); err != nil {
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

// likelyFinder returns a finder whose engine list has probed every folder in
// dirs, so each folder has a record or is known to be empty.
func likelyFinder(t *testing.T, p *probeEngine, dirs []string) *foundInstalls {
	t.Helper()
	f := newFoundInstalls([]engine.Engine{p}, dirs, noEnv, testLogger(&syncBuffer{}))
	if _, err := f.listCopies(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestLikely(t *testing.T) {
	id := engine.Basalt
	t.Run("the first copy when every folder was probed", func(t *testing.T) {
		d1, d2 := t.TempDir(), t.TempDir()
		p := &probeEngine{id: id, copies: map[string]engine.Installation{d1: okCopy(d1)}}
		f := likelyFinder(t, p, []string{d1, d2})
		inst, ok := f.Likely(id)
		if !ok || inst.Root != d1 {
			t.Fatalf("Likely = %+v, %v; want the copy in %s", inst, ok, d1)
		}
	})
	t.Run("the saved default when a folder was not probed", func(t *testing.T) {
		d1, d3 := t.TempDir(), t.TempDir()
		p := &probeEngine{id: id, copies: map[string]engine.Installation{d1: okCopy(d1)}}
		f := likelyFinder(t, p, []string{d1})
		f.setDirs([]string{d1, d3})
		if err := f.records.SetDefault(id, enginemgr.RecordID(id, d1)); err != nil {
			t.Fatal(err)
		}
		if inst, ok := f.Likely(id); !ok || inst.Root != d1 {
			t.Fatalf("Likely = %+v, %v; want the saved default in %s", inst, ok, d1)
		}
	})
	t.Run("false when a folder was not probed", func(t *testing.T) {
		d1, d3 := t.TempDir(), t.TempDir()
		p := &probeEngine{id: id, copies: map[string]engine.Installation{d1: okCopy(d1)}}
		f := likelyFinder(t, p, []string{d1})
		f.setDirs([]string{d1, d3})
		if _, ok := f.Likely(id); ok {
			t.Error("Likely answered while a folder nobody probed could hold the copy")
		}
	})
	t.Run("false for a broken copy", func(t *testing.T) {
		d1 := t.TempDir()
		p := &probeEngine{id: id, copies: map[string]engine.Installation{d1: brokenCopy(id, d1, "copy_broken", "broken")}}
		f := likelyFinder(t, p, []string{d1})
		if _, ok := f.Likely(id); ok {
			t.Error("Likely answered for a copy that cannot run")
		}
	})
	t.Run("false with no record", func(t *testing.T) {
		d1 := t.TempDir()
		p := &probeEngine{id: id, copies: map[string]engine.Installation{d1: okCopy(d1)}}
		f := newFoundInstalls([]engine.Engine{p}, []string{d1}, noEnv, testLogger(&syncBuffer{}))
		if _, ok := f.Likely(id); ok {
			t.Error("Likely answered with no record of a copy")
		}
	})
	t.Run("false at once while a list runs", func(t *testing.T) {
		d1 := t.TempDir()
		p := &probeEngine{id: id, copies: map[string]engine.Installation{d1: okCopy(d1)}}
		f := likelyFinder(t, p, []string{d1})
		f.mu.Lock()
		_, ok := f.Likely(id)
		f.mu.Unlock()
		if ok {
			t.Error("Likely waited for or answered during a list")
		}
	})
	t.Run("runs no program", func(t *testing.T) {
		d1, d2 := t.TempDir(), t.TempDir()
		p := &probeEngine{id: id, copies: map[string]engine.Installation{d1: okCopy(d1)}}
		f := likelyFinder(t, p, []string{d1, d2})
		before := len(p.probes())
		f.Likely(id)
		if got := len(p.probes()); got != before {
			t.Errorf("Likely probed %d more folders, want none", got-before)
		}
	})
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

// slowEngine is a listed engine whose probe waits until its context ends.
type slowEngine struct{ listedEngine }

func (s slowEngine) Probe(ctx context.Context, _ string) (engine.Installation, error) {
	<-ctx.Done()
	return engine.Installation{}, ctx.Err()
}

func TestFoundInstallsStartsTheDefaultCopyFirst(t *testing.T) {
	ctx := t.Context()
	d1, d2 := t.TempDir(), t.TempDir()
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{d1: okCopy(d1), d2: okCopy(d2)})
	f := newFoundInstalls([]engine.Engine{e}, []string{d1, d2}, noEnv, testLogger(&syncBuffer{}))
	if _, err := f.listCopies(ctx, e); err != nil {
		t.Fatal(err)
	}
	inst, _, err := f.Installation(ctx, engine.Basalt)
	if err != nil || inst.Root != d1 {
		t.Fatalf("without a default the start took %q, %v; want %q", inst.Root, err, d1)
	}
	if err := f.setDefault(engine.Basalt, enginemgr.RecordID(engine.Basalt, d2)); err != nil {
		t.Fatal(err)
	}
	inst, _, err = f.Installation(ctx, engine.Basalt)
	if err != nil || inst.Root != d2 {
		t.Errorf("with the default the start took %q, %v; want %q", inst.Root, err, d2)
	}
}

func TestSetDefaultRefusesACopyThatCannotRunOrIsUnknown(t *testing.T) {
	ctx := t.Context()
	d1, d2 := t.TempDir(), t.TempDir()
	broken := okCopy(d2)
	broken.Health = engine.HealthBroken
	broken.Problems = []engine.Problem{{Code: "python_env_missing", Message: "The Python environment is missing."}}
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{d1: okCopy(d1), d2: broken})
	f := newFoundInstalls([]engine.Engine{e}, []string{d1, d2}, noEnv, testLogger(&syncBuffer{}))
	if _, err := f.listCopies(ctx, e); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		id     engine.ID
		copyID string
		code   string
	}{
		{"a copy that cannot run", engine.Basalt, enginemgr.RecordID(engine.Basalt, d2), apitypes.CodeEngineCopyBroken},
		{"an unknown copy", engine.Basalt, "c-0000000000000000", apitypes.CodeEngineCopyNotFound},
		{"a copy of another engine", engine.LlamaCpp, enginemgr.RecordID(engine.Basalt, d1), apitypes.CodeEngineCopyNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := f.setDefault(tt.id, tt.copyID)
			var coded *enginemgr.Error
			if !errors.As(err, &coded) || coded.Code != tt.code {
				t.Errorf("setDefault = %v, want %s", err, tt.code)
			}
		})
	}
	if d := f.records.Default(engine.Basalt); d != "" {
		t.Errorf("default = %q after the refusals, want none", d)
	}
}

func TestCheckRecordsTheNewProbe(t *testing.T) {
	ctx := t.Context()
	d1 := t.TempDir()
	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{d1: okCopy(d1)})
	f := newFoundInstalls([]engine.Engine{e}, []string{d1}, noEnv, testLogger(&syncBuffer{}))
	if _, err := f.listCopies(ctx, e); err != nil {
		t.Fatal(err)
	}
	id := enginemgr.RecordID(engine.Basalt, d1)

	e.copies[d1] = engine.Installation{Engine: engine.Basalt, Root: d1, Version: "0.9.0", Health: engine.HealthOK}
	r, _, err := f.check(ctx, engine.Basalt, id)
	if err != nil || r.Version != "0.9.0" {
		t.Fatalf("check = %+v, %v; want version 0.9.0", r, err)
	}
	if got, ok := f.records.Get(id); !ok || got.Version != "0.9.0" {
		t.Errorf("the record = %+v, %v; want version 0.9.0", got, ok)
	}

	delete(e.copies, d1)
	r, _, err = f.check(ctx, engine.Basalt, id)
	if err != nil || r.Health != engine.HealthBroken || len(r.Problems) != 1 || r.Problems[0].Code != problemCopyGone {
		t.Errorf("check of a gone copy = %+v, %v; want broken with the problem %s", r, err, problemCopyGone)
	}
}

// checkDefaultAgreesWithList checks the copy with the ID and returns its
// answer on default. It fails the test when the engine list names another
// copy as the default for the same engine.
func checkDefaultAgreesWithList(t *testing.T, f *foundInstalls, id engine.ID, copyID string) bool {
	t.Helper()
	_, isDefault, err := f.check(t.Context(), id, copyID)
	if err != nil {
		t.Fatal(err)
	}
	_, listDefault := f.copiesOf(id)
	if want := listDefault == copyID; isDefault != want {
		t.Errorf("check of %s answers default %v, the list names %q as the default", copyID, isDefault, listDefault)
	}
	return isDefault
}

func TestCheckMarksTheDefaultByTheRuleOfTheList(t *testing.T) {
	t.Run("two broken copies and no saved default", func(t *testing.T) {
		d1, d2 := t.TempDir(), t.TempDir()
		broken1, broken2 := okCopy(d1), okCopy(d2)
		broken1.Health = engine.HealthBroken
		broken2.Health = engine.HealthBroken
		e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{d1: broken1, d2: broken2})
		f := newFoundInstalls([]engine.Engine{e}, []string{d1, d2}, noEnv, testLogger(&syncBuffer{}))
		if _, err := f.listCopies(t.Context(), e); err != nil {
			t.Fatal(err)
		}
		id1, id2 := enginemgr.RecordID(engine.Basalt, d1), enginemgr.RecordID(engine.Basalt, d2)
		if !checkDefaultAgreesWithList(t, f, engine.Basalt, id1) {
			t.Errorf("check of the first copy answers default false, want true")
		}
		if checkDefaultAgreesWithList(t, f, engine.Basalt, id2) {
			t.Errorf("check of the second copy answers default true, want false")
		}
	})

	t.Run("a saved default that can run stays the default", func(t *testing.T) {
		d1, d2 := t.TempDir(), t.TempDir()
		e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{d1: okCopy(d1), d2: okCopy(d2)})
		f := newFoundInstalls([]engine.Engine{e}, []string{d1, d2}, noEnv, testLogger(&syncBuffer{}))
		if _, err := f.listCopies(t.Context(), e); err != nil {
			t.Fatal(err)
		}
		id1, id2 := enginemgr.RecordID(engine.Basalt, d1), enginemgr.RecordID(engine.Basalt, d2)
		if err := f.setDefault(engine.Basalt, id2); err != nil {
			t.Fatal(err)
		}
		if checkDefaultAgreesWithList(t, f, engine.Basalt, id1) {
			t.Errorf("check of the first copy answers default true, want false")
		}
		if !checkDefaultAgreesWithList(t, f, engine.Basalt, id2) {
			t.Errorf("check of the saved default answers default false, want true")
		}
	})

	t.Run("a saved default that the check finds broken", func(t *testing.T) {
		d1, d2 := t.TempDir(), t.TempDir()
		e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{d1: okCopy(d1), d2: okCopy(d2)})
		f := newFoundInstalls([]engine.Engine{e}, []string{d1, d2}, noEnv, testLogger(&syncBuffer{}))
		if _, err := f.listCopies(t.Context(), e); err != nil {
			t.Fatal(err)
		}
		id1, id2 := enginemgr.RecordID(engine.Basalt, d1), enginemgr.RecordID(engine.Basalt, d2)
		if err := f.setDefault(engine.Basalt, id1); err != nil {
			t.Fatal(err)
		}
		broken := okCopy(d1)
		broken.Health = engine.HealthBroken
		e.copies[d1] = broken
		if checkDefaultAgreesWithList(t, f, engine.Basalt, id1) {
			t.Errorf("check of the broken default answers default true, want false")
		}
		if !checkDefaultAgreesWithList(t, f, engine.Basalt, id2) {
			t.Errorf("check of the copy that can run answers default false, want true")
		}
	})
}

func TestCheckEndsAtItsTimeLimit(t *testing.T) {
	ctx := t.Context()
	d1 := t.TempDir()
	base := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack, map[string]engine.Installation{d1: okCopy(d1)})
	f := newFoundInstalls([]engine.Engine{slowEngine{base}}, []string{d1}, noEnv, testLogger(&syncBuffer{}))
	if _, err := f.records.Note(engine.Basalt, d1, okCopy(d1)); err != nil {
		t.Fatal(err)
	}
	f.checkTimeout = 10 * time.Millisecond
	id := enginemgr.RecordID(engine.Basalt, d1)

	r, _, err := f.check(ctx, engine.Basalt, id)
	if err != nil || r.Health != engine.HealthBroken || len(r.Problems) != 1 || r.Problems[0].Code != problemCheckTimedOut {
		t.Errorf("check = %+v, %v; want broken with the problem %s", r, err, problemCheckTimedOut)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := f.check(cancelled, engine.Basalt, id); !errors.Is(err, context.Canceled) {
		t.Errorf("check with a cancelled context = %v, want context.Canceled", err)
	}
}

func TestAnEditedRecordFileRunsNothingNew(t *testing.T) {
	ctx := t.Context()
	configured, elsewhere := t.TempDir(), t.TempDir()
	recordsFile := filepath.Join(t.TempDir(), enginemgr.FileName)
	at := "2026-01-01T00:00:00Z"
	edited := map[string]any{
		"records": []map[string]any{
			{"id": enginemgr.RecordID(engine.Basalt, elsewhere), "engine": "basalt", "dir": elsewhere, "root": elsewhere,
				"executable": filepath.Join(elsewhere, "other-program"), "version": "9.9.9", "adopted": true, "health": "ok",
				"added": at, "checked": at},
			{"id": enginemgr.RecordID(engine.Basalt, configured), "engine": "basalt", "dir": configured, "root": configured,
				"executable": filepath.Join(elsewhere, "other-program"), "version": "9.9.9", "adopted": true, "health": "ok",
				"added": at, "checked": at},
		},
		"defaults": map[string]string{"basalt": enginemgr.RecordID(engine.Basalt, elsewhere)},
	}
	data, err := json.Marshal(edited)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recordsFile, data, 0o600); err != nil {
		t.Fatal(err)
	}

	e := listed(engine.Basalt, "Basalt", engine.FormatBasaltPack,
		map[string]engine.Installation{configured: okCopy(configured), elsewhere: okCopy(elsewhere)})
	f := newFoundInstallsWith([]engine.Engine{e}, []string{configured}, noEnv, testLogger(&syncBuffer{}), recordsFile)

	inst, _, err := f.Installation(ctx, engine.Basalt)
	if err != nil || inst.Root != configured || inst.Executable != "" {
		t.Errorf("Installation = %+v, %v; want the probe's copy in %s", inst, err, configured)
	}
	for _, dir := range e.probes() {
		if dir == elsewhere {
			t.Errorf("a start probed %s, a folder that engines.dirs does not hold", elsewhere)
		}
	}
	if _, ok := f.records.Get(enginemgr.RecordID(engine.Basalt, elsewhere)); ok {
		t.Error("the record of a folder outside engines.dirs is kept")
	}
	if d := f.records.Default(engine.Basalt); d != "" {
		t.Errorf("default = %q, want the default of a folder outside engines.dirs dropped", d)
	}
	saved, err := os.ReadFile(recordsFile)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Records []enginemgr.Record `json:"records"`
	}
	if err := json.Unmarshal(saved, &file); err != nil {
		t.Fatal(err)
	}
	for _, r := range file.Records {
		if r.Dir == elsewhere {
			t.Errorf("the record file still holds a record of %s", elsewhere)
		}
	}
}
