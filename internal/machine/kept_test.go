package machine

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

// keptReader returns a Reader of the invented RTX Spark with a short limit for
// the tool, so a late read ends in 40 milliseconds. The clock is the time that
// the test moves through the returned pointer.
func keptReader(facts Facts, tool Tool, folders Folders) (*Reader, *time.Time) {
	now := readTime
	reader := New(Deps{
		Facts:   facts,
		Tool:    tool,
		Folders: func() Folders { return folders },
		Now:     func() time.Time { return now },
		GOOS:    "windows",
	})
	reader.toolTimeout = 40 * time.Millisecond
	return reader, &now
}

// twoGPUListing has two GPUs with memory and one NPU. The first GPU has the
// larger share, so it is the GPU of the profile.
const twoGPUListing = "0, 49152, 621.12, Example GPU One\r\n" +
	"1, 16384, 621.12, Example GPU Two\r\n" +
	"2, [N/A], 621.12, NVIDIA NPU\r\n"

// A late read after a good read keeps the devices of the good read, with the
// time of that read, and it reads the other parts again.
func TestALateToolKeepsTheDevices(t *testing.T) {
	tool := &fakeTool{output: referenceListing}
	reader, now := keptReader(sparkFacts(), tool, sparkFolders())
	first := mustRead(t, reader)

	*now = readTime.Add(time.Minute)
	tool.waits = true
	second := mustRead(t, reader)
	checkProfile(t, second)

	if !reflect.DeepEqual(second.GPU, first.GPU) {
		t.Errorf("GPU of the late read = %+v, want %+v", second.GPU, first.GPU)
	}
	if !reflect.DeepEqual(second.NPU, first.NPU) {
		t.Errorf("NPU of the late read = %+v, want %+v", second.NPU, first.NPU)
	}
	if !reflect.DeepEqual(second.OtherGPUs, first.OtherGPUs) {
		t.Errorf("OtherGPUs of the late read = %+v, want %+v", second.OtherGPUs, first.OtherGPUs)
	}
	if second.MemoryKind != first.MemoryKind {
		t.Errorf("MemoryKind of the late read = %q, want %q", second.MemoryKind, first.MemoryKind)
	}
	if !reflect.DeepEqual(second.Verdict, first.Verdict) {
		t.Errorf("Verdict of the late read = %+v, want %+v", second.Verdict, first.Verdict)
	}
	if second.GPUAbsent != nil || second.NPUAbsent != nil {
		t.Errorf("the late read has a reason for a missing device: GPU %+v, NPU %+v", second.GPUAbsent, second.NPUAbsent)
	}
	if second.DevicesReadAt == nil || !second.DevicesReadAt.Equal(readTime) {
		t.Errorf("DevicesReadAt = %v, want the time of the first read %v", second.DevicesReadAt, readTime)
	}
	if want := readTime.Add(time.Minute); !second.ReadAt.Equal(want) {
		t.Errorf("ReadAt of the late read = %v, want %v", second.ReadAt, want)
	}
}

// A late read with no earlier answer says unknown: a daemon that starts with
// a tool that hangs has no devices to keep.
func TestTheFirstLateReadIsUnknown(t *testing.T) {
	reader, _ := keptReader(sparkFacts(), &fakeTool{waits: true}, sparkFolders())
	profile := mustRead(t, reader)
	checkProfile(t, profile)

	if profile.GPU != nil {
		t.Errorf("GPU = %+v, want none", profile.GPU)
	}
	if profile.GPUAbsent == nil || profile.GPUAbsent.Code != AbsentTimedOut {
		t.Errorf("GPUAbsent = %+v, want the code %s", profile.GPUAbsent, AbsentTimedOut)
	}
	if profile.Verdict.Kind != VerdictUnknown {
		t.Errorf("Verdict = %q, want %q", profile.Verdict.Kind, VerdictUnknown)
	}
	if profile.DevicesReadAt != nil {
		t.Errorf("DevicesReadAt = %v, want none", profile.DevicesReadAt)
	}
}

