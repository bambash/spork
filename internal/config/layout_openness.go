package config

import (
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/bambash/spork/internal/winsys"
)

// Spork runs engines and tools from the home folder, and it starts them as
// the user. A folder that another account can change lets that account run
// code as the user. The rule below says which folders are open in that way.
// It only reads: nothing here changes an access list or a mode.

// The folders that Spork runs programs from, by their role in a report.
const (
	RoleHome    = "home"
	RoleEngines = "engines"
	RoleTools   = "tools"
)

// Holder is the kind of account that a right in a folder is for.
type Holder int

const (
	// HolderNone is the holder of a folder that is not open.
	HolderNone Holder = iota
	// HolderOwner is the owner of the folder, when the owner is not one that
	// Spork trusts. On Windows that is the current user, the system account
	// or the administrators group. On Linux it is the user of the process or
	// root.
	HolderOwner
	// HolderGroup is the group of the folder. It exists on Linux only.
	HolderGroup
	// HolderOther is an account that is not one of the trusted ones. On
	// Windows it is an allow entry for such an account; on Linux it is the
	// other bits of the mode.
	HolderOther
)

// Right is the kind of right that makes a folder open.
type Right int

const (
	// RightNone is the right of a folder that is not open.
	RightNone Right = iota
	// RightChange is a right to change what the folder holds, or who may open
	// it. The owner of a folder always has it.
	RightChange
	// RightRead is a right to read what the folder holds.
	RightRead
)

// Reason says which kind of holder gives which right. It names no account and
// no SID, so it can go into a report.
type Reason struct {
	Holder Holder
	Right  Right
}

// Openness says what accounts other than the trusted ones can do with a
// folder.
type Openness struct {
	// Change is true when another account can change what the folder holds
	// or who may open it.
	Change bool
	// Read is true when another account can read what the folder holds.
	Read bool
	// Reason is the first entry that makes the folder open to change. When
	// nothing makes it open to change, it is the first entry that makes it
	// open to read. It is zero for a folder that is private.
	Reason Reason
}

// with returns the openness of both: the rights of either, and the reason of
// the first one in the order of o, then p, that gives a change right, or a
// read right when neither does.
func (o Openness) with(p Openness) Openness {
	out := Openness{Change: o.Change || p.Change, Read: o.Read || p.Read}
	switch {
	case o.Change:
		out.Reason = o.Reason
	case p.Change:
		out.Reason = p.Reason
	case o.Read:
		out.Reason = o.Reason
	case p.Read:
		out.Reason = p.Reason
	}
	return out
}

// Rights in the mask of a Windows entry. They are the values that Windows
// stores: see the constants of the file and folder access rights.
const (
	winFileReadData       = 0x00000001
	winFileWriteData      = 0x00000002
	winFileAppendData     = 0x00000004
	winFileWriteEA        = 0x00000010
	winFileDeleteChild    = 0x00000040
	winFileWriteAttr      = 0x00000100
	winDelete             = 0x00010000
	winWriteDAC           = 0x00040000
	winWriteOwner         = 0x00080000
	winMaximumAllowed     = 0x02000000
	winGenericAll         = 0x10000000
	winGenericWrite       = 0x40000000
	winGenericRead        = 0x80000000
	winRightsThatChange   = winFileWriteData | winFileAppendData | winFileWriteEA | winFileDeleteChild | winFileWriteAttr | winDelete | winWriteDAC | winWriteOwner | winMaximumAllowed | winGenericAll | winGenericWrite
	winRightsThatReadData = winFileReadData | winGenericRead | winGenericAll
)

// admitsOthers reports whether an allow entry of this kind admits an account
// that Spork does not trust. The owner, the system account, the
// administrators group and CREATOR OWNER do not: CREATOR OWNER becomes the
// account that makes a file, which is the user of the process for every file
// that Spork makes. A kind that is not known counts as another account.
func admitsOthers(trustee winsys.Trustee) bool {
	switch trustee {
	case winsys.TrusteeCurrentUser, winsys.TrusteeSystem, winsys.TrusteeAdministrators, winsys.TrusteeCreatorOwner:
		return false
	default:
		return true
	}
}

// accessOpenness applies the rule to an access list of Windows. The list is
// data: the caller reads it, and the rule needs no access to the file.
//
// An owner that is not trusted can change the list at any time, so the
// folder is open to change. An allow entry for another account is open to
// change when it holds one of the change rights, and open to read when it
// holds one of the read rights. A deny entry does not count, and an entry
// that is inherited, or that only applies below the folder, counts as any
// other entry.
func accessOpenness(list winsys.AccessList) Openness {
	var o Openness
	if !list.OwnedByTrusted() {
		o = o.with(Openness{Change: true, Reason: Reason{Holder: HolderOwner, Right: RightChange}})
	}
	for _, entry := range list.Entries {
		if !entry.Allow || !admitsOthers(entry.Trustee) {
			continue
		}
		if entry.Mask&winRightsThatChange != 0 {
			o = o.with(Openness{Change: true, Reason: Reason{Holder: HolderOther, Right: RightChange}})
		}
		if entry.Mask&winRightsThatReadData != 0 {
			o = o.with(Openness{Read: true, Reason: Reason{Holder: HolderOther, Right: RightRead}})
		}
	}
	return o
}

