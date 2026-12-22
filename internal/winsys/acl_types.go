package winsys

import "errors"

// ErrAccessNotRecorded is the error of AccessText for a file or folder whose
// access list cannot be written as text and read back without a loss.
var ErrAccessNotRecorded = errors.New("winsys: the access list cannot be recorded exactly")

// Trustee is the kind of account or group that an entry of an access list is
// for. Access sorts every entry into one of five kinds. It gives no account
// name and no SID: a name is personal, and no caller needs one.
type Trustee int

const (
	// TrusteeOther is every account and every group that is not one of the
	// four below. It is the zero value, so an entry that does not say whose
	// it is counts as an entry for somebody else.
	TrusteeOther Trustee = iota
	// TrusteeCurrentUser is the user of the calling process.
	TrusteeCurrentUser
	// TrusteeSystem is the system account of the machine.
	TrusteeSystem
	// TrusteeAdministrators is the administrators group of the machine.
	TrusteeAdministrators
	// TrusteeCreatorOwner is CREATOR OWNER. Windows replaces it, in the list
	// of a new file or folder, by the account that makes the file, so an
	// inherited entry for it names the user who makes the file. Only the
	// reader of a list knows that; OwnerOnly and InheritsOwnerOnly count it as
	// an entry for another account.
	TrusteeCreatorOwner
)

// AccessEntry is one entry of an access list.
type AccessEntry struct {
	// Trustee is the kind of account or group that the entry is for.
	Trustee Trustee
	// Allow is true for an entry that gives rights, and false for an entry
	// that takes rights away.
	Allow bool
	// FullControl is true when Mask holds every right of a file or folder.
	FullControl bool
	// Mask holds the rights of the entry, as Windows stores them.
	Mask uint32
	// Inherited is true for an entry that comes from the folder above.
	Inherited bool
}

// AccessList is the access list of a file or a folder: who may do what with
// it.
type AccessList struct {
	// Owner is the kind of account that owns the file or folder. The owner can
	// always change the list, so a list means little when somebody else owns
	// the file.
	Owner Trustee
	// Protected is true for a list that takes no entry from the folder above.
	Protected bool
	// Entries holds the entries in the order of the list.
	Entries []AccessEntry
}

// OwnerOnly reports whether the list admits the owner only. That needs four
// things: the file or folder is owned by the current user, the system account
// or the administrators group (see OwnedByTrusted), the list takes no entry
// from the folder above, and it allows the current user full control and has no
// entry for TrusteeOther. An entry for the system account or for the
// administrators group does not count against it: both reach every file of the
// machine, whatever a list says.
func (l AccessList) OwnerOnly() bool {
	if !l.Protected || !l.OwnedByTrusted() {
		return false
	}
	allowsUser := false
	for _, entry := range l.Entries {
		switch entry.Trustee {
		case TrusteeCurrentUser:
			if entry.Allow && entry.FullControl {
				allowsUser = true
			}
		case TrusteeSystem, TrusteeAdministrators:
		default:
			return false
		}
	}
	return allowsUser
}

// OwnedByTrusted reports whether the owner is the current user, the system
// account or the administrators group. The owner of a file can change its list
// at any time, so only these three may own a file that holds a secret.
func (l AccessList) OwnedByTrusted() bool {
	// Each trusted kind is named, so a kind added later is not trusted by default.
	switch l.Owner {
	case TrusteeCurrentUser, TrusteeSystem, TrusteeAdministrators:
		return true
	default:
		return false
	}
}

// InheritsOwnerOnly reports whether the list came from an owner-only folder
// and nothing else: the owner is trusted, and every entry is inherited and is
// for the current user, the system account or the administrators group.
func (l AccessList) InheritsOwnerOnly() bool {
	if !l.OwnedByTrusted() {
		return false
	}
	for _, entry := range l.Entries {
		if !entry.Inherited || entry.Trustee == TrusteeOther || entry.Trustee == TrusteeCreatorOwner {
			return false
		}
	}
	return true
}

// Rights in the mask of an entry.
const (
	// fileAllAccess is FILE_ALL_ACCESS: every right of a file or folder.
	fileAllAccess = 0x001F01FF
	// genericAll is GENERIC_ALL: every right of an object of any kind.
	genericAll = 0x10000000
)

// hasFullControl reports whether the mask of an entry holds every right of a
// file or folder. Windows stores the single rights in an entry that applies
// to the file or folder itself. It keeps GENERIC_ALL in an entry that only
// passes on to what is inside a folder.
func hasFullControl(mask uint32) bool {
	return mask&genericAll != 0 || mask&fileAllAccess == fileAllAccess
}

// openToAll is the access list that Access gives for a file or folder that
// has no access list at all. Windows then admits every account, so the list
// holds one entry that allows TrusteeOther every right.
func openToAll() AccessList {
	return AccessList{Owner: TrusteeOther, Entries: []AccessEntry{{
		Trustee:     TrusteeOther,
		Allow:       true,
		FullControl: true,
		Mask:        fileAllAccess,
	}}}
}
