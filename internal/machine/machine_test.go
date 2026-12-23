package machine

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

// referenceProfile is the profile that Read gives for the invented RTX
// Spark with the output of the reference machine, without the reason of the
// verdict.
func referenceProfile() Profile {
	return Profile{
		OS:           OSWindows,
		Architecture: ArchARM64,
		MemoryKind:   MemoryUnified,
		Device:       &Device{Maker: "ASUS", Model: "ProArt P16 H7607BA", FirmwareVersion: "100.0"},
		Processor: &Processor{
			Name:              "Example Arm Processor (12 cores)",
			Cores:             12,
			LogicalProcessors: 12,
			CoreClasses:       []CoreClass{{EfficiencyClass: 1, Cores: 8}, {EfficiencyClass: 0, Cores: 4}},
		},
		Windows:      &Windows{Version: "10.0", Build: 27777, Edition: "Professional", Architecture: ArchARM64},
		GPU:          ptr(referenceGPU()),
		OtherGPUs:    []GPU{},
		NPU:          ptr(referenceNPU()),
		OtherDevices: []ListedDevice{},
		Memory:       &Memory{VisibleBytes: 31*gib + 300*mib},
		PageFiles: &PageFiles{
			Settings: []PageFileSetting{
				{Path: `K:\pagefile.sys`, Size: &PageFileSize{InitialBytes: 4 * gib, MaximumBytes: 100 * gib}},
				{Path: `?:\pagefile.sys`, AnyDrive: true, SystemManaged: true},
			},
			Existing: []string{`\??\K:\pagefile.sys`},
		},
		Disks: []Disk{
			{Name: "K:", FreeBytes: 100 * gib, TotalBytes: 900 * gib, Folders: []DiskFolder{
				{Role: FolderHome, Path: homeFolder},
			}},
			{Name: "M:", FreeBytes: 1500 * gib, TotalBytes: 1800 * gib, Folders: []DiskFolder{
				{Role: FolderModels, Path: modelsFolder},
				{Role: FolderExtraModels, Path: extraFolder},
			}},
			{Name: `\\example-server\models`, FreeBytes: 7000 * gib, TotalBytes: 8000 * gib, Folders: []DiskFolder{
				{Role: FolderExtraModels, Path: shareFolder},
			}},
		},
		FoldersWithoutDisk: []FolderWithoutDisk{},
		Verdict:            Verdict{Kind: VerdictSpark},
		ReadAt:             readTime,
	}
}

func TestReadTheReferenceMachine(t *testing.T) {
	tool := &fakeTool{output: referenceListing}
	got := mustRead(t, newTestReader(sparkFacts(), tool, sparkFolders()))
	checkProfile(t, got)

	if got.Verdict.Reason == "" {
		t.Error("the verdict has no reason")
	}
	got.Verdict.Reason = ""
	if want := referenceProfile(); !reflect.DeepEqual(got, want) {
		t.Errorf("Read:\n got %s\nwant %s", toJSON(t, got), toJSON(t, want))
	}
	if queries := tool.queries.Load(); queries != 1 {
		t.Errorf("Read asked the tool %d times, want 1", queries)
	}
}

// A machine without an NVIDIA GPU gets a profile and a verdict, not an
// error. A system that is not Windows has no part at all, and still gets
// both.
func TestReadOnASystemThatIsNotWindows(t *testing.T) {
	got := mustRead(t, newTestReader(otherSystemFacts(), &fakeTool{err: ErrToolMissing}, sparkFolders()))
	checkProfile(t, got)

	parts := map[string]*Absent{
		"device":     got.DeviceAbsent,
		"processor":  got.ProcessorAbsent,
		"windows":    got.WindowsAbsent,
		"memory":     got.MemoryAbsent,
		"page files": got.PageFilesAbsent,
	}
	for part, absent := range parts {
		if absent == nil || absent.Code != AbsentNotSupported {
			t.Errorf("the reason for %s = %+v, want the code %q", part, absent, AbsentNotSupported)
		}
	}
	for part, absent := range map[string]*Absent{"GPU": got.GPUAbsent, "NPU": got.NPUAbsent} {
		if absent == nil || absent.Code != AbsentToolMissing {
			t.Errorf("the reason for the %s = %+v, want the code %q", part, absent, AbsentToolMissing)
		}
	}
	if len(got.Disks) != 0 || len(got.FoldersWithoutDisk) != 4 {
		t.Errorf("%d disks and %d folders without a disk, want 0 and 4", len(got.Disks), len(got.FoldersWithoutDisk))
	}
	for _, folder := range got.FoldersWithoutDisk {
		if folder.Absent.Code != AbsentNotSupported {
			t.Errorf("the reason for the folder %s has the code %q, want %q", folder.Path, folder.Absent.Code, AbsentNotSupported)
		}
	}
	if got.Verdict.Kind != VerdictNotSpark || !strings.Contains(got.Verdict.Reason, "not Windows") {
		t.Errorf("Verdict = %+v, want %q because the system is not Windows", got.Verdict, VerdictNotSpark)
	}
	if !got.ReadAt.Equal(readTime) {
		t.Errorf("ReadAt = %v, want %v", got.ReadAt, readTime)
	}
}

