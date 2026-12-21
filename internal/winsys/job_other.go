//go:build !windows

package winsys

// Job stands for an open job handle. No value of this type exists on this
// system, because CreateJob and OpenJob always fail.
//
// A method that is called on a nil *Job returns ErrNilHandle, as it does on
// Windows.
type Job struct{}

// CreateJob returns ErrUnsupported.
func CreateJob(name string) (*Job, error) {
	return nil, ErrUnsupported
}

// OpenJob returns ErrUnsupported.
func OpenJob(name string) (*Job, error) {
	return nil, ErrUnsupported
}

// Assign returns ErrUnsupported.
func (j *Job) Assign(pid uint32) error {
	if j == nil {
		return nilHandle("assign a process to the job")
	}
	return ErrUnsupported
}

// Contains returns ErrUnsupported.
func (j *Job) Contains(p *Process) (bool, error) {
	if j == nil || p == nil {
		return false, nilHandle("check the job of a process")
	}
	return false, ErrUnsupported
}

// ProcessIDs returns ErrUnsupported.
func (j *Job) ProcessIDs() ([]uint32, error) {
	if j == nil {
		return nil, nilHandle("list the processes of the job")
	}
	return nil, ErrUnsupported
}

// ActiveProcesses returns ErrUnsupported.
func (j *Job) ActiveProcesses() (int, error) {
	if j == nil {
		return 0, nilHandle("count the processes of the job")
	}
	return 0, ErrUnsupported
}

// InheritableHandle returns ErrUnsupported and a function that does nothing.
func (j *Job) InheritableHandle() (uintptr, func(), error) {
	if j == nil {
		return 0, func() {}, nilHandle("duplicate the job handle")
	}
	return 0, func() {}, ErrUnsupported
}

// Terminate returns ErrUnsupported.
func (j *Job) Terminate(exitCode uint32) error {
	if j == nil {
		return nilHandle("terminate the job")
	}
	return ErrUnsupported
}

// Close returns ErrUnsupported.
func (j *Job) Close() error {
	if j == nil {
		return nilHandle("close the job")
	}
	return ErrUnsupported
}
