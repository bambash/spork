package machine

import "github.com/bambash/spork/internal/api/apitypes"

// The types of the profile are the wire types of the admin API. The route
// sends a Profile as it is, so the workbench sees every part, every reason
// and every unit exactly as the Go code does, and no copy can drift from
// the original. The types and their comments are in package apitypes, which
// also holds the code that makes the TypeScript types from them. The names
// here are the names that the rest of this package and its callers use.

type (
	// Profile is apitypes.MachineProfile.
	Profile = apitypes.MachineProfile
	// AbsentCode is apitypes.MachineAbsentCode.
	AbsentCode = apitypes.MachineAbsentCode
	// Absent is apitypes.MachineAbsent.
	Absent = apitypes.MachineAbsent
	// Device is apitypes.MachineDevice.
	Device = apitypes.MachineDevice
	// Processor is apitypes.MachineProcessor.
	Processor = apitypes.MachineProcessor
	// CoreClass is apitypes.MachineCoreClass.
	CoreClass = apitypes.MachineCoreClass
	// Windows is apitypes.MachineWindows.
	Windows = apitypes.MachineWindows
	// Linux is apitypes.MachineLinux.
	Linux = apitypes.MachineLinux
	// MemoryKind is apitypes.MachineMemoryKind.
	MemoryKind = apitypes.MachineMemoryKind
	// GPU is apitypes.MachineGPU.
	GPU = apitypes.MachineGPU
	// ListedDevice is apitypes.MachineListedDevice.
	ListedDevice = apitypes.MachineListedDevice
	// Memory is apitypes.MachineMemory.
	Memory = apitypes.MachineMemory
	// PageFiles is apitypes.MachinePageFiles.
	PageFiles = apitypes.MachinePageFiles
	// PageFileSetting is apitypes.MachinePageFileSetting.
	PageFileSetting = apitypes.MachinePageFileSetting
	// PageFileSize is apitypes.MachinePageFileSize.
	PageFileSize = apitypes.MachinePageFileSize
	// Disk is apitypes.MachineDisk.
	Disk = apitypes.MachineDisk
	// DiskFolder is apitypes.MachineDiskFolder.
	DiskFolder = apitypes.MachineDiskFolder
	// FolderWithoutDisk is apitypes.MachineFolderWithoutDisk.
	FolderWithoutDisk = apitypes.MachineFolderWithoutDisk
	// FolderRole is apitypes.MachineFolderRole.
	FolderRole = apitypes.MachineFolderRole
	// Verdict is apitypes.MachineVerdict.
	Verdict = apitypes.MachineVerdict
	// VerdictKind is apitypes.MachineVerdictKind.
	VerdictKind = apitypes.MachineVerdictKind
)

// The values of the types above.
const (
	AbsentNotSupported   = apitypes.MachineAbsentNotSupported
	AbsentReadFailed     = apitypes.MachineAbsentReadFailed
	AbsentNotFound       = apitypes.MachineAbsentNotFound
	AbsentToolMissing    = apitypes.MachineAbsentToolMissing
	AbsentToolFailed     = apitypes.MachineAbsentToolFailed
	AbsentTimedOut       = apitypes.MachineAbsentTimedOut
	AbsentBadOutput      = apitypes.MachineAbsentBadOutput
	ArchARM64            = apitypes.MachineArchARM64
	ArchAMD64            = apitypes.MachineArchAMD64
	ArchX86              = apitypes.MachineArchX86
	FolderHome           = apitypes.MachineFolderHome
	FolderModels         = apitypes.MachineFolderModels
	FolderExtraModels    = apitypes.MachineFolderExtraModels
	VerdictSpark         = apitypes.MachineVerdictSpark
	VerdictSparkUntested = apitypes.MachineVerdictSparkUntested
	VerdictNotSpark      = apitypes.MachineVerdictNotSpark
	VerdictUnknown       = apitypes.MachineVerdictUnknown
	OSWindows            = apitypes.MachineOSWindows
	OSLinux              = apitypes.MachineOSLinux
	MemoryUnified        = apitypes.MachineMemoryUnified
	MemoryDiscrete       = apitypes.MachineMemoryDiscrete
	MemoryKindUnknown    = apitypes.MachineMemoryUnknown
)