func TestReadOnWindowsWithoutAnNVIDIADriver(t *testing.T) {
	facts := sparkFacts()
	facts.architecture = winsys.ArchitectureAMD64
	facts.device = winsys.DeviceInfo{Maker: "Example Maker", Model: "Example Tower 1"}
	got := mustRead(t, newTestReader(facts, &fakeTool{err: ErrToolMissing}, sparkFolders()))
	checkProfile(t, got)

	if got.GPU != nil || got.GPUAbsent.Code != AbsentToolMissing {
		t.Errorf("GPU = %+v with the reason %+v, want no GPU with the code %q", got.GPU, got.GPUAbsent, AbsentToolMissing)
	}
	if got.Verdict.Kind != VerdictNotSpark {
		t.Errorf("Verdict.Kind = %q, want %q", got.Verdict.Kind, VerdictNotSpark)
	}
	// Every part that does not come from the tool is there.
	if got.Device == nil || got.Processor == nil || got.Windows == nil || got.Memory == nil || got.PageFiles == nil || len(got.Disks) != 3 {
		t.Errorf("a part that Windows gives is missing: %s", toJSON(t, got))
	}
	if got.Windows != nil && got.Windows.Architecture != ArchAMD64 {
		t.Errorf("Windows.Architecture = %q, want %q", got.Windows.Architecture, ArchAMD64)
	}
}

// A read that fails takes one part out of the profile, with the reason. It
// never fails Read, and it takes no other part with it.
func TestReadWithAFailingRead(t *testing.T) {
	refused := systemError("Example refusal of the system.")
	// part names the part that the failure takes out of the profile.
	tests := []struct {
		name     string
		change   func(*fakeFacts)
		part     string
		wantCode AbsentCode
		wantText string
	}{
		{"the device", func(f *fakeFacts) { f.deviceErr = fmt.Errorf("read device: %w", refused) },
			"Device", AbsentReadFailed, "the maker and the model of the device: Example refusal of the system."},
		{"a device without any text", func(f *fakeFacts) { f.device = winsys.DeviceInfo{Maker: " ", Model: "", FirmwareVersion: "\t"} },
			"Device", AbsentNotFound, "no maker, no model and no firmware version"},
		{"the name of the processor", func(f *fakeFacts) { f.processorErr = refused },
			"Processor", AbsentReadFailed, "the name of the processor: Example refusal"},
		{"the processor cores", func(f *fakeFacts) { f.coresErr = refused },
			"Processor", AbsentReadFailed, "the processor cores: Example refusal"},
		{"a count of no cores", func(f *fakeFacts) { f.cores = winsys.CoreCounts{} },
			"Processor", AbsentReadFailed, "a count of 0 cores"},
		{"fewer logical processors than cores", func(f *fakeFacts) { f.cores.LogicalProcessors = 11 },
			"Processor", AbsentReadFailed, "12 cores and 11 logical processors"},
		{"classes that do not add up to the cores", func(f *fakeFacts) { f.cores.Classes = f.cores.Classes[:1] },
			"Processor", AbsentReadFailed, "12 cores, and its efficiency classes hold 4"},
		{"a class without a core", func(f *fakeFacts) {
			f.cores.Classes = []winsys.CoreClass{{EfficiencyClass: 0, Cores: 12}, {EfficiencyClass: 1, Cores: 0}}
		}, "Processor", AbsentReadFailed, "0 cores for the efficiency class 1"},
		{"the version of Windows", func(f *fakeFacts) { f.versionErr = refused },
			"Windows", AbsentReadFailed, "the version of Windows: Example refusal"},
		{"the architecture", func(f *fakeFacts) { f.architectureErr = refused },
			"Windows", AbsentReadFailed, "the processor architecture of Windows: Example refusal"},
		{"the memory", func(f *fakeFacts) { f.memoryErr = refused },
			"Memory", AbsentReadFailed, "the memory that Windows sees: Example refusal"},
		{"a memory size of zero", func(f *fakeFacts) { f.memory.PhysicalTotalBytes = 0 },
			"Memory", AbsentReadFailed, "a size of 0 bytes"},
		{"a memory size that does not fit", func(f *fakeFacts) { f.memory.PhysicalTotalBytes = 1 << 63 },
			"Memory", AbsentReadFailed, "a size of 9223372036854775808 bytes"},
		{"the page file settings", func(f *fakeFacts) { f.pageSettingsErr = refused },
			"PageFiles", AbsentReadFailed, "the page file settings: Example refusal"},
		{"the page files that exist", func(f *fakeFacts) { f.pageFilesErr = refused },
			"PageFiles", AbsentReadFailed, "the list of the page files: Example refusal"},
		{"a page file size that does not fit", func(f *fakeFacts) { f.pageSettings[0].MaximumBytes = 1 << 63 },
			"PageFiles", AbsentReadFailed, "a page file has the sizes"},
	}
	parts := []string{"Device", "Processor", "Windows", "GPU", "NPU", "Memory", "PageFiles"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			facts := sparkFacts()
			tt.change(facts)
			got := mustRead(t, newTestReader(facts, &fakeTool{output: referenceListing}, sparkFolders()))
			checkProfile(t, got)

			value := reflect.ValueOf(got)
			for _, part := range parts {
				present := !value.FieldByName(part).IsNil()
				if present == (part == tt.part) {
					t.Errorf("the part %s: present = %t", part, present)
				}
			}
			absent, _ := value.FieldByName(tt.part + "Absent").Interface().(*Absent)
			if absent == nil {
				t.Fatalf("the profile has no reason for %s", tt.part)
			}
			if absent.Code != tt.wantCode {
				t.Errorf("Code = %q, want %q", absent.Code, tt.wantCode)
			}
			if !strings.Contains(absent.Message, tt.wantText) {
				t.Errorf("Message = %q, want it to hold %q", absent.Message, tt.wantText)
			}
			if len(got.Disks) != 3 {
				t.Errorf("%d disks, want 3", len(got.Disks))
			}
		})
	}
}

