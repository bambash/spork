package winsys

// PowerRequestType names what a power request keeps on. The numbers are the
// POWER_REQUEST_TYPE values of Windows.
type PowerRequestType uint32

const (
	// PowerRequestDisplayRequired keeps the display on while the user gives
	// no input. Windows documents that it does not keep the system out of
	// sleep by itself: set PowerRequestSystemRequired as well for that.
	PowerRequestDisplayRequired PowerRequestType = 0
	// PowerRequestSystemRequired keeps the system out of the sleep that
	// follows a time without input.
	PowerRequestSystemRequired PowerRequestType = 1
)
