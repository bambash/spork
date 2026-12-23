package winsys

import "strconv"

// The folders of the proc and cgroup file systems on Linux.
const (
	linuxProcRoot   = "/proc"
	linuxCgroupRoot = "/sys/fs/cgroup"
)

// Memory returns the memory counters of Linux, read from the proc file system
// of the system. The counters are for the whole system. Under WSL2 they are
// those of the virtual machine. It also returns the memory limit of the control
// group of this process, when one is set and Spork can read it.
func Memory() (MemoryStatus, error) {
	return memoryFromProc(linuxProcRoot, linuxCgroupRoot, "self")
}

// MemoryFor is Memory with the memory limit of the process pid, for a process
// of this person. The counters of the system are the same.
func MemoryFor(pid int) (MemoryStatus, error) {
	return memoryFromProc(linuxProcRoot, linuxCgroupRoot, strconv.Itoa(pid))
}
