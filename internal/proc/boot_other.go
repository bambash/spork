//go:build !linux

package proc

// BootID returns the text that names this run of the system. The kernel makes
// a new random one each time the system starts. Together with it, an Identity
// names one process also across a restart of the system: see Identity.Created.
// It is empty, with no error, on a system whose creation stamp needs no such
// text. A creation time on Windows is a date, so two runs of the system never
// give the same one, and the text is empty there.
func BootID() (string, error) { return "", nil }
