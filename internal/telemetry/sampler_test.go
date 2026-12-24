package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/winsys"
)

// fakeClock moves on by Interval at each After. The test sends the ticks.
type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	ticks chan time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC), ticks: make(chan time.Time)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.ticks
}

// fakeGPU is a GPUSource with fixed numbers.
type fakeGPU struct {
	gpu   GPU
	err   error
	ended atomic.Bool
}

func (f *fakeGPU) Run(ctx context.Context) {
	<-ctx.Done()
	f.ended.Store(true)
}

func (f *fakeGPU) Latest(time.Time) (GPU, error) { return f.gpu, f.err }

// fullReaders returns readers with invented values. The CPU times grow by a
// quarter of busy time at each read.
func fullReaders() Readers {
	var reads atomic.Int64
	return Readers{
		GPU: &fakeGPU{gpu: GPU{Name: "Example GPU", MemoryTotalBytes: ptr(int64(96 << 30)), MemoryUsedBytes: ptr(int64(1 << 30))}},
		Memory: func() (winsys.MemoryStatus, error) {
			return winsys.MemoryStatus{PhysicalTotalBytes: 32 << 30, PhysicalAvailableBytes: 12 << 30,
				CommitChargeBytes: 40 << 30, CommitLimitBytes: 130 << 30}, nil
		},
		CPUTimes: func() (winsys.CPUTimes, error) {
			n := time.Duration(reads.Add(1))
			return winsys.CPUTimes{Idle: n * 300 * time.Second, Kernel: n * 350 * time.Second, User: n * 50 * time.Second}, nil
		},
		Power: func() (winsys.PowerStatus, error) {
			return winsys.PowerStatus{Source: winsys.PowerSourceAC, BatteryPercent: 80, BatteryPercentKnown: true}, nil
		},
		DiskFreeSpace: func(path string) (winsys.DiskSpace, error) {
			if path == "example-models" {
				return winsys.DiskSpace{}, fs.ErrNotExist
			}
			return winsys.DiskSpace{FreeBytes: 100 << 30, TotalBytes: 900 << 30}, nil
		},
		Folders: func() machine.Folders { return machine.Folders{Home: "example-home", Models: "example-models"} },
	}
}

func TestSampleHasEveryPart(t *testing.T) {
	s := New(Options{Readers: fullReaders(), Clock: newFakeClock()})
	first := s.take()
	if first.CPUUsePercent != nil {
		t.Errorf("the first sample has a CPU use of %v, want null", *first.CPUUsePercent)
	}
	got := s.take()
	if got.GPU.Name != "Example GPU" || got.GPU.MemoryTotalBytes == nil || *got.GPU.MemoryTotalBytes != 96<<30 {
		t.Errorf("GPU = %+v", got.GPU)
	}
	if got.Memory.AvailableBytes == nil || *got.Memory.AvailableBytes != 12<<30 ||
		got.Memory.TotalBytes == nil || *got.Memory.TotalBytes != 32<<30 ||
		got.Memory.CommitChargeBytes == nil || *got.Memory.CommitChargeBytes != 40<<30 ||
		got.Memory.CommitLimitBytes == nil || *got.Memory.CommitLimitBytes != 130<<30 {
		t.Errorf("Memory = %+v", got.Memory)
	}
	if got.CPUUsePercent == nil || *got.CPUUsePercent != 25 {
		t.Errorf("CPUUsePercent = %v, want 25", got.CPUUsePercent)
	}
	if got.Power.Source != apitypes.VitalsPowerAC || got.Power.BatteryPercent == nil || *got.Power.BatteryPercent != 80 {
		t.Errorf("Power = %+v", got.Power)
	}
	if len(got.Disks) != 2 {
		t.Fatalf("Disks = %+v, want the home disk and the models disk", got.Disks)
	}
	home, models := got.Disks[0], got.Disks[1]
	if home.Role != apitypes.MachineFolderHome || home.FreeBytes == nil || *home.FreeBytes != 100<<30 ||
		home.TotalBytes == nil || *home.TotalBytes != 900<<30 {
		t.Errorf("home disk = %+v", home)
	}
	if models.Role != apitypes.MachineFolderModels || models.FreeBytes != nil || models.TotalBytes != nil {
		t.Errorf("models disk = %+v, want null values for a folder that does not exist", models)
	}
}

