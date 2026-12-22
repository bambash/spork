package machine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

// The recorded values of the tests.
//
// Two lines are real: the lines that the NVIDIA tool prints on the reference
// machine, which hold product names and a driver version. The maker and the
// model of the reference machine are real too. Every other value is
// invented: the other device names, the processor, the sizes, the build, the
// drives, the folders and the server. No value comes from a person or from
// one machine. A test in privacy_test.go looks for values that could.

const (
	gib = int64(1) << 30
	mib = int64(1) << 20
)

// The two lines of the reference machine. The tool lists the GPU with its
// memory share, in units of 2^20 bytes, and the NPU without a size.
const (
	referenceGPULine = "0, 98304, 621.12, NVIDIA RTX Spark N1X (6144-core Blackwell RTX GPU)"
	referenceNPULine = "1, [N/A], 621.12, NVIDIA NPU"
)

// referenceListing is the output of the tool on the reference machine. The
// tool ends its lines as Windows does.
const referenceListing = referenceGPULine + "\r\n" + referenceNPULine + "\r\n"

// referenceGPU and referenceNPU are the devices of referenceListing.
func referenceGPU() GPU {
	return GPU{
		Index:            0,
		Name:             "NVIDIA RTX Spark N1X (6144-core Blackwell RTX GPU)",
		DriverVersion:    "621.12",
		MemoryShareBytes: 96 * gib,
	}
}

func referenceNPU() ListedDevice {
	return ListedDevice{Index: 1, Name: "NVIDIA NPU", DriverVersion: "621.12"}
}

// The folders of the invented machine.
const (
	homeFolder   = `K:\spork-home`
	modelsFolder = `M:\models`
	extraFolder  = `M:\more-models`
	shareFolder  = `\\example-server\models\gguf`
)

// readTime is the time of the fake clock.
var readTime = time.Date(2031, time.March, 4, 5, 6, 7, 0, time.UTC)

// fakeFacts is a Facts with recorded values. A test changes the fields
// before the first read and not after it.
type fakeFacts struct {
	device          winsys.DeviceInfo
	deviceErr       error
	version         winsys.WindowsVersion
	versionErr      error
	architecture    winsys.Architecture
	architectureErr error
	processorName   string
	processorErr    error
	cores           winsys.CoreCounts
	coresErr        error
	memory          winsys.MemoryStatus
	memoryErr       error
	pageSettings    []winsys.PageFileSetting
	pageSettingsErr error
	pageFiles       []string
	pageFilesErr    error
	// disks holds the space of the disk of each folder that exists.
	disks map[string]winsys.DiskSpace
	// diskErrs holds the error of the read for a folder.
	diskErrs map[string]error
	// diskHold holds a channel for a folder whose read does not return
	// before the channel is closed.
	diskHold map[string]chan struct{}
}

func (f *fakeFacts) Device() (winsys.DeviceInfo, error)        { return f.device, f.deviceErr }
func (f *fakeFacts) OSVersion() (winsys.WindowsVersion, error) { return f.version, f.versionErr }
func (f *fakeFacts) ProcessorArchitecture() (winsys.Architecture, error) {
	return f.architecture, f.architectureErr
}
func (f *fakeFacts) ProcessorName() (string, error)             { return f.processorName, f.processorErr }
func (f *fakeFacts) ProcessorCores() (winsys.CoreCounts, error) { return f.cores, f.coresErr }
func (f *fakeFacts) Memory() (winsys.MemoryStatus, error)       { return f.memory, f.memoryErr }
func (f *fakeFacts) PageFileSettings() ([]winsys.PageFileSetting, error) {
	return f.pageSettings, f.pageSettingsErr
}
func (f *fakeFacts) ExistingPageFiles() ([]string, error) { return f.pageFiles, f.pageFilesErr }

