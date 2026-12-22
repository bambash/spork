// Package machine reads the profile of the machine that Spork runs on: what
// device it is, and how its memory is divided between Windows and the GPU.
//
// On an RTX Spark the firmware gives a fixed share of the memory to the GPU,
// and Windows sees only the rest. Windows cannot tell the size of that
// share. The NVIDIA tool nvidia-smi can, so the profile takes the GPU from
// that tool. Everything else comes from Windows, through package winsys.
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

// ToolTimeout is the time that the NVIDIA tool gets to answer. On the
// reference machine it answers in less than a fifth of a second.
const ToolTimeout = 5 * time.Second

// Deps holds what a Reader reads from. SystemDeps gives the values for the
// real machine.
type Deps struct {
	// Facts gives the facts that Windows holds. It must be set.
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
}

// SystemDeps returns the Deps of the real machine: the facts come from
// package winsys, the tool is the nvidia-smi of this machine, and the time
// is the time of the system. folders returns the folders of Spork. See
// FoldersFrom.
func SystemDeps(folders func() Folders) Deps {
	return Deps{
		Facts:   winsysFacts{},
		Tool:    newSMI(),
		Folders: folders,
		Now:     time.Now,
	}
}

// Reader reads the profile of the machine. It keeps nothing between two
// reads, and it is safe for use by several goroutines.
type Reader struct {
	deps Deps
	// toolTimeout and diskTimeout are ToolTimeout and DiskTimeout. A test
	// makes them short.
	toolTimeout time.Duration
	diskTimeout time.Duration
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
	return &Reader{deps: deps, toolTimeout: ToolTimeout, diskTimeout: DiskTimeout}
}

// Read reads the profile of the machine.
//
// Read fails only when ctx ends before the profile is complete. No other
// failure is an error of Read: a part that Read cannot read is missing from
// the profile, and the profile says why. So a machine without an NVIDIA GPU,
// and a system that is not Windows, get a profile and a verdict.
//
// Read keeps no copy. Every call reads every part again, and takes about a
// fifth of a second on the reference machine: the time of the NVIDIA tool.
// A caller that shows the profile often keeps a copy itself. These parts
// can change while Spork runs:
//
//   - the free space of the disks, at any time;
//   - the disks and their folders, when the settings of Spork change, or
//     when a drive comes or goes;
//   - the page files and their settings, when the user changes them;
//   - the driver version and the names of the GPU and the NPU, when the
//     driver is updated;
//   - the verdict, when one of its parts changes.
//
// These parts do not change before Windows starts again: the device, the
// processor, the version of Windows, the memory that Windows sees, and the
// memory share of the GPU, which the firmware sets.
func (r *Reader) Read(ctx context.Context) (Profile, error) {
	if err := ctx.Err(); err != nil {
		return Profile{}, fmt.Errorf("read the machine profile: %w", err)
	}
	profile := Profile{ReadAt: r.deps.Now()}
	profile.Device, profile.DeviceAbsent = r.device()
	profile.Processor, profile.ProcessorAbsent = r.processor()
	profile.Windows, profile.WindowsAbsent = r.windows()
	profile.Memory, profile.MemoryAbsent = r.memory()
	profile.PageFiles, profile.PageFilesAbsent = r.pageFiles()

	list, noList := r.askTool(ctx)
	if err := ctx.Err(); err != nil {
		return Profile{}, fmt.Errorf("read the machine profile: %w", err)
	}
	fillDevices(&profile, list, noList)

	profile.Disks, profile.FoldersWithoutDisk = r.disks(ctx, r.deps.Folders().list())
	if err := ctx.Err(); err != nil {
		return Profile{}, fmt.Errorf("read the machine profile: %w", err)
	}

	profile.Verdict = judge(r.deps.GOOS, profile)
	return profile, nil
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