// A page file setting, a list of page files and a device can be empty or
// partly empty, and are values then.
func TestReadKeepsEmptyValuesThatAreRight(t *testing.T) {
	facts := sparkFacts()
	facts.device = winsys.DeviceInfo{Model: "  Example Board 7  "}
	facts.processorName = ""
	facts.version.Edition = ""
	facts.pageSettings = nil
	facts.pageFiles = nil
	got := mustRead(t, newTestReader(facts, &fakeTool{output: referenceListing}, Folders{}))
	checkProfile(t, got)

	if got.Device == nil || *got.Device != (Device{Model: "Example Board 7"}) {
		t.Errorf("Device = %+v, want only the model, without the spaces", got.Device)
	}
	if got.Processor == nil || got.Processor.Name != "" || got.Processor.Cores != 12 {
		t.Errorf("Processor = %+v, want 12 cores without a name", got.Processor)
	}
	if got.Windows == nil || got.Windows.Edition != "" {
		t.Errorf("Windows = %+v, want no edition", got.Windows)
	}
	if got.PageFiles == nil || len(got.PageFiles.Settings) != 0 || len(got.PageFiles.Existing) != 0 {
		t.Errorf("PageFiles = %+v, want a part with two empty lists", got.PageFiles)
	}
	if len(got.Disks) != 0 || len(got.FoldersWithoutDisk) != 0 {
		t.Errorf("%d disks and %d folders without a disk, want none", len(got.Disks), len(got.FoldersWithoutDisk))
	}
}

func TestReadNamesTheArchitecture(t *testing.T) {
	tests := map[winsys.Architecture]string{
		winsys.ArchitectureARM64: "arm64",
		winsys.ArchitectureAMD64: "amd64",
		winsys.ArchitectureX86:   "386",
		0x01C4:                   "0x01c4",
		0x0200:                   "0x0200",
	}
	for architecture, want := range tests {
		facts := sparkFacts()
		facts.architecture = architecture
		got := mustRead(t, newTestReader(facts, &fakeTool{output: referenceListing}, Folders{}))
		if got.Windows == nil || got.Windows.Architecture != want {
			t.Errorf("architecture %#04x: Windows = %+v, want the architecture %q", uint16(architecture), got.Windows, want)
		}
	}
}

// Each thing that the tool can do wrong takes the GPU and the NPU out of
// the profile, with a reason of its own. It fails nothing else.
func TestReadWithAToolThatGivesNoList(t *testing.T) {
	tests := []struct {
		name     string
		tool     *fakeTool
		wantCode AbsentCode
		wantText string
	}{
		{"the tool is missing", &fakeTool{err: ErrToolMissing}, AbsentToolMissing, "did not find"},
		{"the tool ends with an error", &fakeTool{err: &ToolExitError{Code: 255, Line: "Example failure of the tool"}},
			AbsentToolFailed, "exit code 255"},
		{"the tool does not start", &fakeTool{err: errors.New("example: no such program")}, AbsentToolFailed, "could not run"},
		{"the tool writes too much", &fakeTool{err: ErrToolOutput}, AbsentBadOutput, "far more"},
		{"the tool prints other text", &fakeTool{output: "Example text that is not a list\r\n"}, AbsentBadOutput, "line 1 of its output has 1 of the 4 fields"},
		{"the tool prints a header line", &fakeTool{output: "index, memory.total [MiB], driver_version, name\r\n" + referenceListing},
			AbsentBadOutput, `line 1 of its output starts with "index"`},
		{"the tool prints a size that is not a number", &fakeTool{output: "0, much, 621.12, Example GPU\r\n"},
			AbsentBadOutput, `the memory size "much"`},
		{"the tool prints a size that does not fit", &fakeTool{output: "0, 99999999999999999999, 621.12, Example GPU\r\n"},
			AbsentBadOutput, "more than Spork can count"},
		{"the tool prints a line with too few fields", &fakeTool{output: referenceGPULine + "\r\n1, [N/A]\r\n"},
			AbsentBadOutput, "line 2 of its output has 2 of the 4 fields"},
		{"the tool hangs", &fakeTool{waits: true}, AbsentTimedOut, "did not end within"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := newTestReader(sparkFacts(), tt.tool, sparkFolders())
			reader.toolTimeout = 40 * time.Millisecond
			got := mustRead(t, reader)
			checkProfile(t, got)

			for part, absent := range map[string]*Absent{"GPU": got.GPUAbsent, "NPU": got.NPUAbsent} {
				if absent == nil {
					t.Fatalf("the profile has no reason for the %s", part)
				}
				if absent.Code != tt.wantCode {
					t.Errorf("the reason for the %s has the code %q, want %q", part, absent.Code, tt.wantCode)
				}
				if !strings.Contains(absent.Message, tt.wantText) {
					t.Errorf("the reason for the %s = %q, want it to hold %q", part, absent.Message, tt.wantText)
				}
			}
			if got.GPUAbsent == got.NPUAbsent {
				t.Error("the GPU and the NPU share one reason value")
			}
			if got.Device == nil || got.Processor == nil || got.Windows == nil || got.Memory == nil || got.PageFiles == nil || len(got.Disks) != 3 {
				t.Errorf("a part that Windows gives is missing: %s", toJSON(t, got))
			}
			// Spork could not find out, so the verdict is not "no".
			if got.Verdict.Kind != VerdictUnknown {
				t.Errorf("Verdict.Kind = %q, want %q", got.Verdict.Kind, VerdictUnknown)
			}
		})
	}
}

