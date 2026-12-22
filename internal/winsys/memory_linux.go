package winsys

// Memory returns the memory counters of Linux, read from the proc file system
// of the system. The counters are for the whole system. Under WSL2 they are
// those of the virtual machine.
func Memory() (MemoryStatus, error) {
	return memoryFromProc("/proc")
}
