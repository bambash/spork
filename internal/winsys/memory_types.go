package winsys

import (
	"fmt"
	"math/bits"
	"strconv"
	"strings"
)

// MemoryStatus holds the memory counters of Windows. Every size is in bytes.
// On Linux the fields hold the counters of /proc/meminfo: MemTotal,
// MemAvailable, Committed_AS and CommitLimit.
type MemoryStatus struct {
	// PhysicalTotalBytes is the physical memory that Windows can use. It
	// does not hold memory that the firmware keeps away from Windows.
	PhysicalTotalBytes uint64
	// PhysicalAvailableBytes is the physical memory that Windows can give
	// out at once, without writing anything to disk first.
	PhysicalAvailableBytes uint64
	// CommitChargeBytes is the memory that all processes and Windows have
	// committed.
	CommitChargeBytes uint64
	// CommitLimitBytes is the most that can be committed without making a
	// page file larger: physical memory plus the page files at their
	// current size.
	CommitLimitBytes uint64
	// Linux holds what only Linux reports. It is nil on Windows.
	Linux *LinuxMemory
}

// LinuxMemory holds the memory facts of a Linux system that Windows does not
// have. Sizes are in bytes.
type LinuxMemory struct {
	// SwapTotalBytes and SwapFreeBytes are the size and the free part of the swap.
	SwapTotalBytes uint64
	SwapFreeBytes  uint64
	// CommitEnforced says the system can refuse memory above the commit limit.
	// It is false only when the overcommit mode was read and is 0 or 1. The
	// commit numbers never hold the memory of a separate GPU.
	CommitEnforced bool
	// CommitStrict says that the overcommit mode was read and is 2, so the
	// system refuses memory above the commit limit. It is false when the
	// mode could not be read.
	CommitStrict bool
	// LimitRead says that the limit of the control group could be read. It is
	// false on cgroup v1.
	LimitRead bool
	// LimitBytes is the smallest memory.max of the control group and its
	// parents. It is 0 without a limit.
	LimitBytes uint64
	// LimitAvailableBytes is the memory that the group can still take under
	// its limits. Clean file cache counts as free. It means nothing when
	// LimitBytes is 0.
	LimitAvailableBytes uint64
}

// PageFileSetting is one entry of the page file settings of Windows.
type PageFileSetting struct {
	// Path is the path of the page file, as the setting holds it. Windows
	// writes "?" for the drive letter when it chooses the drive itself.
	Path string
	// InitialBytes is the size that the page file starts with, in bytes.
	// Windows holds the size in megabytes of 1,048,576 bytes.
	InitialBytes uint64
	// MaximumBytes is the size that the page file can grow to, in bytes.
	MaximumBytes uint64
}

// SystemManaged reports whether Windows chooses the size of the page file.
// That is the case when the setting gives no sizes, or zero for both.
func (s PageFileSetting) SystemManaged() bool {
	return s.InitialBytes == 0 && s.MaximumBytes == 0
}

// AnyDrive reports whether Windows chooses the drive of the page file.
func (s PageFileSetting) AnyDrive() bool {
	return strings.HasPrefix(s.Path, `?:`)
}

// bytesPerMegabyte is the unit of the sizes in the page file settings.
const bytesPerMegabyte = 1 << 20

// parsePagingFiles reads the entries of the PagingFiles registry value. It
// skips an entry that is blank: a value without a page file can hold one
// empty text, and an entry without a path is not a page file.
func parsePagingFiles(entries []string) ([]PageFileSetting, error) {
	settings := make([]PageFileSetting, 0, len(entries))
	for _, entry := range entries {
		if isBlank(entry) {
			continue
		}
		setting, err := parsePagingFile(entry)
		if err != nil {
			return nil, err
		}
		settings = append(settings, setting)
	}
	return settings, nil
}

// isBlank reports whether an entry of a registry list holds no text, or
// spaces only.
func isBlank(entry string) bool {
	return strings.TrimSpace(entry) == ""
}

// parsePagingFile reads one entry of the PagingFiles registry value. An
// entry is a path, or a path and two sizes in megabytes: the initial size
// and the maximum size. A path can hold spaces, so the sizes are read from
// the end: when the last two fields are not both numbers, the whole entry is
// the path.
func parsePagingFile(entry string) (PageFileSetting, error) {
	entry = strings.TrimSpace(entry)
	rest, maximumText, found := cutLastField(entry)
	if !found {
		return PageFileSetting{Path: entry}, nil
	}
	path, initialText, found := cutLastField(rest)
	if !found || !isDigits(initialText) || !isDigits(maximumText) {
		return PageFileSetting{Path: entry}, nil
	}
	initial, err := megabytesToBytes(initialText)
	if err != nil {
		return PageFileSetting{}, fmt.Errorf("parse page file setting %q: initial size: %w", entry, err)
	}
	maximum, err := megabytesToBytes(maximumText)
	if err != nil {
		return PageFileSetting{}, fmt.Errorf("parse page file setting %q: maximum size: %w", entry, err)
	}
	return PageFileSetting{Path: path, InitialBytes: initial, MaximumBytes: maximum}, nil
}

// cutLastField splits text at its last space. It returns the part before
// that space, without the spaces at its end, and the field after it. The
// result is false when text holds no space.
func cutLastField(text string) (before, field string, found bool) {
	index := strings.LastIndexByte(text, ' ')
	if index < 0 {
		return text, "", false
	}
	return strings.TrimRight(text[:index], " "), text[index+1:], true
}

// isDigits reports whether text is a number that is written with decimal
// digits only.
func isDigits(text string) bool {
	if text == "" {
		return false
	}
	for _, char := range text {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

// megabytesToBytes reads a size in megabytes and returns it in bytes.
func megabytesToBytes(text string) (uint64, error) {
	megabytes, err := strconv.ParseUint(text, 10, 64)
	if err != nil {
		return 0, err
	}
	size, ok := multiply(megabytes, bytesPerMegabyte)
	if !ok {
		return 0, fmt.Errorf("%s megabytes is more than a 64-bit number of bytes", text)
	}
	return size, nil
}

// multiply returns a times b, and false when the product does not fit in 64
// bits.
func multiply(a, b uint64) (uint64, bool) {
	high, low := bits.Mul64(a, b)
	return low, high == 0
}

// win32Paths reads the entries of the ExistingPageFiles registry value. It
// skips an entry that is blank, as parsePagingFiles does.
func win32Paths(entries []string) []string {
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		if isBlank(entry) {
			continue
		}
		paths = append(paths, win32Path(entry))
	}
	return paths
}

// win32Path turns the path of an existing page file into the form that
// programs use. Windows records these paths in the form of the kernel,
// which starts with `\??\`.
func win32Path(kernelPath string) string {
	return strings.TrimPrefix(kernelPath, `\??\`)
}