// The tool answered, and its list has no GPU, no NPU, or more than one of
// them.
func TestReadWithOtherLists(t *testing.T) {
	const (
		gpuOne = "0, 16384, 700.01, Example GPU One"
		gpuTwo = "1, 24576, 700.01, Example GPU Two"
	)
	tests := []struct {
		name          string
		output        string
		wantGPU       *GPU
		wantGPUCode   AbsentCode
		wantGPUText   string
		wantOtherGPUs int
		wantNPU       bool
		wantOthers    int
		wantVerdict   VerdictKind
	}{
		{name: "no line", output: "",
			wantGPUCode: AbsentNotFound, wantGPUText: "lists no device.", wantVerdict: VerdictNotSpark},
		{name: "only the NPU", output: referenceNPULine + "\r\n",
			wantGPUCode: AbsentNotFound, wantGPUText: "no device that reports a memory size", wantNPU: true, wantVerdict: VerdictNotSpark},
		{name: "only a device that is nothing to Spork", output: "0, [N/A], 700.01, Example Capture Device\r\n",
			wantGPUCode: AbsentNotFound, wantGPUText: "no device that reports a memory size", wantOthers: 1, wantVerdict: VerdictNotSpark},
		{name: "only the GPU", output: referenceGPULine + "\r\n",
			wantGPU: ptr(referenceGPU()), wantVerdict: VerdictSpark},
		{name: "the NPU first", output: referenceNPULine + "\r\n" + referenceGPULine + "\r\n",
			wantGPU: ptr(referenceGPU()), wantNPU: true, wantVerdict: VerdictSpark},
		{name: "two GPUs, the larger one last", output: gpuOne + "\n" + gpuTwo + "\n",
			wantGPU:       &GPU{Index: 1, Name: "Example GPU Two", DriverVersion: "700.01", MemoryShareBytes: 24 * gib},
			wantOtherGPUs: 1, wantVerdict: VerdictSpark},
		{name: "two GPUs, the larger one first", output: gpuTwo + "\n" + gpuOne + "\n" + "2, [N/A], 700.01, Example NPU\n" + "7, [N/A], 700.01, Example Capture Device\n",
			wantGPU:       &GPU{Index: 1, Name: "Example GPU Two", DriverVersion: "700.01", MemoryShareBytes: 24 * gib},
			wantOtherGPUs: 1, wantNPU: true, wantOthers: 1, wantVerdict: VerdictSpark},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mustRead(t, newTestReader(sparkFacts(), &fakeTool{output: tt.output}, sparkFolders()))
			checkProfile(t, got)

			if !reflect.DeepEqual(got.GPU, tt.wantGPU) {
				t.Errorf("GPU = %+v, want %+v", got.GPU, tt.wantGPU)
			}
			if tt.wantGPU == nil {
				if got.GPUAbsent == nil || got.GPUAbsent.Code != tt.wantGPUCode || !strings.Contains(got.GPUAbsent.Message, tt.wantGPUText) {
					t.Errorf("GPUAbsent = %+v, want the code %q and the text %q", got.GPUAbsent, tt.wantGPUCode, tt.wantGPUText)
				}
			}
			if len(got.OtherGPUs) != tt.wantOtherGPUs {
				t.Errorf("OtherGPUs = %+v, want %d", got.OtherGPUs, tt.wantOtherGPUs)
			}
			if (got.NPU != nil) != tt.wantNPU {
				t.Errorf("NPU = %+v, want an NPU: %t", got.NPU, tt.wantNPU)
			}
			if !tt.wantNPU && (got.NPUAbsent == nil || got.NPUAbsent.Code != AbsentNotFound) {
				t.Errorf("NPUAbsent = %+v, want the code %q", got.NPUAbsent, AbsentNotFound)
			}
			if len(got.OtherDevices) != tt.wantOthers {
				t.Errorf("OtherDevices = %+v, want %d", got.OtherDevices, tt.wantOthers)
			}
			if got.Verdict.Kind != tt.wantVerdict {
				t.Errorf("Verdict = %+v, want the kind %q", got.Verdict, tt.wantVerdict)
			}
		})
	}
}

