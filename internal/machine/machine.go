// Package machine reads the profile of the machine that Spork runs on: what
// device it is, and how its memory is divided between Windows and the GPU.
//
// On an RTX Spark the firmware gives a fixed share of the memory to the GPU,
// and Windows sees only the rest. Windows cannot tell the size of that
// share. The NVIDIA tool nvidia-smi can, so the profile takes the GPU from
// that tool. Everything else comes from Windows, through package winsys. On
// Linux, the device and the processor come from the files of the system, and
// the profile names the distribution and the kernel. The profile also says
// whether the GPU has memory of its own: see memoryKindOf.
//
// Known limit: the GPU is the device of the NVIDIA tool with the largest
// memory size. An external GPU with more memory than the share would be
// taken for the GPU of the machine.
//
// The package only reads. It changes no setting of Windows and of the
// driver. It samples nothing over time, and it gives no advice.
//
// A Reader gets what it reads from behind two interfaces, Facts and Tool. A
// test gives recorded values for both, so the tests of the profile run on
// any system.
package machine

import (
	"context"
	"fmt"
	"runtime"
	"time"
)

// ToolTimeout is the time that the NVIDIA tool gets to answer. On an RTX Spark,
// the slowest of 170 runs, with and without a model at work, took 0.35 s
// (FN-98). It and DiskTimeout together must stay below the time limit of one
// Doctor check (D1560-3).
const ToolTimeout = 5 * time.Second

// Deps holds what a Reader reads from. SystemDeps gives the values for the
// real machine.
type Deps struct {
	// Facts gives the facts that Windows holds. It must be set. On Linux the
	// profile reads its device and its processor from Files, not from Facts.
	Facts Facts
	// Tool runs the NVIDIA tool. It must be set.
	Tool Tool
	// Folders returns the folders of Spork whose disks the profile shows.
	// Read calls it once for each profile, so a change of the settings
	// shows in the next profile. Nil means no folder.
	Folders func() Folders
	// Now returns the current time. Nil means the time of the system.
	Now func() time.Time
	// GOOS is the name of the system, as runtime.GOOS gives it. Empty
	// means runtime.GOOS. The words of the profile and the verdict follow
	// it, so a test sets it and runs the same on any system.
	GOOS string
	// Files reads the files of Linux that the profile uses. Nil means that
	// the profile reads no file of Linux. SystemDeps sets it.
	Files SystemFiles
	// GOARCH is the architecture that Spork was built for, as
	// runtime.GOARCH gives it. Empty means runtime.GOARCH. It is the
	// architecture of the profile on every system but Windows, where the
	// profile takes the architecture from Windows.
	GOARCH string
}

// SystemDeps returns the Deps of the real machine: the facts come from
// package winsys, the tool is the nvidia-smi of this machine, the time is the
// time of the system, and the files of Linux are the files of the system.
// folders returns the folders of Spork. See FoldersFrom.
func SystemDeps(folders func() Folders) Deps {
	return Deps{
		Facts:   winsysFacts{},
		Tool:    newSMI(),
		Folders: folders,
		Now:     time.Now,
		Files:   newSystemFiles(),
	}
}

// Reader reads the profile of the machine. It keeps the last list of devices
// of the NVIDIA tool (D1560) and nothing else between two reads, and it is
// safe for use by several goroutines.
type Reader struct {
	deps Deps
	// toolTimeout and diskTimeout are ToolTimeout and DiskTimeout. A test
	// makes them short.
	toolTimeout time.Duration
	diskTimeout time.Duration
	// devices keeps the list of devices of the last answer of the tool.
	devices deviceKeeper
}

