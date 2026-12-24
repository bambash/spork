package fleet

import (
	"context"
	"reflect"
	"testing"
	"testing/synctest"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/winsys"
)

// lateTool is a machine.Tool with a switch. It answers with one GPU, or it
// waits for the end of its context, as a tool that is late does.
type lateTool struct {
	late bool
}

func (l *lateTool) Query(ctx context.Context) ([]byte, error) {
	if l.late {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return []byte("0, 98304, 621.12, Example GPU\n"), nil
}

// lateFacts is a machine.Facts of an invented Windows on Arm machine. The
// reads that the verdict does not need give winsys.ErrUnsupported.
type lateFacts struct{}

func (lateFacts) Device() (winsys.DeviceInfo, error) {
	return winsys.DeviceInfo{Maker: "Example", Model: "Example"}, nil
}

func (lateFacts) OSVersion() (winsys.WindowsVersion, error) {
	return winsys.WindowsVersion{Major: 10, Minor: 0, Build: 27777}, nil
}

func (lateFacts) ProcessorArchitecture() (winsys.Architecture, error) {
	return winsys.ArchitectureARM64, nil
}

func (lateFacts) ProcessorName() (string, error) {
	return "", winsys.ErrUnsupported
}

func (lateFacts) ProcessorCores() (winsys.CoreCounts, error) {
	return winsys.CoreCounts{}, winsys.ErrUnsupported
}

func (lateFacts) Memory() (winsys.MemoryStatus, error) {
	return winsys.MemoryStatus{PhysicalTotalBytes: uint64(31222) << 20}, nil
}

func (lateFacts) PageFileSettings() ([]winsys.PageFileSetting, error) {
	return nil, winsys.ErrUnsupported
}

func (lateFacts) ExistingPageFiles() ([]string, error) {
	return nil, winsys.ErrUnsupported
}

func (lateFacts) DiskFreeSpace(string) (winsys.DiskSpace, error) {
	return winsys.DiskSpace{}, winsys.ErrUnsupported
}

// TestALateToolDoesNotChangeTheVerdict reads the profile of the machine once
// with an answer and once late. The fit of a model gives the same verdict on
// both profiles, because the late profile keeps the GPU and its memory (D1560).
func TestALateToolDoesNotChangeTheVerdict(t *testing.T) {
	tool := &lateTool{}
	var fresh, late machine.Profile
	// The limit of the tool is 5 seconds. The bubble of synctest moves the
	// clock on when every goroutine waits, so the late read ends at once.
	synctest.Test(t, func(t *testing.T) {
		reader := machine.New(machine.Deps{
			Facts:  lateFacts{},
			Tool:   tool,
			GOOS:   "windows",
			GOARCH: "arm64",
		})
		var err error
		fresh, err = reader.Read(t.Context())
		if err != nil {
			t.Fatalf("the first read: %v", err)
		}
		tool.late = true
		late, err = reader.Read(t.Context())
		if err != nil {
			t.Fatalf("the late read: %v", err)
		}
		if late.GPU == nil || late.DevicesReadAt == nil {
			t.Fatalf("the late read has GPU %+v and DevicesReadAt %v, want the kept GPU", late.GPU, late.DevicesReadAt)
		}
	})

	// The library model has the facts of the Basalt pack case of the catalog
	// tests, and the machine has the 96 GB split of those tests.
	_, library := basaltPackPair("demo-mistral-5-nano", "MXFP4", 59214119810, 1048576,
		fit.Geometry{Layers: 72, KVLayers: 72, KVHeads: 1, KeyDim: 256, ValueDim: 192})
	kept := fresh
	h, samples := fitHarness(t, []engine.ID{engine.Basalt}, []ModelEntry{library}, keptCopy(t, engine.Basalt),
		func(d *Deps) {
			d.MachineKept = func() (machine.Profile, bool) { return kept, true }
		})
	*samples = append(*samples, splitSample(h.clock.Now(), 96, 31222, 12, 129536))

	first, err := h.m.Fit(t.Context(), library.Ref.ID, nil)
	if err != nil {
		t.Fatalf("Fit with the first read: %v", err)
	}
	kept = late
	second, err := h.m.Fit(t.Context(), library.Ref.ID, nil)
	if err != nil {
		t.Fatalf("Fit with the late read: %v", err)
	}
	if first.Verdict == nil || second.Verdict == nil {
		t.Fatalf("a verdict is nil: first %+v, second %+v", first.Verdict, second.Verdict)
	}
	if !reflect.DeepEqual(first.Verdict, second.Verdict) {
		t.Errorf("the verdict of the late read = %+v, want the verdict of the first read %+v", second.Verdict, first.Verdict)
	}
}