// With two GPUs the profile holds both. It adds nothing up, and the verdict
// names the GPU that Spork uses.
func TestReadWithTwoGPUs(t *testing.T) {
	output := "0, 16384, 700.01, Example GPU One\n1, 24576, 700.01, Example GPU Two\n"
	got := mustRead(t, newTestReader(sparkFacts(), &fakeTool{output: output}, sparkFolders()))
	checkProfile(t, got)

	if got.GPU == nil || got.GPU.MemoryShareBytes != 24*gib {
		t.Fatalf("GPU = %+v, want the GPU with a share of %d bytes", got.GPU, 24*gib)
	}
	if len(got.OtherGPUs) != 1 || got.OtherGPUs[0].MemoryShareBytes != 16*gib {
		t.Errorf("OtherGPUs = %+v, want the GPU with a share of %d bytes", got.OtherGPUs, 16*gib)
	}
	for _, want := range []string{"lists 2 GPUs", "Example GPU Two", "device number 1"} {
		if !strings.Contains(got.Verdict.Reason, want) {
			t.Errorf("Verdict.Reason = %q, want it to hold %q", got.Verdict.Reason, want)
		}
	}
	if strings.Contains(got.Verdict.Reason, "Example GPU One") {
		t.Errorf("Verdict.Reason = %q, and it names the GPU that Spork does not use", got.Verdict.Reason)
	}
}

func TestReadFailsWhenItsContextHasEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tool := &fakeTool{output: referenceListing}
	profile, err := newTestReader(sparkFacts(), tool, sparkFolders()).Read(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Read: error = %v, want context.Canceled", err)
	}
	if !reflect.DeepEqual(profile, Profile{}) {
		t.Errorf("Read returned a profile with its error: %s", toJSON(t, profile))
	}
	if queries := tool.queries.Load(); queries != 0 {
		t.Errorf("Read asked the tool %d times after the end of its context", queries)
	}
}

// The end of the context of Read is not a failure of the tool: Read reports
// the end, and no profile that blames the tool.
func TestReadFailsWhenItsContextEndsWhileTheToolRuns(t *testing.T) {
	tests := map[string]struct {
		context func() (context.Context, context.CancelFunc)
		want    error
	}{
		"a cancel": {
			context: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				time.AfterFunc(20*time.Millisecond, cancel)
				return ctx, cancel
			},
			want: context.Canceled,
		},
		"a deadline": {
			context: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 20*time.Millisecond)
			},
			want: context.DeadlineExceeded,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := tt.context()
			defer cancel()
			// The time limit of the tool stays at ToolTimeout, far away.
			profile, err := newTestReader(sparkFacts(), &fakeTool{waits: true}, sparkFolders()).Read(ctx)
			if !errors.Is(err, tt.want) {
				t.Errorf("Read: error = %v, want %v", err, tt.want)
			}
			if !reflect.DeepEqual(profile, Profile{}) {
				t.Errorf("Read returned a profile with its error: %s", toJSON(t, profile))
			}
		})
	}
}

func TestReadFailsWhenItsContextEndsWhileADiskIsRead(t *testing.T) {
	facts := sparkFacts()
	hold := make(chan struct{})
	defer close(hold)
	facts.diskHold = map[string]chan struct{}{shareFolder: hold}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(20*time.Millisecond, cancel)
	// The time limit of the disks stays at DiskTimeout, far away.
	started := time.Now()
	_, err := newTestReader(facts, &fakeTool{output: referenceListing}, sparkFolders()).Read(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Read: error = %v, want context.Canceled", err)
	}
	if took := time.Since(started); took >= DiskTimeout {
		t.Errorf("Read took %v, and it must return when its context ends", took)
	}
}

// Read keeps no copy: the second read asks everything again.
func TestReadDoesNotCache(t *testing.T) {
	facts := sparkFacts()
	tool := &fakeTool{output: referenceListing}
	folders := sparkFolders()
	now := readTime
	reader := New(Deps{
		Facts:   facts,
		Tool:    tool,
		Folders: func() Folders { return folders },
		Now:     func() time.Time { return now },
		GOOS:    "windows",
	})
	first := mustRead(t, reader)

	facts.memory.PhysicalTotalBytes = uint64(15 * gib)
	facts.disks[homeFolder] = winsys.DiskSpace{FreeBytes: uint64(1 * gib), TotalBytes: uint64(900 * gib)}
	tool.output = "0, 49152, 700.02, Example GPU\r\n"
	folders = Folders{Home: homeFolder}
	now = readTime.Add(time.Minute)
	second := mustRead(t, reader)
	checkProfile(t, second)

	if first.Memory.VisibleBytes == second.Memory.VisibleBytes || second.Memory.VisibleBytes != 15*gib {
		t.Errorf("the memory of the second read = %d, want %d", second.Memory.VisibleBytes, 15*gib)
	}
	if second.GPU == nil || second.GPU.MemoryShareBytes != 48*gib || second.GPU.DriverVersion != "700.02" {
		t.Errorf("the GPU of the second read = %+v, want the new share and the new driver", second.GPU)
	}
	if len(second.Disks) != 1 || second.Disks[0].FreeBytes != 1*gib {
		t.Errorf("the disks of the second read = %+v, want one disk with the new free space", second.Disks)
	}
	if !second.ReadAt.Equal(readTime.Add(time.Minute)) {
		t.Errorf("ReadAt of the second read = %v, want %v", second.ReadAt, readTime.Add(time.Minute))
	}
	if queries := tool.queries.Load(); queries != 2 {
		t.Errorf("two reads asked the tool %d times, want 2", queries)
	}
	// The first profile keeps its values.
	first.Verdict.Reason = ""
	if want := referenceProfile(); !reflect.DeepEqual(first, want) {
		t.Errorf("the first profile changed with the second read:\n got %s\nwant %s", toJSON(t, first), toJSON(t, want))
	}
}

