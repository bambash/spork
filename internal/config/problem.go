package config

import (
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Problem is one thing about the settings or their files that the user has
// to put right. Validate returns the problems of a Config. Every error of
// Load, Save, Update, Get, Set, ResolveHome and Layout.Ensure is a Problem or
// wraps one, so errors.As finds its code. Update returns the error of its
// change function as it is. The error of a context that ends during the wait
// wraps the context's error, so errors.Is finds context.Canceled or
// context.DeadlineExceeded, and it is not a Problem.
type Problem struct {
	// Code is stable and for programs. It is one of the Code constants.
	Code string
	// Key is the setting to change, or empty when the problem is not about
	// one setting. When two settings disagree, Key names one of them and
	// Message names both.
	Key string
	// Message is for people. It says what is wrong and what to do, in whole
	// sentences, and names the settings it is about.
	Message string
}

// Error returns the message, so a Problem can be returned as an error.
func (p Problem) Error() string { return p.Message }

// causedProblem is a Problem that keeps the error that led to it. Its text
// is the message of the Problem. errors.As finds the Problem, and errors.Is
// still finds the cause, such as fs.ErrNotExist.
type causedProblem struct {
	Problem
	cause error
}

// Unwrap gives the Problem and the cause to errors.Is and errors.As.
func (c *causedProblem) Unwrap() []error { return []error{c.Problem, c.cause} }

// withCause returns p as an error that keeps cause.
func (p Problem) withCause(cause error) error {
	return &causedProblem{Problem: p, cause: cause}
}

// systemReason returns the words of the system for a file operation that
// failed, without the operation and the paths that Go puts around them. It
// drops a period at the end: Windows ends its messages with one and other
// systems do not.
func systemReason(err error) string {
	for {
		inner := errors.Unwrap(err)
		if inner == nil {
			return strings.TrimSuffix(err.Error(), ".")
		}
		err = inner
	}
}

// quote puts a value in double quotes for a message. It leaves a backslash
// as it is: the %q verb doubles it, and a Windows path with doubled
// backslashes looks as if Spork read the path wrongly. A value with a
// control character or a double quote gets the Go escapes after all, so the
// message stays on one line and the value has a clear end.
func quote(value string) string {
	needsEscapes := func(r rune) bool { return r == '"' || unicode.IsControl(r) }
	if !utf8.ValidString(value) || strings.ContainsFunc(value, needsEscapes) {
		return strconv.Quote(value)
	}
	return `"` + value + `"`
}

// The codes of Validate.
const (
	// CodePortOutOfRange: a port is not a number from 1 to 65535.
	CodePortOutOfRange = "port_out_of_range"
	// CodePortHTTPDefault: the control port or the gateway port is 80, the
	// default port of HTTP, which a browser leaves out of the address that
	// it sends.
	CodePortHTTPDefault = "port_http_default"
	// CodePortHTTPSDefault: the control port is 443, the default port of
	// HTTPS, and control.lan is true. A browser leaves 443 out of an https
	// address of the workbench on the network.
	CodePortHTTPSDefault = "port_https_default"
	// CodePortsEqual: the control port and the gateway port are the same.
	CodePortsEqual = "ports_equal"
	// CodePortRangeInvalid: the engine port range is empty, or it holds the
	// control port or the gateway port. The Key is engines.port_min for an
	// empty range, and the key of the listener's port for a port in the
	// range.
	CodePortRangeInvalid = "port_range_invalid"
	// CodeInvalidChoice: a setting with a fixed list of values has another
	// value.
	CodeInvalidChoice = "invalid_choice"
	// CodeRepeatedEntry: a list with a fixed list of values names one value
	// twice.
	CodeRepeatedEntry = "repeated_entry"
	// CodeInvalidHost: the gateway host is not an IP address, or it has a
	// zone, or it is a loopback address that the gateway does not hold (only
	// 127.0.0.1 and ::1 are held), or the control host is not a loopback IPv4
	// address or 0.0.0.0.
	CodeInvalidHost = "invalid_host"
	// CodeLANRequiredForHost: the gateway host or the control host is an
	// address that other machines can reach, and its LAN switch is off.
	CodeLANRequiredForHost = "lan_required_for_host"
	// CodePathNotAbsolute: a models folder is not a full path.
	CodePathNotAbsolute = "path_not_absolute"
	// CodeInvalidPath: a models folder holds a control character.
	CodeInvalidPath = "invalid_path"
	// CodeOutOfRange: a number that is not a port is below the least or above
	// the most that its setting takes.
	CodeOutOfRange = "out_of_range"
	// CodeRepoInvalid: the repository of an engine is not owner/name or the
	// address of a repository.
	CodeRepoInvalid = "repo_invalid"
	// CodeRepoNotHTTPS: the address of the repository of an engine does not
	// use HTTPS.
	CodeRepoNotHTTPS = "repo_not_https"
	// CodeInvalidAddress: an entry of network.addresses is not a private IPv4
	// address without a port, a zone, a host name or a wildcard, or it is a
	// loopback address.
	CodeInvalidAddress = "invalid_address"
	// CodeTooManyEntries: network.addresses has more than MaxNetworkAddresses
	// entries.
	CodeTooManyEntries = "too_many_entries"
)

// The codes of the errors from Load, Save, Update, Get, Set, ResolveHome and
// Layout.Ensure.
const (
	// CodeFileBusy: another writer held the lock of the config file for
	// longer than the wait. The file is as it was.
	CodeFileBusy = "file_busy"
	// CodeUnknownKey: no setting has the key.
	CodeUnknownKey = "unknown_key"
	// CodeInvalidValue: the text is not a value of the setting's type.
	CodeInvalidValue = "invalid_value"
	// CodeInvalidFile: the config file is not TOML that fits the settings.
	CodeInvalidFile = "invalid_file"
	// CodeFileUnreadable: the config file exists and cannot be read.
	CodeFileUnreadable = "file_unreadable"
	// CodeFileUnwritable: the config file cannot be written. The file is as
	// it was before.
	CodeFileUnwritable = "file_unwritable"
	// CodeHomeNotResolved: the environment names no usable home directory,
	// or a Layout has a home that is not a full path.
	CodeHomeNotResolved = "home_not_resolved"
	// CodeHomeUnwritable: a folder of the home directory cannot be created.
	CodeHomeUnwritable = "home_unwritable"
)