// New returns a Reader that reads from deps.
//
// New panics when deps has no Facts or no Tool. That is an error in the
// program, and New has no stand-in for them: the real ones run a program and
// call Windows, which no caller should get without asking.
func New(deps Deps) *Reader {
	if deps.Facts == nil || deps.Tool == nil {
		panic("machine: New needs the Facts and the Tool of its Deps")
	}
	if deps.Folders == nil {
		deps.Folders = func() Folders { return Folders{} }
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.GOOS == "" {
		deps.GOOS = runtime.GOOS
	}
	if deps.GOARCH == "" {
		deps.GOARCH = runtime.GOARCH
	}
	return &Reader{deps: deps, toolTimeout: ToolTimeout, diskTimeout: DiskTimeout}
}

// Read reads the profile of the machine.
//
// Read fails only when ctx ends before the profile is complete. No other
// failure is an error of Read: a part that Read cannot read is missing from
// the profile, and the profile says why. So a machine without an NVIDIA GPU,
// and a system that is not Windows, get a profile and a verdict.
//
// On Linux, the device, the processor and the Linux part come from the files
// of Linux, which Deps.Files reads. A file that cannot be read leaves out
// only its own fact, and the profile never shows a name that a file does not
// give. The kind of memory is set on every system.
//
// Every call reads every part again, and takes about a fifth of a second on
// the reference machine: the time of the NVIDIA tool. When the NVIDIA tool
// does not answer in time, the devices are those of the last answer, and
// DevicesReadAt gives their time (D1560). A caller that shows the profile
// often keeps a copy itself. These parts can change while Spork runs:
//
//   - the free space of the disks, at any time;
//   - the disks and their folders, when the settings of Spork change, or
//     when a drive comes or goes;
//   - the page files and their settings, when the user changes them;
//   - the driver version and the names of the GPU and the NPU, when the
//     driver is updated;
//   - the verdict, when one of its parts changes.
//
// These parts do not change before the system starts again: the device, the
// processor, the version of the system, the memory that the system sees, and
// the memory share of the GPU, which the firmware sets. The Linux part is
// read on Linux, and it holds the kernel of the running system.
func (r *Reader) Read(ctx context.Context) (Profile, error) {
	if err := ctx.Err(); err != nil {
		return Profile{}, fmt.Errorf("read the machine profile: %w", err)
	}
	profile := Profile{ReadAt: r.deps.Now(), OS: r.deps.GOOS}
	if r.deps.GOOS == OSLinux && r.deps.Files != nil {
		// Linux has no Windows facts. Its device and processor come from its
		// files, and no read of a file fails Read.
		profile.Linux = r.linux()
		profile.Device, profile.DeviceAbsent = r.linuxDevice(profile.Linux.WSL2)
		profile.Processor, profile.ProcessorAbsent = r.linuxProcessor(profile.Linux.WSL2)
	} else {
		profile.Device, profile.DeviceAbsent = r.device()
		profile.Processor, profile.ProcessorAbsent = r.processor()
	}
	profile.Windows, profile.WindowsAbsent = r.windows()
	profile.Memory, profile.MemoryAbsent = r.memory()
	profile.PageFiles, profile.PageFilesAbsent = r.pageFiles()
	profile.Architecture = r.architecture(profile.Windows)

	list, noList := r.askTool(ctx)
	if err := ctx.Err(); err != nil {
		return Profile{}, fmt.Errorf("read the machine profile: %w", err)
	}
	// This must come after the check above: a read whose context ended would
	// otherwise drop the kept list.
	list, noList, profile.DevicesReadAt = r.devices.settle(profile.ReadAt, list, noList)
	fillDevices(&profile, list, noList)
	profile.MemoryKind = memoryKindOf(profile)

	profile.Disks, profile.FoldersWithoutDisk = r.disks(ctx, r.deps.Folders().list())
	if err := ctx.Err(); err != nil {
		return Profile{}, fmt.Errorf("read the machine profile: %w", err)
	}

	profile.Verdict = judge(r.deps.GOOS, profile)
	return profile, nil
}

// architecture returns the processor architecture of the profile. On Windows
// it is the architecture that Windows runs on, which is empty when the
// Windows part is missing. Spork never takes it from its own build: Windows
// on Arm also runs programs that are built for x64. On every other system it
// is the architecture that Spork was built for.
func (r *Reader) architecture(windows *Windows) string {
	if r.deps.GOOS == OSWindows {
		if windows == nil {
			return ""
		}
		return windows.Architecture
	}
	return r.deps.GOARCH
}

// systemName returns the name of the system for a sentence: "Linux" on
// Linux, and "Windows" on every other system, which the profile reads as
// Windows.
func (r *Reader) systemName() string {
	if r.deps.GOOS == "linux" {
		return "Linux"
	}
	return "Windows"
}

// fillDevices puts the devices of the NVIDIA tool into the profile, or the
// reason why the profile has none. noList is the reason why the tool gave no
// list. It is nil when list holds what the tool printed.
func fillDevices(profile *Profile, list listing, noList *Absent) {
	profile.OtherGPUs = []GPU{}
	profile.OtherDevices = []ListedDevice{}
	if noList != nil {
		// The GPU and the NPU are missing for the same reason. Each gets
		// a copy of its own, so a change of one does not change the other.
		gpuAbsent, npuAbsent := *noList, *noList
		profile.GPUAbsent, profile.NPUAbsent = &gpuAbsent, &npuAbsent
		return
	}
	chosen := choose(list)
	profile.OtherGPUs, profile.OtherDevices = chosen.otherGPUs, chosen.others

	profile.GPU = chosen.gpu
	if chosen.gpu == nil {
		message := "The NVIDIA tool lists no device that reports a memory size."
		if len(list.others) == 0 {
			message = "The NVIDIA tool lists no device."
		}
		profile.GPUAbsent = &Absent{Code: AbsentNotFound, Message: message}
	}

	profile.NPU = chosen.npu
	if chosen.npu == nil {
		profile.NPUAbsent = &Absent{Code: AbsentNotFound, Message: "The NVIDIA tool lists no NPU."}
	}
}