// modeOpenness applies the rule to the mode bits of a Linux folder and to
// whether its owner is trusted. A group or other write bit makes the folder
// open to change, and a group or other read bit makes it open to read.
func modeOpenness(mode fs.FileMode, ownerTrusted bool) Openness {
	var o Openness
	if !ownerTrusted {
		o = o.with(Openness{Change: true, Reason: Reason{Holder: HolderOwner, Right: RightChange}})
	}
	const (
		groupWrite = 0o020
		otherWrite = 0o002
		groupRead  = 0o040
		otherRead  = 0o004
	)
	perm := mode.Perm()
	if perm&groupWrite != 0 {
		o = o.with(Openness{Change: true, Reason: Reason{Holder: HolderGroup, Right: RightChange}})
	}
	if perm&otherWrite != 0 {
		o = o.with(Openness{Change: true, Reason: Reason{Holder: HolderOther, Right: RightChange}})
	}
	if perm&groupRead != 0 {
		o = o.with(Openness{Read: true, Reason: Reason{Holder: HolderGroup, Right: RightRead}})
	}
	if perm&otherRead != 0 {
		o = o.with(Openness{Read: true, Reason: Reason{Holder: HolderOther, Right: RightRead}})
	}
	return o
}

// FolderAccess is what the rule found for one folder that Spork runs programs
// from.
type FolderAccess struct {
	// Role is RoleHome, RoleEngines or RoleTools.
	Role string
	// Open is what other accounts can do with the folder. It says nothing
	// when Err is set.
	Open Openness
	// Err is why the folder could not be read. A folder with an Err is
	// unknown: it is neither open nor private. A folder that does not exist
	// yet has an Err that matches fs.ErrNotExist.
	Err error
	// NoAccessLists is true when the volume of the folder keeps no access lists.
	// Such a folder reads as open to all, and no list of Spork can change that.
	// It is false when the volume cannot be asked.
	NoAccessLists bool
}

// HomeAccess holds the result of CheckHomeAccess: the home folder, then the
// engines folder and the tools folder.
type HomeAccess struct {
	Folders []FolderAccess
}

// CheckHomeAccess applies the rule to the home folder, to engines and to tools.
// It reads each folder and never changes one. A link is checked both as the
// name that the person uses and as the folder that it leads to. A folder that
// cannot be read is reported in its FolderAccess, not as an error. The error
// is for a home that is not a full path.
func CheckHomeAccess(l Layout) (HomeAccess, error) {
	return checkHomeAccess(l, systemFolderOps())
}

// checkHomeAccess is CheckHomeAccess with the steps of the system given.
// Tests pass fakes.
func checkHomeAccess(l Layout, ops folderOps) (HomeAccess, error) {
	if !filepath.IsAbs(l.Home) {
		return HomeAccess{}, fmt.Errorf("the home directory %q is not a full path", l.Home)
	}
	roles := []struct {
		role string
		path string
	}{
		{RoleHome, l.Home},
		{RoleEngines, l.EnginesDir()},
		{RoleTools, l.ToolsDir()},
	}
	var out HomeAccess
	for _, r := range roles {
		out.Folders = append(out.Folders, folderAccess(r.role, r.path, ops))
	}
	return out, nil
}

// CheckFolderAccess applies the rule to one folder that is not in the home.
// Role is empty. It never changes the folder.
func CheckFolderAccess(path string) FolderAccess {
	return folderAccess("", path, systemFolderOps())
}

// folderAccess applies the rule to one folder, with the steps of the system
// given.
func folderAccess(role, path string, ops folderOps) FolderAccess {
	open, err := folderOpenness(path, ops)
	folder := FolderAccess{Role: role, Open: open, Err: err}
	if err == nil && ops.keeps != nil {
		if keeps, kerr := ops.keeps(path); kerr == nil && !keeps {
			folder.NoAccessLists = true
		}
	}
	return folder
}

// folderOpenness reads a folder and the folder that a link leads to. A link
// that cannot be followed is an error, so the folder is unknown.
func folderOpenness(path string, ops folderOps) (Openness, error) {
	own, err := ops.openness(path)
	if err != nil {
		return Openness{}, err
	}
	target, err := ops.resolve(path)
	if err != nil {
		return Openness{}, fmt.Errorf("follow %s: %w", filepath.Base(path), err)
	}
	if filepath.Clean(target) == filepath.Clean(path) {
		return own, nil
	}
	leads, err := ops.openness(target)
	if err != nil {
		return Openness{}, err
	}
	return own.with(leads), nil
}
