//go:build !windows

package winsys

// ProcessorName returns ErrUnsupported.
func ProcessorName() (string, error) {
	return "", ErrUnsupported
}

// ProcessorCores returns ErrUnsupported.
func ProcessorCores() (CoreCounts, error) {
	return CoreCounts{}, ErrUnsupported
}

// ProcessorArchitecture returns ErrUnsupported.
func ProcessorArchitecture() (Architecture, error) {
	return 0, ErrUnsupported
}