// A part that is not read is null on the wire, never 0.
func TestLinuxMemory(t *testing.T) {
	linux := func(enforced bool) Readers {
		readers := fullReaders()
		readers.Memory = func() (winsys.MemoryStatus, error) {
			return winsys.MemoryStatus{PhysicalTotalBytes: 32 << 30, PhysicalAvailableBytes: 12 << 30,
				CommitChargeBytes: 40 << 30, CommitLimitBytes: 130 << 30,
				Linux: &winsys.LinuxMemory{SwapTotalBytes: 8 << 30, SwapFreeBytes: 8 << 30, CommitEnforced: enforced}}, nil
		}
		return readers
	}
	t.Run("the commit limit is not enforced", func(t *testing.T) {
		got := New(Options{Readers: linux(false), Clock: newFakeClock()}).take().Memory
		if got.System != apitypes.MemorySystemLinux {
			t.Errorf("System = %q, want linux", got.System)
		}
		if got.CommitChargeBytes != nil || got.CommitLimitBytes != nil {
			t.Errorf("commit numbers = %v and %v, want null", got.CommitChargeBytes, got.CommitLimitBytes)
		}
		if got.AvailableBytes == nil || *got.AvailableBytes != 12<<30 {
			t.Errorf("AvailableBytes = %v, want 12 GiB", got.AvailableBytes)
		}
	})
	t.Run("the commit limit is enforced", func(t *testing.T) {
		got := New(Options{Readers: linux(true), Clock: newFakeClock()}).take().Memory
		if got.System != apitypes.MemorySystemLinux {
			t.Errorf("System = %q, want linux", got.System)
		}
		if got.CommitChargeBytes == nil || *got.CommitChargeBytes != 40<<30 ||
			got.CommitLimitBytes == nil || *got.CommitLimitBytes != 130<<30 {
			t.Errorf("commit numbers = %v and %v, want 40 GiB and 130 GiB", got.CommitChargeBytes, got.CommitLimitBytes)
		}
	})
	t.Run("Windows has no system in the form", func(t *testing.T) {
		got := New(Options{Readers: fullReaders(), Clock: newFakeClock()}).take().Memory
		if got.System != "" {
			t.Errorf("System = %q, want empty", got.System)
		}
		data, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), `"system"`) {
			t.Errorf("the memory JSON holds a system: %s", data)
		}
	})
}

func TestNoReadersGiveNullsAndNoZeros(t *testing.T) {
	sample := New(Options{Clock: newFakeClock()}).take()
	body, err := json.Marshal(sample)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{`"cpu_use_percent":null`, `"available_bytes":null`, `"memory_total_bytes":null`,
		`"utilization_percent":null`, `"battery_percent":null`, `"disks":[]`, `"source":"unknown"`} {
		if !strings.Contains(text, want) {
			t.Errorf("sample = %s, want %s", text, want)
		}
	}
	// The time of the sample holds ":0" too, so look for a zero value only.
	if strings.Contains(text, ":0,") || strings.Contains(text, ":0}") {
		t.Errorf("sample = %s, holds a zero", text)
	}
}

