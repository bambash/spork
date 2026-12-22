package machine

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/bambash/spork/internal/winsys"
)

// Facts gives the facts about the machine that Windows holds. SystemDeps
// gives the real one, which calls package winsys. A test gives recorded
// values, so it runs on any system.
//
// Each method is one read. On a system that is not Windows, its error is
// winsys.ErrUnsupported. A Reader calls DiskFreeSpace from several
// goroutines at the same time, and the other methods from one.
type Facts interface {
	// Device returns the maker, the model and the firmware version.
	Device() (winsys.DeviceInfo, error)
	// OSVersion returns the version, the build and the edition of Windows.
	OSVersion() (winsys.WindowsVersion, error)
	// ProcessorArchitecture returns the architecture of the processor that
	// Windows runs on.
	ProcessorArchitecture() (winsys.Architecture, error)
	// ProcessorName returns the name of the processor.
	ProcessorName() (string, error)
	// ProcessorCores returns the counts of the cores and of the logical
	// processors.
	ProcessorCores() (winsys.CoreCounts, error)
	// Memory returns the memory counters of Windows.
	Memory() (winsys.MemoryStatus, error)
	// PageFileSettings returns the page file settings.
	PageFileSettings() ([]winsys.PageFileSetting, error)
	// ExistingPageFiles returns the paths of the page files that Windows
	// uses now.
	ExistingPageFiles() ([]string, error)
	// DiskFreeSpace returns the space of the volume that holds a folder.
	// Its error is fs.ErrNotExist for a folder that does not exist.
	DiskFreeSpace(path string) (winsys.DiskSpace, error)
}

// winsysFacts is the real Facts: each method is the call of package winsys
// with the same name. It holds no state.
type winsysFacts struct{}

// Device calls winsys.Device.
func (winsysFacts) Device() (winsys.DeviceInfo, error) { return winsys.Device() }

// OSVersion calls winsys.OSVersion.
func (winsysFacts) OSVersion() (winsys.WindowsVersion, error) { return winsys.OSVersion() }

// ProcessorArchitecture calls winsys.ProcessorArchitecture.
func (winsysFacts) ProcessorArchitecture() (winsys.Architecture, error) {
	return winsys.ProcessorArchitecture()
}

// ProcessorName calls winsys.ProcessorName.
func (winsysFacts) ProcessorName() (string, error) { return winsys.ProcessorName() }

// ProcessorCores calls winsys.ProcessorCores.
func (winsysFacts) ProcessorCores() (winsys.CoreCounts, error) { return winsys.ProcessorCores() }

// Memory calls winsys.Memory.
func (winsysFacts) Memory() (winsys.MemoryStatus, error) { return winsys.Memory() }

// PageFileSettings calls winsys.PageFileSettings.
func (winsysFacts) PageFileSettings() ([]winsys.PageFileSetting, error) {
	return winsys.PageFileSettings()
}

// ExistingPageFiles calls winsys.ExistingPageFiles.
func (winsysFacts) ExistingPageFiles() ([]string, error) { return winsys.ExistingPageFiles() }

// DiskFreeSpace calls winsys.DiskFreeSpace.
func (winsysFacts) DiskFreeSpace(path string) (winsys.DiskSpace, error) {
	return winsys.DiskFreeSpace(path)
}

// absentFor turns the error of a read of the system into the reason why a
// part is missing. what names the thing that was read, as the object of a
// sentence: "the version of Windows". On Linux, a part that Spork does not
// read there gets a message of its own, which names no other system.
func (r *Reader) absentFor(what string, err error) *Absent {
	if errors.Is(err, winsys.ErrUnsupported) {
		if r.deps.GOOS == "linux" {
			return &Absent{
				Code:    AbsentNotSupported,
				Message: "Spork does not read this part of the profile on Linux.",
			}
		}
		return &Absent{
			Code:    AbsentNotSupported,
			Message: fmt.Sprintf("Spork reads %s from Windows, and this system is not Windows.", what),
		}
	}
	return &Absent{
		Code:    AbsentReadFailed,
		Message: fmt.Sprintf("Spork could not read %s: %s.", what, cause(err)),
	}
}

// wrongValue is the reason for a part whose read worked and gave a value
// that cannot be right. problem is a clause that says what is wrong:
// "Windows gave a size of zero".
func wrongValue(what, problem string) *Absent {
	return &Absent{
		Code:    AbsentReadFailed,
		Message: fmt.Sprintf("Spork could not read %s: %s.", what, problem),
	}
}

// cause returns the words of the system for an error, without the steps that
// the code put around them, and without a period at the end: Windows ends
// its messages with one and other systems do not. A message that names the
// steps is for a log. This one is for a person.
func cause(err error) string {
	for {
		inner := errors.Unwrap(err)
		if inner == nil {
			break
		}
		err = inner
	}
	return strings.TrimRight(strings.TrimSpace(err.Error()), ".")
}

// device reads the maker, the model and the firmware version.
func (r *Reader) device() (*Device, *Absent) {
	const what = "the maker and the model of the device"
	info, err := r.deps.Facts.Device()
	if err != nil {
		return nil, r.absentFor(what, err)
	}
	device := Device{
		Maker:           strings.TrimSpace(info.Maker),
		Model:           strings.TrimSpace(info.Model),
		FirmwareVersion: strings.TrimSpace(info.FirmwareVersion),
	}
	if device == (Device{}) {
		return nil, &Absent{
			Code:    AbsentNotFound,
			Message: "The firmware of this device gives Windows no maker, no model and no firmware version.",
		}
	}
	return &device, nil
}

