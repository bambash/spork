package winsys

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// meminfoFile and overcommitFile are the files under the proc file system
// that hold the memory counters and the overcommit mode.
const (
	meminfoFile    = "meminfo"
	overcommitFile = "sys/vm/overcommit_memory"
)

// meminfoField is one counter of /proc/meminfo that Spork reads.
type meminfoField struct {
	name string
	// seen says the field was read. A parser that left a field out would
	// hold a zero, so it checks this flag before it uses the value.
	seen  bool
	value uint64
}

// parseMeminfo reads the text of /proc/meminfo. It reads six fields, and each
// is required. A line of another field, or a line without a colon, is skipped,
// because the kernel adds fields. A line of a wanted field that is not a
// number with the unit kB is an error. The error names the field, never the
// content of the line.
func parseMeminfo(text string) (MemoryStatus, error) {
	fields := []*meminfoField{
		{name: "MemTotal"}, {name: "MemAvailable"},
		{name: "SwapTotal"}, {name: "SwapFree"},
		{name: "CommitLimit"}, {name: "Committed_AS"},
	}
	byName := make(map[string]*meminfoField, len(fields))
	for _, field := range fields {
		byName[field.name] = field
	}
	for _, line := range strings.Split(text, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		field, wanted := byName[name]
		if !wanted {
			continue
		}
		if field.seen {
			return MemoryStatus{}, fmt.Errorf("the field %s occurs twice", name)
		}
		value, err := meminfoValue(rest)
		if err != nil {
			return MemoryStatus{}, fmt.Errorf("the field %s: %w", name, err)
		}
		field.seen, field.value = true, value
	}
	for _, field := range fields {
		if !field.seen {
			return MemoryStatus{}, fmt.Errorf("the field %s is missing", field.name)
		}
	}
	total := byName["MemTotal"].value
	available := byName["MemAvailable"].value
	if total == 0 {
		return MemoryStatus{}, errors.New("the field MemTotal is zero")
	}
	if available > total {
		return MemoryStatus{}, errors.New("the field MemAvailable is more than the field MemTotal")
	}
	return MemoryStatus{
		PhysicalTotalBytes:     total,
		PhysicalAvailableBytes: available,
		CommitChargeBytes:      byName["Committed_AS"].value,
		CommitLimitBytes:       byName["CommitLimit"].value,
		Linux: &LinuxMemory{
			SwapTotalBytes: byName["SwapTotal"].value,
			SwapFreeBytes:  byName["SwapFree"].value,
			CommitEnforced: true,
		},
	}, nil
}

// meminfoValue reads the value of a line of /proc/meminfo, which is a number
// and the unit kB, such as " 32768000 kB". The unit is 1,024 bytes. The error
// does not hold the text of the value.
func meminfoValue(rest string) (uint64, error) {
	parts := strings.Fields(rest)
	if len(parts) != 2 || !isDigits(parts[0]) || parts[1] != "kB" {
		return 0, errors.New("the value is not a number of kB")
	}
	kilobytes, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil {
		return 0, errors.New("the value is too large")
	}
	bytes, ok := multiply(kilobytes, 1024)
	if !ok {
		return 0, errors.New("the value is too large")
	}
	return bytes, nil
}

// commitEnforced reads the text of the overcommit_memory setting. Only 0 and 1
// say that the limit is not enforced. Any other text counts as enforced.
func commitEnforced(text string) bool {
	switch strings.TrimSpace(text) {
	case "0", "1":
		return false
	}
	return true
}

// memoryFromProc reads the memory of a Linux system from a proc file system
// that the folder procRoot holds, and the memory limit of the process pid from
// the cgroup file system at cgroupRoot. A failed read of the overcommit mode or
// of the limit is no error: the commit limit then counts as enforced, and
// LimitRead is false, so the caller does not leave out a limit that it cannot
// tell. A limit at or above the RAM of the system is no limit.
func memoryFromProc(procRoot, cgroupRoot, pid string) (MemoryStatus, error) {
	text, err := os.ReadFile(filepath.Join(procRoot, meminfoFile))
	if err != nil {
		return MemoryStatus{}, fmt.Errorf("read memory status: %w", err)
	}
	status, err := parseMeminfo(string(text))
	if err != nil {
		return MemoryStatus{}, fmt.Errorf("read memory status: /proc/meminfo: %w", err)
	}
	if mode, err := os.ReadFile(filepath.Join(procRoot, overcommitFile)); err == nil {
		status.Linux.CommitEnforced = commitEnforced(string(mode))
		status.Linux.CommitStrict = strings.TrimSpace(string(mode)) == "2"
	}
	limit, available, err := readMemoryLimit(procRoot, cgroupRoot, pid)
	if err == nil {
		status.Linux.LimitRead = true
		if limit > 0 && limit < status.PhysicalTotalBytes {
			status.Linux.LimitBytes = limit
			status.Linux.LimitAvailableBytes = available
		}
	}
	return status, nil
}