func (f *fakeFacts) DiskFreeSpace(path string) (winsys.DiskSpace, error) {
	if hold := f.diskHold[path]; hold != nil {
		<-hold
	}
	if err := f.diskErrs[path]; err != nil {
		return winsys.DiskSpace{}, fmt.Errorf("read disk space of %q: %w", path, err)
	}
	space, exists := f.disks[path]
	if !exists {
		return winsys.DiskSpace{}, fmt.Errorf("read disk space of %q: %w", path, fs.ErrNotExist)
	}
	return space, nil
}

// sparkFacts returns the facts of an invented RTX Spark. Its maker and model
// are those of the reference machine, so its verdict is VerdictSpark.
func sparkFacts() *fakeFacts {
	return &fakeFacts{
		device:        winsys.DeviceInfo{Maker: "ASUS", Model: "ProArt P16 H7607BA", FirmwareVersion: "100.0"},
		version:       winsys.WindowsVersion{Major: 10, Minor: 0, Build: 27777, Edition: "Professional"},
		architecture:  winsys.ArchitectureARM64,
		processorName: "Example Arm Processor (12 cores)",
		cores: winsys.CoreCounts{
			Cores:             12,
			LogicalProcessors: 12,
			Classes:           []winsys.CoreClass{{EfficiencyClass: 0, Cores: 4}, {EfficiencyClass: 1, Cores: 8}},
		},
		memory: winsys.MemoryStatus{
			PhysicalTotalBytes:     uint64(31*gib + 300*mib),
			PhysicalAvailableBytes: uint64(20 * gib),
			CommitChargeBytes:      uint64(12 * gib),
			CommitLimitBytes:       uint64(131 * gib),
		},
		pageSettings: []winsys.PageFileSetting{
			{Path: `K:\pagefile.sys`, InitialBytes: uint64(4 * gib), MaximumBytes: uint64(100 * gib)},
			{Path: `?:\pagefile.sys`},
		},
		pageFiles: []string{`\??\K:\pagefile.sys`},
		disks: map[string]winsys.DiskSpace{
			homeFolder:   {FreeBytes: uint64(100 * gib), TotalBytes: uint64(900 * gib)},
			modelsFolder: {FreeBytes: uint64(1500 * gib), TotalBytes: uint64(1800 * gib)},
			extraFolder:  {FreeBytes: uint64(1500 * gib), TotalBytes: uint64(1800 * gib)},
			shareFolder:  {FreeBytes: uint64(7000 * gib), TotalBytes: uint64(8000 * gib)},
		},
	}
}

// sparkFolders returns the folders of the invented RTX Spark.
func sparkFolders() Folders {
	return Folders{Home: homeFolder, Models: modelsFolder, ExtraModels: []string{extraFolder, shareFolder}}
}

// otherSystemFacts returns the facts of a system that is not Windows: every
// read gives the error of the stubs of package winsys.
func otherSystemFacts() *fakeFacts {
	unsupported := fmt.Errorf("read: %w", winsys.ErrUnsupported)
	return &fakeFacts{
		deviceErr:       unsupported,
		versionErr:      unsupported,
		architectureErr: unsupported,
		processorErr:    unsupported,
		coresErr:        unsupported,
		memoryErr:       unsupported,
		pageSettingsErr: unsupported,
		pageFilesErr:    unsupported,
		diskErrs: map[string]error{
			homeFolder:   winsys.ErrUnsupported,
			modelsFolder: winsys.ErrUnsupported,
			extraFolder:  winsys.ErrUnsupported,
			shareFolder:  winsys.ErrUnsupported,
		},
	}
}

// fakeTool is a Tool with a recorded output.
type fakeTool struct {
	output string
	err    error
	// waits makes Query wait for the end of its context, as a tool that
	// hangs does, and return the error of the context.
	waits bool
	// queries counts the calls of Query.
	queries atomic.Int32
}

func (f *fakeTool) Query(ctx context.Context) ([]byte, error) {
	f.queries.Add(1)
	if f.waits {
		<-ctx.Done()
		return nil, fmt.Errorf("run the fake tool: %w", ctx.Err())
	}
	if f.err != nil {
		return nil, f.err
	}
	return []byte(f.output), nil
}

