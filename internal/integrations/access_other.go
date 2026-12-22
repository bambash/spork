//go:build !windows

package integrations

import (
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// modePrefix marks a record that holds the permission bits of a file as four
// octal digits.
const modePrefix = "mode:"

// maxMode is the largest permission value that a record may restore: the nine
// permission bits. Setuid, setgid and sticky bits are refused.
const maxMode = 0o777

// systemRights keeps the permission bits of a file.
func systemRights() accessRights {
	return accessRights{
		record: func(path string) (string, error) {
			info, err := os.Lstat(path)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%s%04o", modePrefix, info.Mode().Perm()), nil
		},
		restore: func(path, record string) error {
			digits, ok := strings.CutPrefix(record, modePrefix)
			if !ok {
				return errUnknownRecord
			}
			mode, err := strconv.ParseUint(digits, 8, 32)
			if err != nil || mode > maxMode {
				return errUnknownRecord
			}
			return os.Chmod(path, fs.FileMode(mode))
		},
	}
}
