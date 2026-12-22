package integrations

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"strconv"
	"strings"
)

// modePrefix marks a record that holds the permission bits of a file as octal
// digits.
const modePrefix = "mode:"

// groupPrefix marks the group of a record. It follows the mode after one space.
const groupPrefix = "gid:"

// maxMode is the largest permission value that a record may restore: the nine
// permission bits. Setuid, setgid and sticky bits are refused.
const maxMode = 0o777

// errHasAccessList says that a file has a Linux access list. Spork does not
// keep that list, so the file stays owner only.
var errHasAccessList = errors.New("the file has an access list, which Spork does not keep")

// errGroupNotKept says that the group of a file cannot be set to the recorded
// one, and that the group gives a right that the record does not.
var errGroupNotKept = errors.New("the group of the file cannot be kept")

// errModeDiffers says that the mode or the group that the system reports after
// a change is not the one of the record.
var errModeDiffers = errors.New("the mode or the group after the change is not the one of the record")

// modeRecord is the mode and the group of a file on Linux. A record without a
// group is the form of an older build: the group is not known.
type modeRecord struct {
	mode     fs.FileMode // the nine permission bits
	gid      uint32
	hasGroup bool
}

// text returns the record as the journal holds it: "mode:0640 gid:100", or
// "mode:0640" when the group is not known.
func (r modeRecord) text() string {
	s := fmt.Sprintf("%s%04o", modePrefix, r.mode)
	if r.hasGroup {
		s += fmt.Sprintf(" %s%d", groupPrefix, r.gid)
	}
	return s
}

// parseModeRecord reads a record that text returns. Any other text is
// errUnknownRecord.
func parseModeRecord(text string) (modeRecord, error) {
	rest, ok := strings.CutPrefix(text, modePrefix)
	if !ok {
		return modeRecord{}, errUnknownRecord
	}
	digits, extra, hasGroup := strings.Cut(rest, " ")
	mode, err := strconv.ParseUint(digits, 8, 32)
	if err != nil || mode > maxMode {
		return modeRecord{}, errUnknownRecord
	}
	r := modeRecord{mode: fs.FileMode(mode)}
	if !hasGroup {
		return r, nil
	}
	gidDigits, ok := strings.CutPrefix(extra, groupPrefix)
	if !ok {
		return modeRecord{}, errUnknownRecord
	}
	gid, err := strconv.ParseUint(gidDigits, 10, 32)
	if err != nil || gid > math.MaxUint32 {
		return modeRecord{}, errUnknownRecord
	}
	r.gid, r.hasGroup = uint32(gid), true
	return r, nil
}

// modeFile is an open file, with its mode and its group. Every change goes
// through the open file, so no path is followed.
type modeFile interface {
	stat() (mode fs.FileMode, gid uint32, err error)
	hasAccessList() (bool, error)
	chown(gid uint32) error
	chmod(mode fs.FileMode) error
}

// applyMode gives the file the rights of want. It sets the group first, then
// the mode, and reads both back. It sets a wider mode only when the group is
// the recorded one, or when the group bits equal the bits for others. Any
// other case, and any failure, leaves the file owner only.
func applyMode(f modeFile, want modeRecord) error {
	acl, err := f.hasAccessList()
	if err != nil {
		return closeMode(f, err)
	}
	if acl {
		return closeMode(f, errHasAccessList)
	}
	_, gid, err := f.stat()
	if err != nil {
		return closeMode(f, err)
	}
	if want.hasGroup && gid != want.gid {
		// A user who is not a member of the group cannot set it. The check
		// below decides what that means.
		_ = f.chown(want.gid)
		if _, gid, err = f.stat(); err != nil {
			return closeMode(f, err)
		}
	}
	kept := want.hasGroup && gid == want.gid
	if !kept && want.mode>>3&7 != want.mode&7 {
		return closeMode(f, errGroupNotKept)
	}
	if err := f.chmod(want.mode); err != nil {
		return closeMode(f, err)
	}
	mode, gid, err := f.stat()
	if err != nil {
		return closeMode(f, err)
	}
	if mode != want.mode || (kept && gid != want.gid) {
		return closeMode(f, errModeDiffers)
	}
	return nil
}

// commonMode returns the rights that both records give, and false when that
// cannot be told. Equal known groups give the modes that both have, with that
// group. Otherwise the group bits must equal the bits for others in both
// records: then the group makes no difference, and the result takes the group
// of b.
func commonMode(a, b modeRecord) (modeRecord, bool) {
	if a.hasGroup && b.hasGroup && a.gid == b.gid {
		return modeRecord{mode: a.mode & b.mode, gid: a.gid, hasGroup: true}, true
	}
	if groupBitsMatchOthers(a.mode) && groupBitsMatchOthers(b.mode) {
		return modeRecord{mode: a.mode & b.mode, gid: b.gid, hasGroup: b.hasGroup}, true
	}
	return modeRecord{}, false
}

// groupBitsMatchOthers reports whether the group bits of mode equal the bits
// for others. Then a group of the file gives no right that the mode does not.
func groupBitsMatchOthers(mode fs.FileMode) bool {
	return mode>>3&7 == mode&7
}

// closeMode makes the file owner only after a failure. It returns cause when
// the file is owner only, and errRightsNotKnown when that cannot be proven.
func closeMode(f modeFile, cause error) error {
	if err := f.chmod(0o600); err != nil {
		return fmt.Errorf("%w: %w", errRightsNotKnown, cause)
	}
	mode, _, err := f.stat()
	if err != nil || mode != 0o600 {
		return fmt.Errorf("%w: %w", errRightsNotKnown, cause)
	}
	return cause
}