// An answer with a GPU replaces the kept devices, so a new driver shows.
func TestAnAnswerReplacesTheKeptDevices(t *testing.T) {
	tool := &fakeTool{output: referenceListing}
	reader, now := keptReader(sparkFacts(), tool, sparkFolders())
	mustRead(t, reader)

	*now = readTime.Add(time.Minute)
	tool.waits = true
	mustRead(t, reader)

	*now = readTime.Add(2 * time.Minute)
	tool.waits = false
	tool.output = "0, 98304, 700.02, NVIDIA RTX Spark N1X (6144-core Blackwell RTX GPU)\r\n" + referenceNPULine + "\r\n"
	answer := mustRead(t, reader)
	checkProfile(t, answer)

	if answer.GPU == nil || answer.GPU.DriverVersion != "700.02" {
		t.Errorf("GPU = %+v, want the driver 700.02 of the answer", answer.GPU)
	}
	if answer.DevicesReadAt != nil {
		t.Errorf("DevicesReadAt = %v, want none for an answer", answer.DevicesReadAt)
	}
}

// Every result that is not a late read drops the kept devices, and the next
// late read shows that the devices are missing. The results are the ones that
// give no GPU, and the read shows its own reason.
func TestAnAnswerWithoutAGPUDropsTheKeptDevices(t *testing.T) {
	cases := []struct {
		name   string
		answer *fakeTool
		code   AbsentCode
	}{
		{"the tool is missing", &fakeTool{err: ErrToolMissing}, AbsentToolMissing},
		{"the tool ends with an error", &fakeTool{err: &ToolExitError{Code: 255, Line: "Example failure"}}, AbsentToolFailed},
		{"other output", &fakeTool{output: "Example text\n"}, AbsentBadOutput},
		{"a list with only an NPU", &fakeTool{output: referenceNPULine + "\n"}, AbsentNotFound},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			tool := &fakeTool{output: referenceListing}
			reader, now := keptReader(sparkFacts(), tool, sparkFolders())
			mustRead(t, reader)

			*now = readTime.Add(time.Minute)
			tool.output, tool.err = tt.answer.output, tt.answer.err
			answer := mustRead(t, reader)
			checkProfile(t, answer)
			if answer.GPUAbsent == nil || answer.GPUAbsent.Code != tt.code {
				t.Fatalf("GPUAbsent = %+v, want the code %s", answer.GPUAbsent, tt.code)
			}

			*now = readTime.Add(2 * time.Minute)
			tool.output, tool.err, tool.waits = "", nil, true
			late := mustRead(t, reader)
			checkProfile(t, late)
			if late.GPU != nil || late.DevicesReadAt != nil {
				t.Errorf("late read after the answer: GPU %+v, DevicesReadAt %v, want no GPU and no time", late.GPU, late.DevicesReadAt)
			}
			if late.GPUAbsent == nil || late.GPUAbsent.Code != AbsentTimedOut {
				t.Errorf("late read GPUAbsent = %+v, want the code %s", late.GPUAbsent, AbsentTimedOut)
			}
		})
	}
}

// The disk space and the memory of a late read are read again. Only the
// devices come from the kept list.
func TestTheLiveFactsOfALateReadAreNew(t *testing.T) {
	facts := sparkFacts()
	folders := Folders{Home: homeFolder}
	tool := &fakeTool{output: referenceListing}
	reader, now := keptReader(facts, tool, folders)
	mustRead(t, reader)

	facts.memory.PhysicalTotalBytes = uint64(15 * gib)
	facts.disks[homeFolder] = winsys.DiskSpace{FreeBytes: uint64(1 * gib), TotalBytes: uint64(900 * gib)}
	*now = readTime.Add(time.Minute)
	tool.waits = true
	late := mustRead(t, reader)
	checkProfile(t, late)

	if late.Memory == nil || late.Memory.VisibleBytes != 15*gib {
		t.Errorf("Memory of the late read = %+v, want the new size of 15 GiB", late.Memory)
	}
	if len(late.Disks) != 1 || late.Disks[0].FreeBytes != 1*gib {
		t.Errorf("Disks of the late read = %+v, want one disk with the new free space", late.Disks)
	}
	if late.GPU == nil || late.GPU.DriverVersion != "621.12" {
		t.Errorf("GPU of the late read = %+v, want the kept GPU", late.GPU)
	}
}

