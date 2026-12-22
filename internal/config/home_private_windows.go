package config

import (
	"os"
	"strings"

	"github.com/bambash/spork/internal/winsys"
)

// privacySystem gives the steps for the home folder on Windows. The rights
// are an access list, and the record is the list as text with the prefix
// "sddl:". The text holds SIDs, so it goes into the journal only.
func privacySystem() privacyOps {
	return privacyOps{
		admits:       "your account, SYSTEM, and Administrators",
		caseless:     true,
		recordPrefix: "sddl:",
		link:         winsys.IsReparsePoint,
		keeps:        winsys.KeepsAccessLists,
		owned: func(path string) (bool, error) {
			list, err := winsys.Access(path)
			if err != nil {
				return false, err
			}
			return list.OwnedByTrusted(), nil
		},
		profile: os.UserHomeDir,
		openness: func(path string) (Openness, error) {
			list, err := winsys.Access(path)
			if err != nil {
				return Openness{}, err
			}
			return accessOpenness(list), nil
		},
		private: func(path string) (bool, error) {
			list, err := winsys.Access(path)
			if err != nil {
				return false, err
			}
			return list.OwnerOnly(), nil
		},
		access:  winsys.Access,
		protect: winsys.ProtectOwnerOnly,
		record: func(path string) (string, error) {
			text, err := winsys.AccessText(path)
			if err != nil {
				return "", err
			}
			return "sddl:" + text, nil
		},
		restore: func(path, record string) error {
			return winsys.RestoreAccess(path, strings.TrimPrefix(record, "sddl:"))
		},
	}
}
