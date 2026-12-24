package telemetry

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// recordedLoop is the output of two rounds of the tool, with the NPU first.
// The names and numbers are invented.
const recordedLoop = "0, , , , , , Example NPU\n" +
	"1, 98304, 40000, 10, 50, 12.00, Example GPU\n" +
	"\n" +
	"0, , , , , , Example NPU\n" +
	"1, 98304, 41000, 37, 52, 18.40, Example GPU\n"

var smiTime = time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)

func TestSMIKeepsTheLastLineOfTheGPU(t *testing.T) {
	smi := newSMIWith(nil)
	smi.now = func() time.Time { return smiTime }
	if err := smi.consume(strings.NewReader(recordedLoop)); err != nil {
		t.Fatalf("consume: %v", err)
	}
	gpu, err := smi.Latest(smiTime.Add(Interval))
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if gpu.Name != "Example GPU" || gpu.MemoryUsedBytes == nil || *gpu.MemoryUsedBytes != 41000<<20 ||
		gpu.UtilizationPercent == nil || *gpu.UtilizationPercent != 37 || gpu.PowerWatts == nil || *gpu.PowerWatts != 18.4 {
		t.Errorf("Latest = %+v, want the second round of the GPU", gpu)
	}
}

func TestSMIWithoutAGPU(t *testing.T) {
	smi := newSMIWith(nil)
	smi.now = func() time.Time { return smiTime }
	if err := smi.consume(strings.NewReader("0, , , , , , Example NPU\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := smi.Latest(smiTime); err == nil {
		t.Error("Latest without a GPU gave no error")
	}
}

func TestSMIStaleLineIsAnError(t *testing.T) {
	smi := newSMIWith(nil)
	smi.now = func() time.Time { return smiTime }
	if err := smi.consume(strings.NewReader(recordedLoop)); err != nil {
		t.Fatal(err)
	}
	if _, err := smi.Latest(smiTime.Add(staleAfter + time.Second)); err == nil {
		t.Error("Latest of an old line gave no error")
	}
}

func TestSMIBeforeTheFirstLineIsNotYet(t *testing.T) {
	smi := newSMIWith(nil)
	if _, err := smi.Latest(smiTime); !errors.Is(err, errNotYet) {
		t.Errorf("Latest = %v, want errNotYet", err)
	}
}

func TestSMIStopsWhenTheToolIsMissing(t *testing.T) {
	var starts atomic.Int32
	smi := newSMIWith(func(context.Context) (io.Reader, func() error, error) {
		starts.Add(1)
		return nil, nil, ErrToolMissing
	})
	smi.Run(context.Background()) // returns at once
	if starts.Load() != 1 {
		t.Errorf("the tool was started %d times, want 1", starts.Load())
	}
	if _, err := smi.Latest(smiTime); !errors.Is(err, ErrToolMissing) {
		t.Errorf("Latest = %v, want ErrToolMissing", err)
	}
}

func TestSMIStartsTheToolAgainAfterItEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var starts atomic.Int32
	smi := newSMIWith(func(context.Context) (io.Reader, func() error, error) {
		if starts.Add(1) == 2 {
			cancel()
		}
		return strings.NewReader(recordedLoop), func() error { return nil }, nil
	})
	smi.restartWait = 0
	smi.Run(ctx)
	if starts.Load() != 2 {
		t.Errorf("the tool was started %d times, want 2", starts.Load())
	}
}

func TestSMIRunEndsWithItsContext(t *testing.T) {
	started := make(chan struct{})
	smi := newSMIWith(func(ctx context.Context) (io.Reader, func() error, error) {
		r, w := io.Pipe()
		go func() {
			<-ctx.Done()
			_ = w.CloseWithError(ctx.Err())
		}()
		close(started)
		return r, func() error { return nil }, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		smi.Run(ctx)
		close(done)
	}()
	<-started
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after its context ended")
	}
}

func TestFindToolUsesNativeNameOnLinux(t *testing.T) {
	var asked string
	program := filepath.Join(t.TempDir(), "nvidia-smi")
	got, err := findTool("linux", func(string) string { return "" }, func(name string) (string, error) {
		asked = name
		return program, nil
	})
	if err != nil || got != program || asked != "nvidia-smi" {
		t.Errorf("findTool = %q, %v, asked %q; want native nvidia-smi", got, err, asked)
	}
}

func TestFindToolDoesNotTryWindowsNameOnLinux(t *testing.T) {
	var asked []string
	_, err := findTool("linux", func(string) string { return "" }, func(name string) (string, error) {
		asked = append(asked, name)
		return "", errors.New("not found")
	})
	if !errors.Is(err, ErrToolMissing) {
		t.Fatalf("findTool error = %v, want ErrToolMissing", err)
	}
	if !slices.Equal(asked, []string{"nvidia-smi", wslToolPath}) {
		t.Errorf("lookups = %q, want nvidia-smi then %s", asked, wslToolPath)
	}
}

