package machine

import "errors"

// SystemFile names one file of Linux that the profile reads. The list is
// closed: no caller can ask for a file that holds a serial number or a name.
type SystemFile int

const (
	// FileOSRelease is the file that names the distribution.
	FileOSRelease SystemFile = iota
	// FileCPUInfo is the file that lists the logical processors.
	FileCPUInfo
	// FileProductName is the file that holds the product name of the device.
	FileProductName
	// FileProductVendor is the file that holds the maker of the device.
	FileProductVendor
	// FileKernelRelease is the file that holds the version of the kernel.
	FileKernelRelease
	// FileMountInfo is the table of the mounts of the system. Spork reads it
	// for one fact only: whether a model folder is on a Windows drive.
	FileMountInfo
)

// SystemFiles reads the files of Linux. SystemDeps gives the real ones. A
// test gives recorded texts.
type SystemFiles interface {
	// ReadFile returns the content of a file. The error is fs.ErrNotExist when
	// the file is missing, and ErrFileTooLarge when it is over its limit. No
	// other error holds a path.
	ReadFile(file SystemFile) ([]byte, error)
}

// ErrFileTooLarge is the error of a file that is over its limit. Spork never
// reads a part of such a file.
var ErrFileTooLarge = errors.New("machine: the file is larger than Spork reads")
