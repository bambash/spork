package winsys

import (
	"strings"
	"unicode/utf8"
)

// The bounds of NetAdapters. A machine has a few network adapters, and a few
// dozen with the virtual ones. The bounds keep a broken device list from
// growing the result without end.
const (
	// MaxNetAdapters is the most adapters that NetAdapters reads.
	MaxNetAdapters = 256
	// MaxAdapterDescription is the most characters of a description that
	// NetAdapters keeps.
	MaxAdapterDescription = 200
)

// The problem codes that a caller of NetAdapters needs by name. Windows
// defines them as the CM_PROB_ constants of cfg.h, and Device Manager shows
// the same numbers, as "Code 10" and so on.
const (
	// ProblemFailedStart is CM_PROB_FAILED_START: Windows cannot start the
	// device.
	ProblemFailedStart uint32 = 10
	// ProblemDisabled is CM_PROB_DISABLED: the device is disabled, by the
	// user in Device Manager or by a program.
	ProblemDisabled uint32 = 22
)

// NetAdapter is one network adapter that is present, physical or virtual.
type NetAdapter struct {
	// Description is the name that Device Manager shows: the friendly name,
	// or the device description when the adapter has none. It is cut at
	// MaxAdapterDescription characters. It is empty when Windows holds
	// neither text.
	Description string
	// HasProblem says that Windows records a problem for the adapter
	// (DN_HAS_PROBLEM). A disabled adapter has one too, with the code
	// ProblemDisabled. An adapter without a network connection has none.
	HasProblem bool
	// ProblemCode is the problem code that Device Manager shows. It is 0
	// when HasProblem is false.
	ProblemCode uint32
}

// cutDescription trims the spaces around a description and keeps at most
// MaxAdapterDescription characters of it.
func cutDescription(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= MaxAdapterDescription {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:MaxAdapterDescription]))
}
