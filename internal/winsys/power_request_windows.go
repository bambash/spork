package winsys

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procPowerCreateRequest = kernel32.NewProc("PowerCreateRequest")
	procPowerSetRequest    = kernel32.NewProc("PowerSetRequest")
	procPowerClearRequest  = kernel32.NewProc("PowerClearRequest")
)

// Values of the REASON_CONTEXT structure: its version, and the flag that
// says that the structure holds a simple reason string.
const (
	powerRequestContextVersion      = 0
	powerRequestContextSimpleString = 0x1
)

// reasonContext is the REASON_CONTEXT structure, in the form that holds a
// simple reason string. The structure ends in a union. The other member of
// the union names a string resource with a module handle, two 32-bit numbers
// and a pointer. The blank fields give the union that size.
type reasonContext struct {
	version            uint32
	flags              uint32
	simpleReasonString *uint16
	_                  [2]uint32
	_                  uintptr
}

// The size of REASON_CONTEXT in the Windows header: 32 bytes on a 64-bit
// system. The package does not compile when reasonContext has another size,
// because one of the two array lengths is negative then.
const reasonContextSize = 4*4 + 2*unsafe.Sizeof(uintptr(0))

var (
	_ [unsafe.Sizeof(reasonContext{}) - reasonContextSize]struct{}
	_ [reasonContextSize - unsafe.Sizeof(reasonContext{})]struct{}
)

// PowerRequest is an open power request: an object of Windows that keeps the
// display on, the system awake, or both, for as long as its owner says. Call
// Close when the request is not needed any more.
//
// While a request of a type is set, "powercfg /requests" lists it with the
// program of the calling process and the reason text.
//
// A method that is called on a nil *PowerRequest returns ErrNilHandle.
type PowerRequest struct {
	handle windows.Handle
}

// CreatePowerRequest creates a power request. The new request keeps nothing
// on until Set is called. reason is the text that Windows shows for the
// request. Windows copies it, and does not translate it.
func CreatePowerRequest(reason string) (*PowerRequest, error) {
	text, err := windows.UTF16PtrFromString(reason)
	if err != nil {
		return nil, fmt.Errorf("create power request: reason text: %w", err)
	}
	if err := findProcs(procPowerCreateRequest); err != nil {
		return nil, fmt.Errorf("create power request: %w", err)
	}
	context := reasonContext{
		version:            powerRequestContextVersion,
		flags:              powerRequestContextSimpleString,
		simpleReasonString: text,
	}
	result, _, callErr := procPowerCreateRequest.Call(uintptr(unsafe.Pointer(&context)))
	handle := windows.Handle(result)
	if handle == 0 || handle == windows.InvalidHandle {
		return nil, fmt.Errorf("create power request: PowerCreateRequest: %w", lastError(callErr))
	}
	return &PowerRequest{handle: handle}, nil
}

// Set turns on one type of the request. Windows counts the calls for each
// type: the type stays on until Clear has been called as often as Set.
//
// Windows documents two limits. It ends every request when the user puts the
// system to sleep with the power button, the lid or the Start menu. On a
// Modern Standby system that runs on battery, it ends a system-required
// request 5 minutes after the sleep timeout has passed.
func (r *PowerRequest) Set(kind PowerRequestType) error {
	if r == nil {
		return nilHandle("set power request")
	}
	if err := callBool(procPowerSetRequest, uintptr(r.handle), uintptr(kind)); err != nil {
		return fmt.Errorf("set power request: PowerSetRequest: %w", err)
	}
	return nil
}

// Clear takes back one Set of the given type.
func (r *PowerRequest) Clear(kind PowerRequestType) error {
	if r == nil {
		return nilHandle("clear power request")
	}
	if err := callBool(procPowerClearRequest, uintptr(r.handle), uintptr(kind)); err != nil {
		return fmt.Errorf("clear power request: PowerClearRequest: %w", err)
	}
	return nil
}

// Close closes the request. Every type that is still set ends with it. A
// second call does nothing.
func (r *PowerRequest) Close() error {
	if r == nil {
		return nilHandle("close power request")
	}
	if r.handle == 0 {
		return nil
	}
	handle := r.handle
	r.handle = 0
	if err := windows.CloseHandle(handle); err != nil {
		return fmt.Errorf("close power request: CloseHandle: %w", err)
	}
	return nil
}
