//go:build !windows

package winsys

// GPUProcessMemories returns ErrUnsupported. The GPU counters of Windows do
// not exist on this system.
func GPUProcessMemories() ([]GPUProcessMemory, error) {
	return nil, ErrUnsupported
}

// WorkingSetBytes returns ErrUnsupported.
func (p *Process) WorkingSetBytes() (uint64, error) {
	return 0, ErrUnsupported
}
