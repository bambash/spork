package apitypes

import "time"

// MachineProfile says what machine Spork runs on and how its memory is divided.
//
// A part of the profile that Spork could not read is missing, and the
// profile says why. Every such part is a pointer, and beside it stands a
// field with the same name and the ending Absent. Exactly one of the two is
// set: the part, or the reason why it is missing. So no caller can take a
// zero for a value that was read. In JSON the missing part is left out and
// the reason is there.
//
// A list is never nil. It is empty when it has no entry.
//
// The facts of the system and the kind of memory are not parts: they are
// plain values, and a value that Spork could not read is left out. Linux is
// a stated exception to the rule above. It has no Absent field, because the
// system decides whether it exists: it is set on Linux and left out on every
// other system.
//
// The profile holds no serial number, no host name, no user name and no
// network address, and the reader reads none of them.
type MachineProfile struct {
	// OS is the system that the profile describes: MachineOSWindows,
	// MachineOSLinux, or another name that runtime.GOOS gives. Read always
	// sets it.
	OS string `json:"os"`
	// Architecture is the processor architecture of the system, such as
	// "arm64" or "amd64". On Windows it is the architecture that Windows runs
	// on, not the one that Spork was built for. It is left out when not read.
	Architecture string `json:"architecture,omitempty"`
	// MemoryKind says whether the GPU has memory of its own, or shares the
	// memory of the CPU. Read always sets it.
	MemoryKind MachineMemoryKind `json:"memory_kind"`
	// Linux holds the facts of Linux. It is set on Linux and left out on every
	// other system.
	Linux *MachineLinux `json:"linux,omitempty"`

	// Device names the machine.
	Device *MachineDevice `json:"device,omitempty"`
	// DeviceAbsent says why Device is missing.
	DeviceAbsent *MachineAbsent `json:"device_absent,omitempty"`

	// Processor names the processor and counts its cores.
	Processor *MachineProcessor `json:"processor,omitempty"`
	// ProcessorAbsent says why Processor is missing.
	ProcessorAbsent *MachineAbsent `json:"processor_absent,omitempty"`

	// Windows names the Windows that runs on the machine.
	Windows *MachineWindows `json:"windows,omitempty"`
	// WindowsAbsent says why Windows is missing. Its code is
	// MachineAbsentNotSupported on a system that is not Windows.
	WindowsAbsent *MachineAbsent `json:"windows_absent,omitempty"`

	// GPU is the GPU that Spork uses: the device of the NVIDIA tool that
	// reports a memory size. When the tool lists more than one such device,
	// it is the one with the largest memory share, and of two with the same
	// share the one with the lower number. The verdict then says so.
	GPU *MachineGPU `json:"gpu,omitempty"`
	// GPUAbsent says why GPU is missing.
	GPUAbsent *MachineAbsent `json:"gpu_absent,omitempty"`
	// OtherGPUs holds every other device that reports a memory size, in the
	// order of their numbers. Spork does not add their memory to the share.
	// The list is empty on a machine with one GPU, and when GPU is missing.
	OtherGPUs []MachineGPU `json:"other_gpus"`

	// NPU is the device of the NVIDIA tool that reports no memory size and
	// has the word NPU in its name. Of two such devices it is the one with
	// the lower number.
	NPU *MachineListedDevice `json:"npu,omitempty"`
	// NPUAbsent says why NPU is missing. Its code is MachineAbsentNotFound when
	// the tool gave its list and the list has no NPU.
	NPUAbsent *MachineAbsent `json:"npu_absent,omitempty"`
	// OtherDevices holds every device of the NVIDIA tool that is neither a
	// GPU nor the NPU, in the order of their numbers. The list is empty
	// when the tool lists no such device, and when the tool gave no list.
	OtherDevices []MachineListedDevice `json:"other_devices"`

	// Memory is the memory that Windows sees.
	Memory *MachineMemory `json:"memory,omitempty"`
	// MemoryAbsent says why Memory is missing.
	MemoryAbsent *MachineAbsent `json:"memory_absent,omitempty"`

	// PageFiles holds the page file settings and the page files that
	// exist.
	PageFiles *MachinePageFiles `json:"page_files,omitempty"`
	// PageFilesAbsent says why PageFiles is missing.
	PageFilesAbsent *MachineAbsent `json:"page_files_absent,omitempty"`

	// Disks holds the disks that matter to Spork: each disk that holds the
	// home directory of Spork or a models folder of the settings.
	Disks []MachineDisk `json:"disks"`
	// FoldersWithoutDisk holds each of these folders whose disk Spork could
	// not read, with the reason. Every folder is in Disks or in this list.
	FoldersWithoutDisk []MachineFolderWithoutDisk `json:"folders_without_disk"`

	// Verdict says whether the machine is an RTX Spark.
	Verdict MachineVerdict `json:"verdict"`

	// DevicesReadAt is set when the NVIDIA tool did not answer this read in
	// time, and the GPU, the other GPUs, the NPU and the other devices come from
	// an earlier read (D1560). It is the time at which that read began. It is
	// left out when the devices come from this read, and when they are missing.
	DevicesReadAt *time.Time `json:"devices_read_at,omitempty"`

	// ReadAt is the time at which the read of the profile began.
	ReadAt time.Time `json:"read_at"`
}