// A caller that leaves while the tool runs does not reach the keeper, so the
// devices of the last answer stay.
func TestACallerThatLeavesKeepsTheDevices(t *testing.T) {
	tool := &fakeTool{output: referenceListing}
	reader, now := keptReader(sparkFacts(), tool, sparkFolders())
	first := mustRead(t, reader)

	ctx, cancel := context.WithCancel(context.Background())
	reader.deps.Tool = &leavingTool{cancel: cancel}
	*now = readTime.Add(time.Minute)
	_, err := reader.Read(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Read of a caller that left: error = %v, want context.Canceled", err)
	}

	reader.deps.Tool = tool
	*now = readTime.Add(2 * time.Minute)
	tool.waits = true
	late := mustRead(t, reader)
	if !reflect.DeepEqual(late.GPU, first.GPU) {
		t.Errorf("GPU after the caller left = %+v, want %+v", late.GPU, first.GPU)
	}
	if late.DevicesReadAt == nil || !late.DevicesReadAt.Equal(readTime) {
		t.Errorf("DevicesReadAt after the caller left = %v, want the time of the first read", late.DevicesReadAt)
	}
}

// leavingTool ends the context of its caller and returns the error of that
// context, as a caller that leaves during the query does.
type leavingTool struct {
	cancel context.CancelFunc
}

func (l *leavingTool) Query(ctx context.Context) ([]byte, error) {
	l.cancel()
	return nil, ctx.Err()
}

// Two profiles share no device: a change of one late profile does not reach
// the next one.
func TestTwoProfilesShareNoDevice(t *testing.T) {
	tool := &fakeTool{output: twoGPUListing}
	reader, now := keptReader(sparkFacts(), tool, sparkFolders())
	first := mustRead(t, reader)
	// The values are copied before the profiles change: a shared pointer
	// would change the copy too.
	wantGPU, wantNPU := *first.GPU, *first.NPU
	wantOther := slices.Clone(first.OtherGPUs)

	*now = readTime.Add(time.Minute)
	tool.waits = true
	changed := mustRead(t, reader)
	changed.GPU.Name = "Changed GPU"
	changed.OtherGPUs[0].Name = "Changed GPU"
	changed.NPU.Name = "Changed NPU"

	*now = readTime.Add(2 * time.Minute)
	next := mustRead(t, reader)
	if next.GPU == nil || *next.GPU != wantGPU {
		t.Errorf("the GPU of the next late profile = %+v, want %+v", next.GPU, wantGPU)
	}
	if !reflect.DeepEqual(next.OtherGPUs, wantOther) {
		t.Errorf("the other GPUs of the next late profile = %+v, want %+v", next.OtherGPUs, wantOther)
	}
	if next.NPU == nil || *next.NPU != wantNPU {
		t.Errorf("the NPU of the next late profile = %+v, want %+v", next.NPU, wantNPU)
	}
}

// An older read never replaces the answer of a newer one, and it still gives
// its own answer.
func TestAnOlderReadDoesNotReplaceANewerAnswer(t *testing.T) {
	reader, _ := keptReader(sparkFacts(), &fakeTool{}, sparkFolders())
	newer := listing{gpus: []GPU{{Index: 0, Name: "Newer GPU", DriverVersion: "700.02", MemoryShareBytes: 96 * gib}}}
	older := listing{gpus: []GPU{{Index: 0, Name: "Older GPU", DriverVersion: "621.12", MemoryShareBytes: 96 * gib}}}

	newerAt := readTime.Add(time.Minute)
	reader.devices.settle(newerAt, newer, nil)
	got, noList, when := reader.devices.settle(readTime, older, nil)
	if noList != nil || when != nil || !reflect.DeepEqual(got, older) {
		t.Errorf("the older answer = %+v, %v, %v; want its own list with no time", got, noList, when)
	}

	timedOut := &Absent{Code: AbsentTimedOut, Message: "Example timeout."}
	kept, noList, when := reader.devices.settle(readTime.Add(2*time.Minute), listing{}, timedOut)
	if noList != nil || when == nil || !when.Equal(newerAt) {
		t.Fatalf("a late read after the answers = %v, %v; want the kept list with the time of the newer answer", noList, when)
	}
	if !reflect.DeepEqual(kept, newer) {
		t.Errorf("kept list = %+v, want the newer answer %+v", kept, newer)
	}
}
