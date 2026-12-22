package proc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// bootIDFile is the file in the proc file system with the boot ID.
const bootIDFile = "sys/kernel/random/boot_id"

// BootID returns the text that names this run of the system. The kernel makes
// a new random one each time the system starts. Together with it, an Identity
// names one process also across a restart of the system: see Identity.Created.
// It is empty, with no error, on a system whose creation stamp needs no such
// text.
func BootID() (string, error) { return readBootID(procfs) }

// readBootID reads the boot ID from the file under the folder root. The error
// never holds the content of the file.
func readBootID(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, bootIDFile))
	if err != nil {
		return "", fmt.Errorf("read the boot ID: %w", err)
	}
	id := strings.ToLower(strings.TrimSpace(string(data)))
	if !validBootID(id) {
		return "", errors.New("read the boot ID: the file does not hold a boot ID")
	}
	return id, nil
}

// validBootID reports whether id has the form of a UUID: 36 characters of
// lower case hex digits, with a dash at the indexes 8, 13, 18 and 23.
func validBootID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := range len(id) {
		switch i {
		case 8, 13, 18, 23:
			if id[i] != '-' {
				return false
			}
		default:
			if !isLowerHex(id[i]) {
				return false
			}
		}
	}
	return true
}

// isLowerHex reports whether c is a digit or a lower case letter from a to f.
func isLowerHex(c byte) bool {
	return ('0' <= c && c <= '9') || ('a' <= c && c <= 'f')
}