// processor reads the name of the processor and the counts of its cores.
func (r *Reader) processor() (*Processor, *Absent) {
	name, err := r.deps.Facts.ProcessorName()
	if err != nil {
		return nil, r.absentFor("the name of the processor", err)
	}
	const whatCores = "the processor cores"
	counts, err := r.deps.Facts.ProcessorCores()
	if err != nil {
		return nil, r.absentFor(whatCores, err)
	}
	// A machine that runs Spork has a core, and each core has a logical
	// processor. Counts that say otherwise were not read right.
	inClasses := 0
	for _, class := range counts.Classes {
		if class.Cores < 1 {
			return nil, wrongValue(whatCores, fmt.Sprintf("Windows gave %d cores for the efficiency class %d", class.Cores, class.EfficiencyClass))
		}
		inClasses += class.Cores
	}
	switch {
	case counts.Cores < 1:
		return nil, wrongValue(whatCores, fmt.Sprintf("Windows gave a count of %d cores", counts.Cores))
	case counts.LogicalProcessors < counts.Cores:
		return nil, wrongValue(whatCores, fmt.Sprintf("Windows gave %d cores and %d logical processors", counts.Cores, counts.LogicalProcessors))
	case inClasses != counts.Cores:
		return nil, wrongValue(whatCores, fmt.Sprintf("Windows gave %d cores, and its efficiency classes hold %d", counts.Cores, inClasses))
	}
	processor := Processor{
		Name:              strings.TrimSpace(name),
		Cores:             counts.Cores,
		LogicalProcessors: counts.LogicalProcessors,
		CoreClasses:       make([]CoreClass, 0, len(counts.Classes)),
	}
	// The binding lists the lowest class first. The profile lists the
	// fastest class first.
	for i := len(counts.Classes) - 1; i >= 0; i-- {
		class := counts.Classes[i]
		processor.CoreClasses = append(processor.CoreClasses, CoreClass{
			EfficiencyClass: int(class.EfficiencyClass),
			Cores:           class.Cores,
		})
	}
	return &processor, nil
}

// windows reads the version of Windows and the architecture that it runs
// on.
func (r *Reader) windows() (*Windows, *Absent) {
	version, err := r.deps.Facts.OSVersion()
	if err != nil {
		return nil, r.absentFor("the version of Windows", err)
	}
	architecture, err := r.deps.Facts.ProcessorArchitecture()
	if err != nil {
		return nil, r.absentFor("the processor architecture of Windows", err)
	}
	return &Windows{
		Version:      fmt.Sprintf("%d.%d", version.Major, version.Minor),
		Build:        int(version.Build),
		Edition:      strings.TrimSpace(version.Edition),
		Architecture: architectureName(architecture),
	}, nil
}

// architectureName returns the name of an architecture in the profile.
func architectureName(architecture winsys.Architecture) string {
	switch architecture {
	case winsys.ArchitectureARM64:
		return ArchARM64
	case winsys.ArchitectureAMD64:
		return ArchAMD64
	case winsys.ArchitectureX86:
		return ArchX86
	default:
		return fmt.Sprintf("%#04x", uint16(architecture))
	}
}

// memory reads the memory that Windows sees.
func (r *Reader) memory() (*Memory, *Absent) {
	what := "the memory that " + r.systemName() + " sees"
	status, err := r.deps.Facts.Memory()
	if err != nil {
		return nil, r.absentFor(what, err)
	}
	visible, ok := toBytes(status.PhysicalTotalBytes)
	if !ok || visible == 0 {
		return nil, wrongValue(what, fmt.Sprintf("%s gave a size of %d bytes", r.systemName(), status.PhysicalTotalBytes))
	}
	return &Memory{VisibleBytes: visible}, nil
}

// pageFiles reads the page file settings and the page files that exist.
func (r *Reader) pageFiles() (*PageFiles, *Absent) {
	const whatSettings = "the page file settings"
	settings, err := r.deps.Facts.PageFileSettings()
	if err != nil {
		return nil, r.absentFor(whatSettings, err)
	}
	existing, err := r.deps.Facts.ExistingPageFiles()
	if err != nil {
		return nil, r.absentFor("the list of the page files", err)
	}
	files := PageFiles{
		Settings: make([]PageFileSetting, 0, len(settings)),
		Existing: append([]string{}, existing...),
	}
	for _, setting := range settings {
		entry := PageFileSetting{
			Path:          setting.Path,
			AnyDrive:      setting.AnyDrive(),
			SystemManaged: setting.SystemManaged(),
		}
		if !entry.SystemManaged {
			initial, initialFits := toBytes(setting.InitialBytes)
			maximum, maximumFits := toBytes(setting.MaximumBytes)
			if !initialFits || !maximumFits {
				return nil, wrongValue(whatSettings, fmt.Sprintf("a page file has the sizes %d and %d bytes", setting.InitialBytes, setting.MaximumBytes))
			}
			entry.Size = &PageFileSize{InitialBytes: initial, MaximumBytes: maximum}
		}
		files.Settings = append(files.Settings, entry)
	}
	return &files, nil
}

// toBytes turns a size of Windows into a size of the profile. It reports
// false for a size that the profile cannot hold. No real size is that large.
func toBytes(size uint64) (int64, bool) {
	if size > math.MaxInt64 {
		return 0, false
	}
	return int64(size), true
}
