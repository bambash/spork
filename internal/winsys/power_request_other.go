//go:build !windows

package winsys

// PowerRequest stands for an open power request. CreatePowerRequest always
// fails on this system, so it returns no value of this type.
//
// A method that is called on a nil *PowerRequest returns ErrNilHandle, as it
// does on Windows.
type PowerRequest struct{}

// CreatePowerRequest returns ErrUnsupported.
func CreatePowerRequest(reason string) (*PowerRequest, error) {
	return nil, ErrUnsupported
}

// Set returns ErrUnsupported.
func (r *PowerRequest) Set(kind PowerRequestType) error {
	if r == nil {
		return nilHandle("set power request")
	}
	return ErrUnsupported
}

// Clear returns ErrUnsupported.
func (r *PowerRequest) Clear(kind PowerRequestType) error {
	if r == nil {
		return nilHandle("clear power request")
	}
	return ErrUnsupported
}

// Close returns ErrUnsupported.
func (r *PowerRequest) Close() error {
	if r == nil {
		return nilHandle("close power request")
	}
	return ErrUnsupported
}
