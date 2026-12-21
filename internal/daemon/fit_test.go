package daemon

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/machine"
)

// TestFoundInstallsKeptNeverSearches checks that Kept answers from the copies
// that a start or a search kept. It runs no probe, and it finds nothing that
// nothing kept.
func TestFoundInstallsKeptNeverSearches(t *testing.T) {
	d1 := t.TempDir()
	p := &probeEngine{id: engine.Basalt, copies: map[string]engine.Installation{d1: okCopy(d1)}}
	f := newFoundInstalls([]engine.Engine{p}, []string{d1}, noEnv, testLogger(&syncBuffer{}))

	if _, ok := f.Kept(engine.Basalt); ok {
		t.Fatal("Kept found a copy that nothing kept")
	}
	if got := p.probes(); len(got) != 0 {
		t.Errorf("Kept probed %q, want no probe", got)
	}

	if _, _, err := f.Installation(context.Background(), engine.Basalt); err != nil {
		t.Fatal(err)
	}
	probedBefore := len(p.probes())
	in, ok := f.Kept(engine.Basalt)
	if !ok || in.Installation.Root != d1 {
		t.Fatalf("Kept = %+v, %v; want the copy in %s", in, ok, d1)
	}
	if got := len(p.probes()); got != probedBefore {
		t.Errorf("Kept probed the folders again: %d probes, want %d", got, probedBefore)
	}

	f.setDirs(nil)
	if _, ok := f.Kept(engine.Basalt); ok {
		t.Error("Kept still found the copy after setDirs")
	}
}

