package integrations

import (
	"fmt"
	"os"
	"strings"

	"github.com/bambash/spork/internal/winsys"
)

// sddlPrefix marks a record that holds the access list of a file as SDDL text.
const sddlPrefix = "sddl:"

// systemRights keeps the access list of a file. A volume that keeps no access
// lists has no record, so restoring it does nothing.
func systemRights() accessRights {
	return accessRights{
		record: func(path string) (string, error) {
			keeps, err := winsys.KeepsAccessLists(path)
			if err != nil {
				return "", err
			}
			if !keeps {
				return "", nil
			}
			text, err := winsys.AccessText(path)
			if err != nil {
				return "", err
			}
			return sddlPrefix + text, nil
		},
		restore:   restoreAccessList,
		ownerOnly: accessOwnerOnly,
		// Windows keeps no group and no mode that can be compared, so two
		// access lists never have rights in common that Spork can state.
		common: func(a, b string) (string, bool) { return "", false },
		volume: func(path string) (volumeRights, error) {
			keeps, err := winsys.KeepsAccessLists(path)
			switch {
			case err != nil:
				return rightsUnproven, err
			case !keeps:
				return rightsAbsent, nil
			}
			return rightsKept, nil
		},
	}
}

// restoreAccessList sets the access list of the file at path. The file stays
// open until the restore is over. Windows does not let another program rename
// or remove an open file that was opened without delete sharing, so the path
// still leads to this file. If the list cannot be set, the file is made owner
// only and the answer says whether that was proven.
func restoreAccessList(path, record string, content []byte) error {
	text, ok := strings.CutPrefix(record, sddlPrefix)
	if !ok {
		return errUnknownRecord
	}
	f, err := openWritten(path, content)
	if err != nil {
		return fmt.Errorf("%w: %w", errRightsNotKnown, err)
	}
	defer f.Close()
	err = winsys.RestoreAccess(path, text)
	if err == nil {
		return nil
	}
	if owner, readErr := accessOwnerOnly(path); readErr == nil && owner {
		return err
	}
	if protectErr := winsys.ProtectOwnerOnly(path); protectErr != nil {
		return fmt.Errorf("%w: %w", errRightsNotKnown, err)
	}
	if owner, readErr := accessOwnerOnly(path); readErr != nil || !owner {
		return fmt.Errorf("%w: %w", errRightsNotKnown, err)
	}
	return err
}

// accessOwnerOnly reports whether the access list of path admits only the
// owner.
func accessOwnerOnly(path string) (bool, error) {
	list, err := winsys.Access(path)
	if err != nil {
		return false, err
	}
	return list.OwnerOnly(), nil
}

// openNoFollow opens path for reading. Windows follows a link here, so the
// caller checks that the path is a regular file that is the open file. The
// error holds no path.
func openNoFollow(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, withoutPath(err)
	}
	return f, nil
}