// MachineAbsent says why a part of a Profile is missing.
type MachineAbsent struct {
	// Code is stable and for programs.
	Code MachineAbsentCode `json:"code"`
	// Message is for people. It says in whole sentences what Spork could
	// not read. Its words can change from version to version.
	Message string `json:"message"`
}

// MachineAbsentCode is the reason why a part of a Profile is missing, for programs.
type MachineAbsentCode string

// The reasons why a part of a Profile is missing.
const (
	// MachineAbsentNotSupported: the part is a fact of Windows, and this system is
	// not Windows.
	MachineAbsentNotSupported MachineAbsentCode = "not_supported"
	// MachineAbsentReadFailed: the system failed or refused the read, or gave a
	// value that cannot be right.
	MachineAbsentReadFailed MachineAbsentCode = "read_failed"
	// MachineAbsentNotFound: the read worked, and the machine has no such thing:
	// no GPU or no NPU in the list of the NVIDIA tool, no name in the
	// firmware, no folder at the path.
	MachineAbsentNotFound MachineAbsentCode = "not_found"
	// MachineAbsentToolMissing: the NVIDIA tool is not on the machine.
	MachineAbsentToolMissing MachineAbsentCode = "tool_missing"
	// MachineAbsentToolFailed: the NVIDIA tool did not start, or it ended with an
	// error.
	MachineAbsentToolFailed MachineAbsentCode = "tool_failed"
	// MachineAbsentTimedOut: the NVIDIA tool did not end in time, or a disk did
	// not answer in time.
	MachineAbsentTimedOut MachineAbsentCode = "timed_out"
	// MachineAbsentBadOutput: the NVIDIA tool printed something that Spork cannot
	// read as its list of devices.
	MachineAbsentBadOutput MachineAbsentCode = "bad_output"
)

// MachineDevice names the machine with the texts that its firmware gives to
// Windows. A text is empty when the firmware gives none. The part is missing
// when all three are empty.
type MachineDevice struct {
	// Maker is the name of the company that made the machine.
	Maker string `json:"maker"`
	// Model is the product name of the machine.
	Model string `json:"model"`
	// FirmwareVersion is the version of the firmware (BIOS or UEFI).
	FirmwareVersion string `json:"firmware_version"`
}