func TestFindToolUsesTheWSLPathWhenPATHHasNoTool(t *testing.T) {
	program := filepath.Join(t.TempDir(), "nvidia-smi")
	got, err := findTool("linux", func(string) string { return "" }, func(name string) (string, error) {
		if name == wslToolPath {
			return program, nil
		}
		return "", errors.New("not found")
	})
	if err != nil || got != program {
		t.Errorf("findTool = %q, %v, want %q", got, err, program)
	}
}

func TestFindTool(t *testing.T) {
	program := filepath.Join(t.TempDir(), "nvidia-smi")
	tests := []struct {
		name     string
		lookPath func(string) (string, error)
		want     string
		wantErr  error
	}{
		{"on PATH", func(string) (string, error) { return program, nil }, program, nil},
		{"missing", func(string) (string, error) { return "", errors.New("not found") }, "", ErrToolMissing},
		{"a relative path", func(string) (string, error) { return toolFile, nil }, "", ErrToolMissing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// "linux" skips the system folder of Windows, so the test reads
			// no folder of the machine.
			got, err := findTool("linux", func(string) string { return "" }, tt.lookPath)
			if got != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("findTool = %q, %v, want %q, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
	if _, err := findTool("windows", func(string) string { return "" },
		func(string) (string, error) { return filepath.Join(t.TempDir(), "nvidia-smi.bat"), nil }); !errors.Is(err, ErrToolMissing) {
		t.Errorf("findTool took a file that is not a program: %v", err)
	}
}

func TestToolEnvOmitsLinuxLibraryPath(t *testing.T) {
	got := toolEnv(func(name string) string {
		if name == "LD_LIBRARY_PATH" {
			return "/cuda/lib"
		}
		return ""
	})
	if slices.Contains(got, "LD_LIBRARY_PATH=/cuda/lib") {
		t.Errorf("toolEnv = %v, must not contain LD_LIBRARY_PATH", got)
	}
}

func TestToolEnvHoldsOnlyTwoVariables(t *testing.T) {
	values := map[string]string{"SystemRoot": `X:\Windows`, "ProgramFiles": `X:\Programs`, "PATH": "x", "SPORK_HOME": "y"}
	got := toolEnv(func(name string) string { return values[name] })
	want := []string{`SystemRoot=X:\Windows`, `ProgramFiles=X:\Programs`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("toolEnv = %v, want %v", got, want)
	}
	if empty := toolEnv(func(string) string { return "" }); empty == nil || len(empty) != 0 {
		t.Errorf("toolEnv of nothing = %#v, want an empty list that is not nil", empty)
	}
}

func TestSMIKeepsTheStaticFactsWhileTheToolIsSilent(t *testing.T) {
	smi := newSMIWith(nil)
	smi.now = func() time.Time { return smiTime }
	if err := smi.consume(strings.NewReader(recordedLoop)); err != nil {
		t.Fatal(err)
	}
	gpu, err := smi.Latest(smiTime.Add(staleAfter + time.Second))
	if err == nil {
		t.Fatal("Latest of an old line gave no error")
	}
	if gpu.Name != "Example GPU" || gpu.MemoryTotalBytes == nil || *gpu.MemoryTotalBytes != 98304<<20 {
		t.Errorf("Latest = %+v, want the name and the memory size of the GPU", gpu)
	}
	if gpu.MemoryUsedBytes != nil || gpu.UtilizationPercent != nil || gpu.TemperatureCelsius != nil || gpu.PowerWatts != nil {
		t.Errorf("Latest = %+v, want every live value null", gpu)
	}
}

func TestSMIKeepsTheStaticFactsAfterTheToolEnds(t *testing.T) {
	smi := newSMIWith(nil)
	smi.now = func() time.Time { return smiTime }
	if err := smi.consume(strings.NewReader(recordedLoop)); err != nil {
		t.Fatal(err)
	}
	if _, err := smi.Latest(smiTime.Add(Interval)); err != nil {
		t.Fatalf("Latest of a fresh line: %v", err)
	}
	smi.fail(errors.New("the NVIDIA tool ended"))
	gpu, err := smi.Latest(smiTime.Add(Interval))
	if err == nil {
		t.Fatal("Latest after the end of the tool gave no error")
	}
	if gpu.Name != "Example GPU" || gpu.MemoryTotalBytes == nil || *gpu.MemoryTotalBytes != 98304<<20 {
		t.Errorf("Latest = %+v, want the name and the memory size of the GPU", gpu)
	}
	if gpu.MemoryUsedBytes != nil || gpu.UtilizationPercent != nil || gpu.TemperatureCelsius != nil || gpu.PowerWatts != nil {
		t.Errorf("Latest = %+v, want every live value null", gpu)
	}
}

func TestSMIFactsAreACopy(t *testing.T) {
	smi := newSMIWith(nil)
	smi.now = func() time.Time { return smiTime }
	if err := smi.consume(strings.NewReader(recordedLoop)); err != nil {
		t.Fatal(err)
	}
	first, err := smi.Latest(smiTime.Add(Interval))
	if err != nil {
		t.Fatal(err)
	}
	*first.MemoryTotalBytes = 1
	silent, _ := smi.Latest(smiTime.Add(staleAfter + time.Second))
	*silent.MemoryTotalBytes = 2
	again, _ := smi.Latest(smiTime.Add(staleAfter + time.Second))
	if again.MemoryTotalBytes == nil || *again.MemoryTotalBytes != 98304<<20 {
		t.Errorf("the kept size = %v, want the size of the line; a sample changed the kept one", again.MemoryTotalBytes)
	}
}

func TestSMIDropsTheFactsWithoutATool(t *testing.T) {
	smi := newSMIWith(nil)
	smi.now = func() time.Time { return smiTime }
	if err := smi.consume(strings.NewReader(recordedLoop)); err != nil {
		t.Fatal(err)
	}
	if _, err := smi.Latest(smiTime.Add(Interval)); err != nil {
		t.Fatal(err)
	}
	smi.fail(ErrToolMissing)
	gpu, err := smi.Latest(smiTime.Add(Interval))
	if !errors.Is(err, ErrToolMissing) {
		t.Errorf("Latest = %v, want ErrToolMissing", err)
	}
	if gpu.Name != "" || gpu.MemoryTotalBytes != nil {
		t.Errorf("Latest = %+v, want no facts without a tool", gpu)
	}
}

func TestSMIDropsTheFactsWithoutAGPU(t *testing.T) {
	smi := newSMIWith(nil)
	smi.now = func() time.Time { return smiTime }
	if err := smi.consume(strings.NewReader(recordedLoop)); err != nil {
		t.Fatal(err)
	}
	if _, err := smi.Latest(smiTime.Add(Interval)); err != nil {
		t.Fatal(err)
	}
	smi.fail(errors.New("the NVIDIA tool ended"))
	if err := smi.consume(strings.NewReader("0, , , , , , Example NPU\n")); err != nil {
		t.Fatal(err)
	}
	gpu, err := smi.Latest(smiTime.Add(Interval))
	if err == nil {
		t.Fatal("Latest of a list without a GPU gave no error")
	}
	if gpu.Name != "" || gpu.MemoryTotalBytes != nil {
		t.Errorf("Latest = %+v, want no facts for a list without a GPU", gpu)
	}
	smi.fail(errors.New("the NVIDIA tool ended"))
	if gpu, _ := smi.Latest(smiTime.Add(Interval)); gpu.Name != "" || gpu.MemoryTotalBytes != nil {
		t.Errorf("Latest after the list = %+v, want the facts still dropped", gpu)
	}
}

func TestSMIKeptFactsAreACopy(t *testing.T) {
	kept := func(t *testing.T) *SMI {
		t.Helper()
		smi := newSMIWith(nil)
		smi.now = func() time.Time { return smiTime }
		if err := smi.consume(strings.NewReader(recordedLoop)); err != nil {
			t.Fatal(err)
		}
		if _, err := smi.Latest(smiTime.Add(Interval)); err != nil {
			t.Fatalf("Latest of a fresh line: %v", err)
		}
		return smi
	}
	// check writes through the size of one result, then reads the kept size
	// again: the second read must still hold the size of the line.
	check := func(t *testing.T, path string, read func() (GPU, error)) {
		t.Helper()
		first, err := read()
		if err == nil {
			t.Fatalf("%s: Latest gave no error", path)
		}
		if first.MemoryTotalBytes == nil {
			t.Fatalf("%s: the first result holds no size", path)
		}
		*first.MemoryTotalBytes = 1
		second, _ := read()
		if second.MemoryTotalBytes == nil || *second.MemoryTotalBytes != 98304<<20 {
			t.Errorf("%s: the kept size = %v, want the size of the line; a result shared the kept pointer", path, second.MemoryTotalBytes)
		}
	}
	t.Run("ended", func(t *testing.T) {
		smi := kept(t)
		smi.fail(errors.New("the NVIDIA tool ended"))
		check(t, "ended", func() (GPU, error) { return smi.Latest(smiTime.Add(Interval)) })
	})
	t.Run("stale", func(t *testing.T) {
		// A result of a silent tool must not share the kept size with the
		// facts that a later read of an ended tool gives.
		smi := kept(t)
		stale, err := smi.Latest(smiTime.Add(staleAfter + time.Second))
		if err == nil || stale.MemoryTotalBytes == nil {
			t.Fatalf("stale: Latest = %+v, %v; want an error and a size", stale, err)
		}
		*stale.MemoryTotalBytes = 1
		smi.fail(errors.New("the NVIDIA tool ended"))
		later, _ := smi.Latest(smiTime.Add(staleAfter + time.Second))
		if later.MemoryTotalBytes == nil || *later.MemoryTotalBytes != 98304<<20 {
			t.Errorf("stale: the kept size = %v, want the size of the line; a stale result shared the kept pointer", later.MemoryTotalBytes)
		}
	})
}
