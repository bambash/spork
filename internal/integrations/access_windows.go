package integrations

import (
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
		restore: func(path, record string) error {
			text, ok := strings.CutPrefix(record, sddlPrefix)
			if !ok {
				return errUnknownRecord
			}
			return winsys.RestoreAccess(path, text)
		},
	}
}