// MachineProcessor names the processor and counts its cores.
type MachineProcessor struct {
	// Name is the name of the processor, as Settings and Task Manager show
	// it. It is empty when Windows holds no name.
	Name string `json:"name"`
	// Cores is the number of processor cores. It does not count logical
	// processors.
	Cores int `json:"cores"`
	// LogicalProcessors is the number of logical processors: the places
	// where Windows can run a thread. It is larger than Cores when a core
	// runs more than one thread at the same time.
	LogicalProcessors int `json:"logical_processors"`
	// CoreClasses divides Cores by efficiency class, the fastest class
	// first. It has one entry when Windows puts every core in one class:
	// Windows then knows no fast and no efficient cores. On Linux on x86-64
	// it has one entry, with every core, because Linux gives no class. On
	// Linux on Arm64 it has one entry for each kind of core that the file
	// names, and one entry when the file names one kind.
	CoreClasses []MachineCoreClass `json:"core_classes"`
}

// MachineCoreClass is the cores of one efficiency class.
type MachineCoreClass struct {
	// EfficiencyClass is the number that Windows gives the class. A core of
	// a higher class is faster and uses more power than a core of a lower
	// class. The number says nothing else.
	EfficiencyClass int `json:"efficiency_class"`
	// Cores is the number of cores of the class.
	Cores int `json:"cores"`
}

// The values of MachineProfile.OS for the two systems that have a name here.
// Another system gives its name in runtime.GOOS.
const (
	MachineOSWindows = "windows"
	MachineOSLinux   = "linux"
)

// MachineLinux holds the facts of Linux that the profile reads. A text is
// empty when Spork cannot read it.
type MachineLinux struct {
	// Distribution is the name of the distribution, such as "Ubuntu". It is
	// the NAME of the file os-release.
	Distribution string `json:"distribution"`
	// Version is the version of the distribution, such as "24.04". It is
	// empty for a distribution that has no version number.
	Version string `json:"version"`
	// Kernel is the version of the kernel, such as "6.8.0". Spork keeps the
	// numbers only: a person can add any text to the name of a kernel.
	Kernel string `json:"kernel"`
	// WSL2 is true when the kernel is the one of WSL2, the Linux of Windows
	// on the computer. Under WSL2, the profile reads no device, and the memory
	// that Linux sees is the memory of the virtual machine.
	WSL2 bool `json:"wsl2"`
}

// MachineMemoryKind says whether the GPU has memory of its own.
type MachineMemoryKind string

// The kinds of memory.
const (
	// MachineMemoryUnified: the CPU and the GPU share one memory.
	MachineMemoryUnified MachineMemoryKind = "unified"
	// MachineMemoryDiscrete: the GPU has memory of its own.
	MachineMemoryDiscrete MachineMemoryKind = "discrete"
	// MachineMemoryUnknown: Spork cannot tell. A machine with no GPU that
	// reports a memory size, an Arm64 machine with a second such GPU, and an
	// Arm64 machine on Linux without WSL2 have this kind.
	MachineMemoryUnknown MachineMemoryKind = "unknown"
)

// The values of MachineWindows.Architecture that have a name. They are the names
// that Go uses, as in the output of "spork version".
const (
	MachineArchARM64 = "arm64"
	MachineArchAMD64 = "amd64"
	MachineArchX86   = "386"
)

// MachineWindows names the Windows that runs on the machine.
type MachineWindows struct {
	// Version is the major and the minor version number, such as "10.0".
	// Windows 10 and Windows 11 both have 10.0. The build tells them apart.
	Version string `json:"version"`
	// Build is the build number, such as 26100.
	Build int `json:"build"`
	// Edition is the edition as Windows names it, such as "Professional".
	// It is empty when Windows holds no such value.
	Edition string `json:"edition"`
	// Architecture is the processor architecture that Windows runs on:
	// ArchARM64, ArchAMD64 or ArchX86, or the number of Windows for an
	// architecture that has no name here, such as "0x01c4". It is not the
	// architecture that Spork was built for: Windows on Arm also runs
	// programs for x64.
	Architecture string `json:"architecture"`
}