// TestMachineRecordKeepsTheLastRead checks that the profile of the last read
// that succeeded is kept. A failed read keeps nothing, and a caller of the
// reader sees its error.
func TestMachineRecordKeepsTheLastRead(t *testing.T) {
	var reads []error
	profiles := []machine.Profile{
		{GPU: &apitypes.MachineGPU{Name: "first"}},
		{GPU: &apitypes.MachineGPU{Name: "second"}},
	}
	read := func(context.Context) (machine.Profile, error) {
		if len(reads) == 0 {
			reads = append(reads, nil)
			return profiles[0], nil
		}
		if len(reads) == 1 {
			reads = append(reads, errors.New("read failed"))
			return machine.Profile{}, reads[1]
		}
		return profiles[1], nil
	}
	r := &machineRecord{read: read}
	if _, ok := r.Kept(); ok {
		t.Fatal("Kept held a profile before any read")
	}
	if _, err := r.Read(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, ok := r.Kept(); !ok || got.GPU == nil || got.GPU.Name != "first" {
		t.Fatalf("Kept = %+v, %v; want the first profile", got, ok)
	}
	if _, err := r.Read(context.Background()); err == nil {
		t.Fatal("the failed read gave no error")
	}
	if got, ok := r.Kept(); !ok || got.GPU == nil || got.GPU.Name != "first" {
		t.Errorf("a failed read changed the kept profile: %+v, %v", got, ok)
	}
	if _, err := r.Read(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.Kept(); got.GPU == nil || got.GPU.Name != "second" {
		t.Errorf("Kept = %+v, want the newest profile", got)
	}
}

// TestFoundInstallsKeptDoesNotWaitForASearch checks that Kept answers while the
// lock of a search is held: with the copy that was kept, and without one for an
// engine that has no copy yet.
func TestFoundInstallsKeptDoesNotWaitForASearch(t *testing.T) {
	d1 := t.TempDir()
	p := &probeEngine{id: engine.Basalt, copies: map[string]engine.Installation{d1: okCopy(d1)}}
	f := newFoundInstalls([]engine.Engine{p}, []string{d1}, noEnv, testLogger(&syncBuffer{}))
	if _, _, err := f.Installation(context.Background(), engine.Basalt); err != nil {
		t.Fatal(err)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	answers := make(chan bool, 2)
	go func() {
		_, kept := f.Kept(engine.Basalt)
		_, other := f.Kept(engine.VLLM)
		answers <- kept
		answers <- other
	}()
	select {
	case kept := <-answers:
		if !kept {
			t.Error("Kept lost the copy that was kept, while a search held the lock")
		}
		if other := <-answers; other {
			t.Error("Kept found a copy of an engine that has none")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Kept waited for the lock of a search")
	}
}

// waitForKept waits until the record keeps a profile.
func waitForKept(t *testing.T, r *machineRecord) machine.Profile {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if p, ok := r.Kept(); ok {
			return p
		}
		if time.Now().After(deadline) {
			t.Fatal("the record kept no profile in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestReadMachineAtStartKeepsTheProfile checks that the read at the start
// keeps its profile with no other caller.
func TestReadMachineAtStartKeepsTheProfile(t *testing.T) {
	r := &machineRecord{read: func(context.Context) (machine.Profile, error) {
		return machine.Profile{GPU: &apitypes.MachineGPU{Name: "pretend"}}, nil
	}}
	stop := readMachineAtStart(context.Background(), r, testLogger(&syncBuffer{}))
	if got := waitForKept(t, r); got.GPU == nil || got.GPU.Name != "pretend" {
		t.Errorf("Kept = %+v, want the profile of the read", got)
	}
	if err := stop(context.Background()); err != nil {
		t.Errorf("stop: %v", err)
	}
}

// TestReadMachineAtStartDoesNotWaitForTheRead checks that the start returns
// while the read runs, and that the stop ends a read that waits for its
// context, keeps nothing, and logs no failure.
func TestReadMachineAtStartDoesNotWaitForTheRead(t *testing.T) {
	started := make(chan struct{})
	r := &machineRecord{read: func(ctx context.Context) (machine.Profile, error) {
		close(started)
		<-ctx.Done()
		return machine.Profile{}, ctx.Err()
	}}
	logs := &syncBuffer{}
	returned := make(chan func(context.Context) error, 1)
	go func() { returned <- readMachineAtStart(context.Background(), r, testLogger(logs)) }()
	var stop func(context.Context) error
	select {
	case stop = <-returned:
	case <-time.After(10 * time.Second):
		t.Fatal("readMachineAtStart waited for the read")
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the read did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if _, ok := r.Kept(); ok {
		t.Error("a read that the stop ended kept a profile")
	}
	if strings.Contains(logs.String(), "could not be read") {
		t.Errorf("the stop was logged as a failed read:\n%s", logs.String())
	}
}

// TestReadMachineAtStartLogsAFailedRead checks that a failed read is logged
// at warn level and keeps nothing.
func TestReadMachineAtStartLogsAFailedRead(t *testing.T) {
	r := &machineRecord{read: func(context.Context) (machine.Profile, error) {
		return machine.Profile{}, errors.New("pretend failure")
	}}
	logs := &syncBuffer{}
	stop := readMachineAtStart(context.Background(), r, testLogger(logs))
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(logs.String(), "pretend failure") {
		if time.Now().After(deadline) {
			t.Fatalf("the failed read was not logged:\n%s", logs.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("the failed read was not logged at warn level:\n%s", logs.String())
	}
	if err := stop(context.Background()); err != nil {
		t.Errorf("stop: %v", err)
	}
	if _, ok := r.Kept(); ok {
		t.Error("a failed read kept a profile")
	}
}

// TestReadMachineAtStartStopHasALimit checks that the stop does not wait
// longer than its context for a read that ignores the cancel.
func TestReadMachineAtStartStopHasALimit(t *testing.T) {
	release := make(chan struct{})
	r := &machineRecord{read: func(context.Context) (machine.Profile, error) {
		<-release
		return machine.Profile{}, nil
	}}
	stop := readMachineAtStart(context.Background(), r, testLogger(&syncBuffer{}))
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("stop = %v, want the end of its context", err)
	}
}