func TestReadFromSeveralGoroutines(t *testing.T) {
	reader := newTestReader(sparkFacts(), &fakeTool{output: referenceListing}, sparkFolders())
	want := referenceProfile()
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			got, err := reader.Read(context.Background())
			if err != nil {
				t.Errorf("Read: %v", err)
				return
			}
			got.Verdict.Reason = ""
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Read:\n got %s\nwant %s", toJSON(t, got), toJSON(t, want))
			}
		})
	}
	group.Wait()
}

func TestNewNeedsTheFactsAndTheTool(t *testing.T) {
	tests := map[string]Deps{
		"no facts": {Tool: &fakeTool{}},
		"no tool":  {Facts: sparkFacts()},
		"nothing":  {},
	}
	for name, deps := range tests {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("New did not panic")
				}
			}()
			New(deps)
		})
	}
}

func TestNewFillsInTheFoldersAndTheClock(t *testing.T) {
	reader := New(Deps{Facts: sparkFacts(), Tool: &fakeTool{output: referenceListing}, GOOS: "windows"})
	before := time.Now()
	got := mustRead(t, reader)
	after := time.Now()
	checkProfile(t, got)

	if got.ReadAt.Before(before) || got.ReadAt.After(after) {
		t.Errorf("ReadAt = %v, want a time between %v and %v", got.ReadAt, before, after)
	}
	if len(got.Disks) != 0 || len(got.FoldersWithoutDisk) != 0 {
		t.Errorf("%d disks and %d folders without a disk, want none without folders", len(got.Disks), len(got.FoldersWithoutDisk))
	}
	if reader.toolTimeout != ToolTimeout || reader.diskTimeout != DiskTimeout {
		t.Errorf("the time limits are %v and %v, want %v and %v", reader.toolTimeout, reader.diskTimeout, ToolTimeout, DiskTimeout)
	}
}

// SystemDeps is for the real machine. The test looks at what it returns and
// reads nothing with it: a read would run the tool of this machine.
func TestSystemDeps(t *testing.T) {
	folders := sparkFolders()
	deps := SystemDeps(func() Folders { return folders })
	if _, real := deps.Facts.(winsysFacts); !real {
		t.Errorf("Facts is a %T, want the facts of package winsys", deps.Facts)
	}
	if _, real := deps.Tool.(*smi); !real {
		t.Errorf("Tool is a %T, want the runner of nvidia-smi", deps.Tool)
	}
	if deps.Folders == nil || !reflect.DeepEqual(deps.Folders(), folders) {
		t.Error("Folders does not return the folders of the caller")
	}
	if deps.Now == nil {
		t.Error("Now is not set")
	}
	if deps.Files == nil {
		t.Error("Files is not set")
	}
	if ToolTimeout != 5*time.Second {
		t.Errorf("ToolTimeout = %v, want 5 seconds", ToolTimeout)
	}
}

// sparkWSL2Files returns the recorded files of an invented RTX Spark under
// WSL2: Arm64 and the kernel mark of WSL2.
func sparkWSL2Files() fakeFiles {
	files := exampleFiles()
	files.texts[FileKernelRelease] = "6.6.87.2-microsoft-standard-WSL2\n"
	return files
}