func TestAFailedReaderIsNullAndLoggedOnce(t *testing.T) {
	var logs bytes.Buffer
	failing := true
	readers := Readers{Memory: func() (winsys.MemoryStatus, error) {
		if failing {
			return winsys.MemoryStatus{}, errors.New("example failure")
		}
		return winsys.MemoryStatus{PhysicalTotalBytes: 1 << 30}, nil
	}}
	s := New(Options{Readers: readers, Clock: newFakeClock(), Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	for range 3 {
		if got := s.take(); got.Memory.TotalBytes != nil {
			t.Errorf("a failed read gave Memory = %+v", got.Memory)
		}
	}
	if n := strings.Count(logs.String(), "example failure"); n != 1 {
		t.Errorf("the failure is in the log %d times, want 1: %s", n, logs.String())
	}
	failing = false
	if got := s.take(); got.Memory.TotalBytes == nil {
		t.Error("the reader works again, and Memory is still null")
	}
	if !strings.Contains(logs.String(), "works again") {
		t.Errorf("the log does not say that the reader works again: %s", logs.String())
	}
}

func TestNotYetIsNotLogged(t *testing.T) {
	var logs bytes.Buffer
	s := New(Options{Readers: Readers{GPU: &fakeGPU{err: errNotYet}}, Clock: newFakeClock(),
		Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	if got := s.take(); got.GPU.MemoryTotalBytes != nil {
		t.Errorf("GPU = %+v, want nulls", got.GPU)
	}
	if logs.Len() != 0 {
		t.Errorf("the log holds %s, want nothing", logs.String())
	}
}

func TestADiskThatDoesNotAnswerIsNullAndNotAskedAgain(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	readers := Readers{
		Folders: func() machine.Folders { return machine.Folders{Home: "example-home"} },
		DiskFreeSpace: func(string) (winsys.DiskSpace, error) {
			calls.Add(1)
			<-release
			return winsys.DiskSpace{FreeBytes: 1 << 30, TotalBytes: 2 << 30}, nil
		},
	}
	s := New(Options{Readers: readers, Clock: newFakeClock()})
	s.diskWait = 10 * time.Millisecond
	for range 2 {
		got := s.take()
		if len(got.Disks) != 1 || got.Disks[0].FreeBytes != nil {
			t.Errorf("Disks = %+v, want one entry with null values", got.Disks)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("the disk was asked %d times while the first read ran, want 1", calls.Load())
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := s.take()
		if got.Disks[0].FreeBytes != nil && *got.Disks[0].FreeBytes == 1<<30 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the disk has no value after its read returned")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestNoModelsFolderGivesOnlyTheHomeDisk(t *testing.T) {
	readers := fullReaders()
	readers.Folders = func() machine.Folders { return machine.Folders{Home: "example-home"} }
	got := New(Options{Readers: readers, Clock: newFakeClock()}).take()
	if len(got.Disks) != 1 || got.Disks[0].Role != apitypes.MachineFolderHome {
		t.Errorf("Disks = %+v, want the home disk only", got.Disks)
	}
}

// waitSample returns the next sample on the hub.
func waitSample(t *testing.T, sub *events.Subscription) Sample {
	t.Helper()
	select {
	case ev := <-sub.Events():
		sample, ok := ev.Data.(Sample)
		if !ok {
			t.Fatalf("the event holds %T, want a Sample", ev.Data)
		}
		return sample
	case <-time.After(5 * time.Second):
		t.Fatal("no sample on the hub")
	}
	return Sample{}
}

func TestRunPublishesAndKeepsAtMostTheRingSize(t *testing.T) {
	hub := events.NewHub()
	defer hub.Close()
	sub := hub.Subscribe([]string{apitypes.TopicVitals}, historySize+10)
	clk := newFakeClock()
	start := clk.Now()
	s := New(Options{Events: hub, Clock: clk})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()
	total := historySize + 5
	var last Sample
	for i := range total {
		last = waitSample(t, sub)
		if want := start.Add(time.Duration(i) * Interval); !last.At.Equal(want) {
			t.Fatalf("sample %d is at %v, want %v", i, last.At, want)
		}
		if i < total-1 {
			clk.ticks <- time.Time{}
		}
	}
	cancel()
	<-done

	history := s.History()
	if len(history) != historySize {
		t.Fatalf("the history holds %d samples, want %d", len(history), historySize)
	}
	if want := start.Add(5 * Interval); !history[0].At.Equal(want) {
		t.Errorf("the oldest sample is at %v, want %v", history[0].At, want)
	}
	if latest, ok := s.Latest(); !ok || !latest.At.Equal(last.At) {
		t.Errorf("Latest = %v, %v, want the last published sample at %v", latest.At, ok, last.At)
	}
}

func TestRunStopsWithItsContextAndStopsTheGPUSource(t *testing.T) {
	gpu := &fakeGPU{}
	hub := events.NewHub()
	defer hub.Close()
	sub := hub.Subscribe([]string{apitypes.TopicVitals}, 4)
	s := New(Options{Readers: Readers{GPU: gpu}, Events: hub, Clock: newFakeClock()})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		s.Run(ctx)
		close(done)
	}()
	waitSample(t, sub)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after its context ended")
	}
	if !gpu.ended.Load() {
		t.Error("Run returned before the GPU source ended")
	}
}

func TestLatestBeforeTheFirstSample(t *testing.T) {
	s := New(Options{})
	if _, ok := s.Latest(); ok {
		t.Error("Latest gave a sample before the first one")
	}
	if h := s.History(); h == nil || len(h) != 0 {
		t.Errorf("History = %#v, want an empty list that is not nil", h)
	}
}

// TestMemoryOfTakesTheSmallerLimit checks that the memory limit of the control
// group of Spork lowers the total and the available RAM, and that no limit, or
// one above the RAM, changes nothing.
func TestMemoryOfTakesTheSmallerLimit(t *testing.T) {
	const gib = 1 << 30
	tests := []struct {
		name      string
		status    winsys.MemoryStatus
		wantTotal int64
		wantAvail int64
	}{
		{
			name:      "no limit",
			status:    winsys.MemoryStatus{PhysicalTotalBytes: 32 * gib, PhysicalAvailableBytes: 12 * gib, Linux: &winsys.LinuxMemory{LimitRead: true}},
			wantTotal: 32 * gib, wantAvail: 12 * gib,
		},
		{
			name: "limit below the RAM",
			status: winsys.MemoryStatus{PhysicalTotalBytes: 32 * gib, PhysicalAvailableBytes: 12 * gib,
				Linux: &winsys.LinuxMemory{LimitRead: true, LimitBytes: 9 * gib, LimitAvailableBytes: 5 * gib}},
			wantTotal: 9 * gib, wantAvail: 5 * gib,
		},
		{
			name: "system available below the limit",
			status: winsys.MemoryStatus{PhysicalTotalBytes: 32 * gib, PhysicalAvailableBytes: 3 * gib,
				Linux: &winsys.LinuxMemory{LimitRead: true, LimitBytes: 9 * gib, LimitAvailableBytes: 5 * gib}},
			wantTotal: 9 * gib, wantAvail: 3 * gib,
		},
		{
			name: "limit at or above the RAM is no limit in the reader, and changes nothing here",
			status: winsys.MemoryStatus{PhysicalTotalBytes: 32 * gib, PhysicalAvailableBytes: 12 * gib,
				Linux: &winsys.LinuxMemory{LimitRead: true, LimitBytes: 40 * gib, LimitAvailableBytes: 20 * gib}},
			wantTotal: 32 * gib, wantAvail: 12 * gib,
		},
		{
			name:      "Windows has no limit",
			status:    winsys.MemoryStatus{PhysicalTotalBytes: 32 * gib, PhysicalAvailableBytes: 12 * gib},
			wantTotal: 32 * gib, wantAvail: 12 * gib,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := memoryOf(tt.status)
			if got.TotalBytes == nil || *got.TotalBytes != tt.wantTotal {
				t.Errorf("TotalBytes = %v, want %d", got.TotalBytes, tt.wantTotal)
			}
			if got.AvailableBytes == nil || *got.AvailableBytes != tt.wantAvail {
				t.Errorf("AvailableBytes = %v, want %d", got.AvailableBytes, tt.wantAvail)
			}
		})
	}
}

func TestALateGPUKeepsItsSizeInTheSample(t *testing.T) {
	var logs bytes.Buffer
	gpu := &fakeGPU{
		gpu: GPU{Name: "Example GPU", MemoryTotalBytes: ptr(int64(96 << 30))},
		err: errors.New("example silence"),
	}
	s := New(Options{Readers: Readers{GPU: gpu}, Clock: newFakeClock(), Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	for range 3 {
		got := s.take()
		if got.GPU.Name != "Example GPU" || got.GPU.MemoryTotalBytes == nil || *got.GPU.MemoryTotalBytes != 96<<30 {
			t.Fatalf("GPU = %+v, want the name and the memory size", got.GPU)
		}
		if got.GPU.MemoryUsedBytes != nil || got.GPU.UtilizationPercent != nil ||
			got.GPU.TemperatureCelsius != nil || got.GPU.PowerWatts != nil {
			t.Errorf("GPU = %+v, want every live value null", got.GPU)
		}
	}
	if n := strings.Count(logs.String(), "example silence"); n != 1 {
		t.Errorf("the failure is in the log %d times, want 1: %s", n, logs.String())
	}
}