// MachineGPU is a device of the NVIDIA tool that reports a memory size.
type MachineGPU struct {
	// Index is the number that the NVIDIA tool gives the device. It can
	// change with a restart or with a new driver. Find a device again by
	// its name.
	Index int `json:"index"`
	// Name is the name of the device, as the driver reports it. It is
	// empty when the tool gives none.
	Name string `json:"name"`
	// DriverVersion is the version of the NVIDIA driver, such as "621.12".
	// It is empty when the tool gives none.
	DriverVersion string `json:"driver_version"`
	// MemoryShareBytes is the memory of the GPU in bytes, as the driver
	// reports it. It is above zero. On an RTX Spark it is the share of the
	// memory of the machine that the firmware gives to the GPU. Windows
	// does not see that share: MachineMemory.VisibleBytes is the rest. On a
	// machine whose GPU has memory of its own, it is that memory.
	MemoryShareBytes int64 `json:"memory_share_bytes"`
}

// MachineListedDevice is a device of the NVIDIA tool that reports no memory size.
type MachineListedDevice struct {
	// Index is the number that the NVIDIA tool gives the device. It can
	// change with a restart or with a new driver.
	Index int `json:"index"`
	// Name is the name of the device, as the driver reports it. It is
	// empty when the tool gives none.
	Name string `json:"name"`
	// DriverVersion is the version of the NVIDIA driver. It is empty when
	// the tool gives none.
	DriverVersion string `json:"driver_version"`
}

// MachineMemory is the memory that Windows sees.
type MachineMemory struct {
	// VisibleBytes is the physical memory that Windows can use, in bytes.
	// It is above zero. On an RTX Spark it does not hold the share of the
	// GPU. Spork does not add the two up: the firmware and the hardware
	// keep more memory than both. Under WSL2 it is the RAM of the virtual
	// machine.
	VisibleBytes int64 `json:"visible_bytes"`
}

// MachinePageFiles holds the page file settings of Windows and the page files that
// exist.
type MachinePageFiles struct {
	// Settings has one entry for each page file that Windows is set to
	// use. It is empty when the machine is set to have no page file.
	// Windows reads the settings when it starts, so they say what was asked
	// for.
	Settings []MachinePageFileSetting `json:"settings"`
	// Existing holds the paths of the page files that Windows uses now. It
	// is empty when Windows runs without a page file.
	Existing []string `json:"existing"`
}

// MachinePageFileSetting is one entry of the page file settings of Windows.
type MachinePageFileSetting struct {
	// Path is the path of the page file, as the setting holds it. Windows
	// writes "?" for the drive letter when it chooses the drive itself.
	Path string `json:"path"`
	// AnyDrive is true when Windows chooses the drive of the page file.
	AnyDrive bool `json:"any_drive"`
	// SystemManaged is true when Windows chooses the size of the page
	// file. Size is then missing.
	SystemManaged bool `json:"system_managed"`
	// Size holds the sizes that the setting gives. It is nil when
	// SystemManaged is true, and never else.
	Size *MachinePageFileSize `json:"size,omitempty"`
}

// MachinePageFileSize holds the two sizes of a page file setting.
type MachinePageFileSize struct {
	// InitialBytes is the size that the page file starts with, in bytes.
	InitialBytes int64 `json:"initial_bytes"`
	// MaximumBytes is the size that the page file can grow to, in bytes.
	MaximumBytes int64 `json:"maximum_bytes"`
}

// MachineDisk is one disk that holds a folder of Spork. A disk is what Windows
// calls a volume: a drive with a letter, or a share.
type MachineDisk struct {
	// Name names the disk: the drive, such as "K:", or the share, such as
	// `\\server\share`. It is the part of the path of a folder that names
	// its volume.
	Name string `json:"name"`
	// FreeBytes is the free space that the user of Spork can use, in
	// bytes. It can be zero: the disk is then full.
	FreeBytes int64 `json:"free_bytes"`
	// TotalBytes is the size of the disk for that user, in bytes. It is
	// above zero.
	TotalBytes int64 `json:"total_bytes"`
	// Folders holds the folders of Spork on the disk. It has one entry at
	// least.
	Folders []MachineDiskFolder `json:"folders"`
}

