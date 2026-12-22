package integrations

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// posixACLAccess is the extended attribute that holds an access list of a
// file. A file with only the three mode entries has none.
const posixACLAccess = "system.posix_acl_access"

// hasAccessList reports whether the open file has an access list. A file
// system that keeps no extended attributes has none.
func hasAccessList(f *os.File) (bool, error) {
	_, err := unix.Fgetxattr(int(f.Fd()), posixACLAccess, nil)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, unix.ENODATA), errors.Is(err, unix.EOPNOTSUPP):
		return false, nil
	default:
		return false, err
	}
}