// newTestReader returns a Reader that reads the recorded values, with the
// fake clock. The system is Windows, so the words and the rules of the
// profile are the Windows ones on every test system.
func newTestReader(facts Facts, tool Tool, folders Folders) *Reader {
	return New(Deps{
		Facts:   facts,
		Tool:    tool,
		Folders: func() Folders { return folders },
		Now:     func() time.Time { return readTime },
		GOOS:    "windows",
	})
}

// mustRead reads a profile and fails the test on an error.
func mustRead(t *testing.T, reader *Reader) Profile {
	t.Helper()
	profile, err := reader.Read(context.Background())
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return profile
}

// toJSON writes a profile as JSON for a failure message.
func toJSON(t *testing.T, profile Profile) string {
	t.Helper()
	data, err := json.Marshal(profile)
	if err != nil {
		t.Fatalf("marshal the profile: %v", err)
	}
	return string(data)
}

// systemError returns an error with a message in the style of Windows: a
// capital letter and a period at the end. The lint rule for error strings
// does not apply to a message that a system gives.
func systemError(message string) error { return errors.New(message) }

// fakeFiles is a SystemFiles with recorded texts. A file that has no text and
// no error is missing, and its read gives fs.ErrNotExist.
type fakeFiles struct {
	texts map[SystemFile]string
	errs  map[SystemFile]error
}

// ReadFile returns the recorded error or text of the file.
func (f fakeFiles) ReadFile(file SystemFile) ([]byte, error) {
	if err := f.errs[file]; err != nil {
		return nil, err
	}
	text, found := f.texts[file]
	if !found {
		return nil, fs.ErrNotExist
	}
	return []byte(text), nil
}

// linuxFacts returns the facts of a Linux system: the Windows facts are the
// stubs of package winsys, and the memory that Linux sees is recorded.
func linuxFacts() *fakeFacts {
	facts := otherSystemFacts()
	facts.memory = winsys.MemoryStatus{PhysicalTotalBytes: uint64(16 * gib)}
	facts.memoryErr = nil
	return facts
}

// newLinuxReader returns a Reader for a Linux system that reads the recorded
// files. goarch is the architecture that Spork was built for. The tool gives
// no device when tool is a fake with ErrToolMissing.
func newLinuxReader(files SystemFiles, tool Tool, goarch string) *Reader {
	return New(Deps{
		Facts:   linuxFacts(),
		Tool:    tool,
		Folders: func() Folders { return Folders{} },
		Now:     func() time.Time { return readTime },
		GOOS:    "linux",
		GOARCH:  goarch,
		Files:   files,
	})
}

// The recorded files of an invented Linux machine with an NVIDIA GPU. The
// names and the numbers are invented.
const (
	exampleOSRelease = "NAME=\"Example Linux\"\nVERSION_ID=\"24.04\"\n"
	exampleKernel    = "6.8.0-45-generic\n"
	exampleProduct   = "Example Tower 1\n"
	exampleVendor    = "Example Maker\n"
	exampleCPUInfo   = "processor\t: 0\nmodel name\t: Example Processor 2C\nphysical id\t: 0\ncore id\t: 0\n\n" +
		"processor\t: 1\nmodel name\t: Example Processor 2C\nphysical id\t: 0\ncore id\t: 1\n\n"
	// exampleGPULine is the line of the NVIDIA tool for a GPU with a memory of
	// its own: 16 GiB in units of 2^20 bytes.
	exampleGPULine = "0, 16384, 550.10, Example GPU 16\r\n"
)

// exampleFiles returns the recorded files of the invented Linux machine.
func exampleFiles() fakeFiles {
	return fakeFiles{texts: map[SystemFile]string{
		FileOSRelease:     exampleOSRelease,
		FileKernelRelease: exampleKernel,
		FileProductName:   exampleProduct,
		FileProductVendor: exampleVendor,
		FileCPUInfo:       exampleCPUInfo,
	}}
}