// profileScenarios returns one profile for each kind of machine and of
// failure that the tests of this package know.
func profileScenarios(t *testing.T) map[string]Profile {
	t.Helper()
	windowsFails := sparkFacts()
	windowsFails.versionErr = systemError("Example refusal of the system.")
	noDevice := sparkFacts()
	noDevice.deviceErr = systemError("Example refusal of the system.")
	missingFolder := sparkFacts()
	delete(missingFolder.disks, modelsFolder)

	read := func(facts *fakeFacts, tool *fakeTool) Profile {
		reader := newTestReader(facts, tool, sparkFolders())
		reader.toolTimeout = 40 * time.Millisecond
		return mustRead(t, reader)
	}
	readLinux := func(files SystemFiles, output string, goarch string) Profile {
		reader := newLinuxReader(files, &fakeTool{output: output}, goarch)
		reader.toolTimeout = 40 * time.Millisecond
		return mustRead(t, reader)
	}
	wslFiles := exampleFiles()
	wslFiles.texts[FileKernelRelease] = "5.15.167.4-microsoft-standard-WSL2\n"
	return map[string]Profile{
		"the reference machine":    read(sparkFacts(), &fakeTool{output: referenceListing}),
		"native Linux":             readLinux(exampleFiles(), exampleGPULine, "amd64"),
		"WSL2 on Linux":            readLinux(wslFiles, exampleGPULine, "amd64"),
		"WSL2 on an RTX Spark":     readLinux(sparkWSL2Files(), "0, 98304, 621.12, NVIDIA RTX Spark N1X\n", "arm64"),
		"Linux with no file":       readLinux(fakeFiles{}, "", "amd64"),
		"not Windows":              read(otherSystemFacts(), &fakeTool{err: ErrToolMissing}),
		"Windows without a tool":   read(sparkFacts(), &fakeTool{err: ErrToolMissing}),
		"a tool that fails":        read(sparkFacts(), &fakeTool{err: &ToolExitError{Code: 255, Line: "Example failure"}}),
		"a tool that hangs":        read(sparkFacts(), &fakeTool{waits: true}),
		"other output":             read(sparkFacts(), &fakeTool{output: "Example text\n"}),
		"no device":                read(sparkFacts(), &fakeTool{output: ""}),
		"two GPUs and two others":  read(sparkFacts(), &fakeTool{output: "0, 16384, 700.01, Example GPU One\n1, 24576, 700.01, Example GPU Two\n2, [N/A], 700.01, Example NPU\n3, [N/A], 700.01, Example Device\n"}),
		"Windows cannot be read":   read(windowsFails, &fakeTool{output: referenceListing}),
		"the device is not named":  read(noDevice, &fakeTool{output: referenceListing}),
		"a folder that is missing": read(missingFolder, &fakeTool{output: referenceListing}),
	}
}

func TestEveryScenarioKeepsTheRulesOfTheProfile(t *testing.T) {
	for name, profile := range profileScenarios(t) {
		t.Run(name, func(t *testing.T) {
			checkProfile(t, profile)
		})
	}
}

// checkProfile checks the rules that every profile of Read keeps: each part
// is there or has its reason, and never both; no list is nil; and no number
// that must be above zero is zero.
func checkProfile(t *testing.T, profile Profile) {
	t.Helper()
	value := reflect.ValueOf(profile)
	for i := range value.NumField() {
		field := value.Type().Field(i)
		reason, isPart := value.Type().FieldByName(field.Name + "Absent")
		if !isPart {
			continue
		}
		part, absent := value.Field(i), value.FieldByIndex(reason.Index)
		switch {
		case part.IsNil() && absent.IsNil():
			t.Errorf("the profile holds no %s and no reason", field.Name)
		case !part.IsNil() && !absent.IsNil():
			t.Errorf("the profile holds the part %s and a reason why it is missing", field.Name)
		case !absent.IsNil():
			checkAbsent(t, field.Name, *absent.Interface().(*Absent))
		}
	}
	checkNoNilList(t, "Profile", value)

	if profile.OS == "" {
		t.Error("OS is not set")
	}
	switch profile.MemoryKind {
	case MemoryUnified, MemoryDiscrete, MemoryKindUnknown:
	default:
		t.Errorf("MemoryKind = %q, which is no kind", profile.MemoryKind)
	}
	if (profile.Linux != nil) != (profile.OS == OSLinux) {
		t.Errorf("the Linux part is set = %t on the system %q", profile.Linux != nil, profile.OS)
	}

	if profile.GPU != nil && profile.GPU.MemoryShareBytes <= 0 {
		t.Errorf("the GPU has a memory share of %d bytes", profile.GPU.MemoryShareBytes)
	}
	if profile.GPU == nil && len(profile.OtherGPUs) != 0 {
		t.Errorf("the profile has no GPU and %d other GPUs", len(profile.OtherGPUs))
	}
	for _, gpu := range profile.OtherGPUs {
		if gpu.MemoryShareBytes <= 0 || gpu.MemoryShareBytes > profile.GPU.MemoryShareBytes {
			t.Errorf("another GPU has a share of %d bytes, and the GPU has %d", gpu.MemoryShareBytes, profile.GPU.MemoryShareBytes)
		}
	}
	if profile.Memory != nil && profile.Memory.VisibleBytes <= 0 {
		t.Errorf("the memory that Windows sees is %d bytes", profile.Memory.VisibleBytes)
	}
	if processor := profile.Processor; processor != nil {
		if processor.Cores < 1 || processor.LogicalProcessors < processor.Cores || len(processor.CoreClasses) == 0 {
			t.Errorf("the processor has counts that cannot be right: %+v", *processor)
		}
		for i, class := range processor.CoreClasses {
			if i > 0 && class.EfficiencyClass >= processor.CoreClasses[i-1].EfficiencyClass {
				t.Errorf("the core classes do not stand with the fastest first: %+v", processor.CoreClasses)
			}
		}
	}
	if profile.PageFiles != nil {
		for _, setting := range profile.PageFiles.Settings {
			if setting.SystemManaged != (setting.Size == nil) {
				t.Errorf("a page file setting has SystemManaged = %t and Size = %+v", setting.SystemManaged, setting.Size)
			}
		}
	}
	for _, disk := range profile.Disks {
		if disk.Name == "" || disk.TotalBytes <= 0 || disk.FreeBytes < 0 || disk.FreeBytes > disk.TotalBytes || len(disk.Folders) == 0 {
			t.Errorf("a disk has values that cannot be right: %+v", disk)
		}
	}
	for _, folder := range profile.FoldersWithoutDisk {
		checkAbsent(t, "the disk of "+folder.Path, folder.Absent)
	}
	switch profile.Verdict.Kind {
	case VerdictSpark, VerdictSparkUntested, VerdictSparkWSL2, VerdictRTXLinux, VerdictNotSpark, VerdictUnknown:
	default:
		t.Errorf("Verdict.Kind = %q, which is no verdict", profile.Verdict.Kind)
	}
	if (profile.Verdict.Kind == VerdictSpark || profile.Verdict.Kind == VerdictSparkUntested || profile.Verdict.Kind == VerdictSparkWSL2) && profile.GPU == nil {
		t.Errorf("the verdict is %q, and the profile has no GPU", profile.Verdict.Kind)
	}
	checkMessage(t, profile.Verdict.Reason)
	if profile.ReadAt.IsZero() {
		t.Error("ReadAt is not set")
	}
}

