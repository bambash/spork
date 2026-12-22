//go:build !windows

package integrations

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"syscall"
)

// systemRights keeps the mode and the group of a file. Every read and every
// change goes through the open file, never through the path, so a link or
// another file in the place of the settings file is not changed.
func systemRights() accessRights {
	return accessRights{
		record: func(path string) (string, error) {
			f, err := openNoFollow(path)
			if err != nil {
				return "", err
			}
			defer f.Close()
			m := fdMode{f: f}
			acl, err := m.hasAccessList()
			if err != nil {
				return "", err
			}
			if acl {
				return "", errHasAccessList
			}
			mode, gid, err := m.stat()
			if err != nil {
				return "", err
			}
			return modeRecord{mode: mode, gid: gid, hasGroup: true}.text(), nil
		},
		restore: func(path, record string, content []byte) error {
			want, err := parseModeRecord(record)
			if err != nil {
				return err
			}
			f, err := openWritten(path, content)
			if err != nil {
				return fmt.Errorf("%w: %w", errRightsNotKnown, err)
			}
			defer f.Close()
			return applyMode(fdMode{f: f}, want)
		},
		ownerOnly: func(path string) (bool, error) {
			f, err := openNoFollow(path)
			if err != nil {
				return false, err
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				return false, err
			}
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				// Without the owner the rights cannot be proven.
				return false, nil
			}
			// On Linux, an access list gives no right beyond the group bits, and
			// mode 0600 has none. The access list of macOS is not read: see
			// design.md section 7.3.
			return info.Mode().Perm() == 0o600 && int(st.Uid) == os.Geteuid(), nil
		},
		common: func(a, b string) (string, bool) {
			ra, err := parseModeRecord(a)
			if err != nil {
				return "", false
			}
			rb, err := parseModeRecord(b)
			if err != nil {
				return "", false
			}
			both, ok := commonMode(ra, rb)
			if !ok {
				return "", false
			}
			return both.text(), true
		},
		// No flag of a volume says whether it keeps modes. Apply reads the
		// mode of a new file back before it creates the key.
		volume: func(string) (volumeRights, error) { return rightsUnproven, nil },
	}
}

// openNoFollow opens path for reading without following a link. The flags
// are those of the system call: os.OpenFile would count as a write in the
// guard of the secret files. O_NONBLOCK keeps a pipe at that place from
// blocking the daemon. The error holds no path.
func openNoFollow(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open the settings file without following a link: %w", err)
	}
	// The name is used only in error messages, which must not hold a path.
	return os.NewFile(uintptr(fd), "settings file"), nil
}

// fdMode is a modeFile over an open file.
type fdMode struct {
	f *os.File
}

func (m fdMode) stat() (fs.FileMode, uint32, error) {
	info, err := m.f.Stat()
	if err != nil {
		return 0, 0, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, errors.New("the file has no owner information")
	}
	return info.Mode().Perm(), st.Gid, nil
}

func (m fdMode) hasAccessList() (bool, error) {
	return hasAccessList(m.f)
}

// chown sets the group. The system call takes an int. A group above MaxInt32
// is not set here: the group is then not kept, and the file stays owner only.
func (m fdMode) chown(gid uint32) error {
	if gid > math.MaxInt32 {
		return errGroupNotKept
	}
	return m.f.Chown(-1, int(gid))
}

func (m fdMode) chmod(mode fs.FileMode) error {
	return m.f.Chmod(mode)
}
