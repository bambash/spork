package winsys

// The signature of every exported function and method of the job object
// bindings. This file has no build constraint, so the same signatures are
// checked against the Windows code and against the code for other systems.
// A change of a parameter or a result fails the build of both.
var (
	_ func(string) (*Job, error)          = CreateJob
	_ func(string) (*Job, error)          = OpenJob
	_ func(string) bool                   = ValidJobName
	_ func(*Job, uint32) error            = (*Job).Assign
	_ func(*Job, *Process) (bool, error)  = (*Job).Contains
	_ func(*Job) ([]uint32, error)        = (*Job).ProcessIDs
	_ func(*Job) (int, error)             = (*Job).ActiveProcesses
	_ func(*Job) (uintptr, func(), error) = (*Job).InheritableHandle
	_ func(*Job, uint32) error            = (*Job).Terminate
	_ func(*Job) error                    = (*Job).Close
)