// checkAbsent checks one reason: a code of the list and a message for
// people.
func checkAbsent(t *testing.T, part string, absent Absent) {
	t.Helper()
	switch absent.Code {
	case AbsentNotSupported, AbsentReadFailed, AbsentNotFound, AbsentToolMissing,
		AbsentToolFailed, AbsentTimedOut, AbsentBadOutput:
	default:
		t.Errorf("the reason for %s has the code %q, which is no code", part, absent.Code)
	}
	checkMessage(t, absent.Message)
}

// checkNoNilList fails for every list in a value that is nil. A nil list
// would be null on the wire.
func checkNoNilList(t *testing.T, path string, value reflect.Value) {
	t.Helper()
	switch value.Kind() {
	case reflect.Pointer:
		if !value.IsNil() {
			checkNoNilList(t, path, value.Elem())
		}
	case reflect.Struct:
		if value.Type() == reflect.TypeFor[time.Time]() {
			return
		}
		for i := range value.NumField() {
			checkNoNilList(t, path+"."+value.Type().Field(i).Name, value.Field(i))
		}
	case reflect.Slice:
		if value.IsNil() {
			t.Errorf("%s is a nil list", path)
		}
		for i := range value.Len() {
			checkNoNilList(t, fmt.Sprintf("%s[%d]", path, i), value.Index(i))
		}
	}
}

// TestReadOnLinuxNamesNoWindows reads a Linux system whose memory and disk
// reads fail or give values that cannot be right. Every reason of the
// profile names Linux, and none names Windows.
func TestReadOnLinuxNamesNoWindows(t *testing.T) {
	const home = "/example/home/spork"
	tests := []struct {
		name string
		set  func(*fakeFacts)
		code AbsentCode
	}{
		{"a memory read error", func(f *fakeFacts) {
			f.memoryErr = errors.New("read the memory counters: example failure")
		}, AbsentReadFailed},
		{"a memory size of 0", func(f *fakeFacts) {
			f.memoryErr = nil
			f.memory = winsys.MemoryStatus{}
		}, AbsentReadFailed},
		{"a disk with more free than total", func(f *fakeFacts) {
			f.diskErrs = nil
			f.disks = map[string]winsys.DiskSpace{home: {FreeBytes: 900 << 30, TotalBytes: 100 << 30}}
		}, AbsentReadFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			facts := otherSystemFacts()
			tt.set(facts)
			reader := New(Deps{
				Facts:   facts,
				Tool:    &fakeTool{err: ErrToolMissing},
				Folders: func() Folders { return Folders{Home: home} },
				Now:     func() time.Time { return readTime },
				GOOS:    "linux",
			})
			got := mustRead(t, reader)

			var absents []*Absent
			for _, a := range []*Absent{got.DeviceAbsent, got.ProcessorAbsent, got.WindowsAbsent, got.MemoryAbsent, got.PageFilesAbsent, got.GPUAbsent, got.NPUAbsent} {
				if a != nil {
					absents = append(absents, a)
				}
			}
			for _, f := range got.FoldersWithoutDisk {
				absents = append(absents, &f.Absent)
			}
			found := false
			for _, a := range absents {
				if strings.Contains(a.Message, "Windows") {
					t.Errorf("a reason of a Linux system names Windows: %q", a.Message)
				}
				found = found || a.Code == tt.code
			}
			if strings.Contains(got.Verdict.Reason, "Windows") {
				t.Errorf("the verdict of a Linux system names Windows: %q", got.Verdict.Reason)
			}
			if got.Verdict.Kind != VerdictNotSpark {
				t.Errorf("Verdict = %q, want %q", got.Verdict.Kind, VerdictNotSpark)
			}
			if !found {
				t.Errorf("no reason has the code %q: %+v", tt.code, absents)
			}
		})
	}
}
