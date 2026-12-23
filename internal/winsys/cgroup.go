package winsys

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// The files of a control group, version 2, that hold its memory numbers.
const (
	cgroupMemoryMax     = "memory.max"
	cgroupMemoryCurrent = "memory.current"
	cgroupMemoryStat    = "memory.stat"
)

// errCgroupV1 says that the process is in a control group of version 1. Spork
// reads no memory limit there.
var errCgroupV1 = errors.New("the control group is version 1, and Spork reads no limit of it")

// cgroupStat holds the counters of memory.stat that the free memory of a group
// uses. A counter that the file does not hold is zero, which keeps the free
// memory low.
type cgroupStat struct {
	file          uint64
	shmem         uint64
	inactiveFile  uint64
	fileDirty     uint64
	fileWriteback uint64
}

// readMemoryLimit reads the memory limits that hold for a process: the limit
// of its control group and of each parent up to the root. procRoot and
// cgroupRoot are the folders of the proc file system and of the cgroup file
// system, and pid is a number or "self". It reads cgroup v2 only. It writes
// nothing.
//
// It returns the smallest limit and the smallest free memory of the groups
// that have a limit. A limit of zero counts as no limit. A group whose
// memory.max cannot be read has no limit. When only the use of a group cannot
// be read, its limit still counts, and the available memory is the limit. The
// error is for a process that has no version 2 line, and for a number that
// does not parse. The error names a file, never the content of a file or the
// path of a group.
func readMemoryLimit(procRoot, cgroupRoot, pid string) (limit, available uint64, err error) {
	text, err := os.ReadFile(filepath.Join(procRoot, pid, "cgroup"))
	if err != nil {
		return 0, 0, fmt.Errorf("read the control group of the process: %w", err)
	}
	group, err := cgroupV2Path(string(text))
	if err != nil {
		return 0, 0, err
	}
	found := false
	for _, folder := range groupFolders(cgroupRoot, group) {
		folderLimit, folderAvailable, ok, err := readFolderLimit(folder)
		if err != nil {
			return 0, 0, err
		}
		if !ok {
			continue
		}
		if !found || folderLimit < limit {
			limit = folderLimit
		}
		if !found || folderAvailable < available {
			available = folderAvailable
		}
		found = true
	}
	return limit, available, nil
}

// cgroupV2Path returns the path of the version 2 group in the text of
// /proc/self/cgroup. It is the line that starts with "0::". A line whose
// controllers hold "memory" means version 1, and the error is errCgroupV1.
func cgroupV2Path(text string) (string, error) {
	group, found := "", false
	for _, line := range strings.Split(text, "\n") {
		fields := strings.SplitN(strings.TrimRight(line, "\r"), ":", 3)
		if len(fields) != 3 {
			continue
		}
		for _, controller := range strings.Split(fields[1], ",") {
			if controller == "memory" {
				return "", errCgroupV1
			}
		}
		if fields[0] == "0" && fields[1] == "" {
			group, found = fields[2], true
		}
	}
	if !found {
		return "", errors.New("the control group has no line of version 2")
	}
	return group, nil
}

// groupFolders returns the folders of a group and of its parents: the group
// first and cgroupRoot last. The path is cleaned first, so no part of it can
// leave cgroupRoot. A folder that does not exist has no memory files, so it
// has no limit.
func groupFolders(cgroupRoot, group string) []string {
	rest := strings.Trim(path.Clean("/"+group), "/")
	var parts []string
	if rest != "" {
		parts = strings.Split(rest, "/")
	}
	folders := make([]string, 0, len(parts)+1)
	for depth := len(parts); depth >= 0; depth-- {
		folders = append(folders, filepath.Join(cgroupRoot, filepath.Join(parts[:depth]...)))
	}
	return folders
}

// readFolderLimit reads the limit of one group and its free memory. ok is
// false when the group has no limit that Spork knows: the file memory.max is
// missing, cannot be read or says max, or it says zero. When memory.max is a
// limit, ok is true even if the use of the group cannot be read: the limit
// then bounds the available memory too, so the free memory is the limit. The
// error is for a number that does not parse.
func readFolderLimit(folder string) (limit, available uint64, ok bool, err error) {
	value, ok := readFile(folder, cgroupMemoryMax)
	if !ok || value == "max" {
		return 0, 0, false, nil
	}
	limit, err = parseCgroupNumber(cgroupMemoryMax, value)
	if err != nil || limit == 0 {
		return 0, 0, false, err
	}
	currentText, ok := readFile(folder, cgroupMemoryCurrent)
	if !ok {
		return limit, limit, true, nil
	}
	current, err := parseCgroupNumber(cgroupMemoryCurrent, currentText)
	if err != nil {
		return 0, 0, false, err
	}
	statText, ok := readFile(folder, cgroupMemoryStat)
	if !ok {
		return limit, limit, true, nil
	}
	stat, err := parseCgroupStat(statText)
	if err != nil {
		return 0, 0, false, err
	}
	return limit, freeUnderLimit(limit, current, stat), true, nil
}

// readFile returns the text of a file of a group, without its ends of line
// and spaces. ok is false when the file is missing or cannot be read.
func readFile(folder, name string) (text string, ok bool) {
	data, err := os.ReadFile(filepath.Join(folder, name))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(data)), true
}

// freeUnderLimit returns the memory that a group can still take under its
// limit. Clean file cache counts as free, because the kernel can take it back.
// Shared memory does not count, because it is locked. Dirty and written-back
// pages do not count either. The result keeps back a part of the cache, as
// Basalt does, so both read the same number.
func freeUnderLimit(limit, current uint64, stat cgroupStat) uint64 {
	cache := max(subtract(stat.file, stat.shmem), stat.inactiveFile)
	reclaimable := min(cache, current)
	reclaimable = subtract(reclaimable, stat.fileDirty)
	reclaimable = subtract(reclaimable, stat.fileWriteback)
	free := subtract(limit, subtract(current, reclaimable))
	return subtract(free, min(reclaimable/2, limit/64))
}

// subtract returns a less b, and zero when b is the larger.
func subtract(a, b uint64) uint64 {
	if b >= a {
		return 0
	}
	return a - b
}

// parseCgroupNumber reads a number of bytes from a file of a group. The error
// names the file and not the text.
func parseCgroupNumber(file, text string) (uint64, error) {
	value, err := strconv.ParseUint(text, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("read %s: the value is not a number of bytes", file)
	}
	return value, nil
}

// parseCgroupStat reads memory.stat. Each line holds a name and a number of
// bytes. A line of another name is skipped.
func parseCgroupStat(text string) (cgroupStat, error) {
	var stat cgroupStat
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		var target *uint64
		switch fields[0] {
		case "file":
			target = &stat.file
		case "shmem":
			target = &stat.shmem
		case "inactive_file":
			target = &stat.inactiveFile
		case "file_dirty":
			target = &stat.fileDirty
		case "file_writeback":
			target = &stat.fileWriteback
		default:
			continue
		}
		value, err := parseCgroupNumber(cgroupMemoryStat, fields[1])
		if err != nil {
			return cgroupStat{}, err
		}
		*target = value
	}
	return stat, nil
}