// MachineDiskFolder is a folder of Spork on a disk.
type MachineDiskFolder struct {
	// Role says what Spork keeps in the folder.
	Role MachineFolderRole `json:"role"`
	// Path is the path of the folder, as the settings of Spork hold it.
	Path string `json:"path"`
}

// MachineFolderWithoutDisk is a folder of Spork whose disk Spork could not read.
type MachineFolderWithoutDisk struct {
	// Role says what Spork keeps in the folder.
	Role MachineFolderRole `json:"role"`
	// Path is the path of the folder, as the settings of Spork hold it.
	Path string `json:"path"`
	// Absent says why the disk is missing. Its code is MachineAbsentNotFound for a
	// folder that does not exist.
	Absent MachineAbsent `json:"absent"`
}

// MachineFolderRole says what Spork keeps in a folder.
type MachineFolderRole string

// The roles of a folder.
const (
	// MachineFolderHome is the home directory of Spork.
	MachineFolderHome MachineFolderRole = "home"
	// MachineFolderModels is the models folder that Spork manages and downloads
	// into.
	MachineFolderModels MachineFolderRole = "models"
	// MachineFolderExtraModels is another folder that Spork reads models from.
	MachineFolderExtraModels MachineFolderRole = "extra_models"
)

// MachineVerdict says what kind of machine this is, and why.
//
// The verdict is information for the workbench and for Doctor. It switches
// nothing off: Spork runs on a machine that is not an RTX Spark, and makes
// no promise about it. Basalt on `rtx_linux` needs a Blackwell GPU.
type MachineVerdict struct {
	// Kind is the verdict.
	Kind MachineVerdictKind `json:"kind"`
	// Reason is for people. It says in whole sentences why the machine got
	// this verdict. For VerdictNotSpark and VerdictUnknown it names the first thing that is
	// missing. When the machine has more than one GPU, it names the one
	// that Spork uses.
	Reason string `json:"reason"`
}

// MachineVerdictKind is the verdict about the machine.
type MachineVerdictKind string

// The six verdicts.
const (
	// MachineVerdictSpark: Windows on Arm with an NVIDIA GPU that reports a memory
	// share, on a device on which the field notes were confirmed. No other
	// kind of machine has that pair today.
	MachineVerdictSpark MachineVerdictKind = "spark"
	// MachineVerdictSparkUntested: the same pair, on a device that is not in the
	// list of confirmed devices. A check or a rule of Spork may not fit it.
	MachineVerdictSparkUntested MachineVerdictKind = "spark_untested"
	// MachineVerdictRTXLinux: Linux on x86-64 with an NVIDIA RTX GPU. It is
	// not an RTX Spark. Basalt there needs a Blackwell GPU.
	MachineVerdictRTXLinux MachineVerdictKind = "rtx_linux"
	// MachineVerdictSparkWSL2: Linux on Arm64 under WSL2, with an NVIDIA GPU
	// whose name says RTX Spark. The RAM of the profile is then the RAM of the
	// virtual machine, and not the RAM that Windows sees.
	MachineVerdictSparkWSL2 MachineVerdictKind = "spark_wsl2"
	// MachineVerdictNotSpark: Spork read the facts, and they say that this is
	// not an RTX Spark.
	MachineVerdictNotSpark MachineVerdictKind = "not_spark"
	// MachineVerdictUnknown: Spork could not find out. A fact that the
	// verdict needs is missing: the NVIDIA tool is not there, failed or did
	// not answer in time, or Windows could not be read. The reason says
	// which. Never treat this as "not an RTX Spark".
	MachineVerdictUnknown MachineVerdictKind = "unknown"
)
