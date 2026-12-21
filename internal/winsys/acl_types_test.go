package winsys

import "testing"

// allowFull is an entry that allows a trustee full control.
func allowFull(trustee Trustee) AccessEntry {
	return AccessEntry{Trustee: trustee, Allow: true, FullControl: true, Mask: fileAllAccess}
}

func TestOwnerOnly(t *testing.T) {
	// The mask of "read and execute".
	const readMask = 0x001200A9
	user, system, administrators := allowFull(TrusteeCurrentUser), allowFull(TrusteeSystem), allowFull(TrusteeAdministrators)
	inherited := func(entry AccessEntry) AccessEntry {
		entry.Inherited = true
		return entry
	}
	userReads := AccessEntry{Trustee: TrusteeCurrentUser, Allow: true, Mask: readMask}
	userDenied := AccessEntry{Trustee: TrusteeCurrentUser, FullControl: true, Mask: fileAllAccess}
	otherReads := AccessEntry{Trustee: TrusteeOther, Allow: true, Mask: readMask}
	otherDenied := AccessEntry{Trustee: TrusteeOther, Mask: readMask}

	tests := []struct {
		name string
		list AccessList
		want bool
	}{
		{"the three entries", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{user, system, administrators}}, true},
		{"the three entries in another order", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{administrators, system, user}}, true},
		{"the user alone", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{user}}, true},
		{"the user and the system account", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{user, system}}, true},
		{"a second entry gives the user full control", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{userReads, user}}, true},
		// The rule asks who else is admitted, not what the user can do.
		{"a deny entry for the user beside the allow entry", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{userDenied, user}}, true},

		{"not protected", AccessList{Owner: TrusteeCurrentUser, Entries: []AccessEntry{user, system, administrators}}, false},
		{"the three entries from the folder above", AccessList{Owner: TrusteeCurrentUser, Entries: []AccessEntry{inherited(user), inherited(system), inherited(administrators)}}, false},
		{"an entry for another account", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{user, system, administrators, otherReads}}, false},
		{"an entry for another account in the first place", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{otherReads, user}}, false},
		{"a deny entry for another account", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{otherDenied, user, system, administrators}}, false},
		{"no entry for the user", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{system, administrators}}, false},
		{"the user without full control", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{userReads, system, administrators}}, false},
		{"only a deny entry for the user", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{userDenied, system, administrators}}, false},
		{"a protected list with no entry", AccessList{Protected: true}, false},
		{"owned by the system account", AccessList{Owner: TrusteeSystem, Protected: true, Entries: []AccessEntry{user, system, administrators}}, true},
		{"owned by the administrators group", AccessList{Owner: TrusteeAdministrators, Protected: true, Entries: []AccessEntry{user, system, administrators}}, true},
		{"owned by another account", AccessList{Owner: TrusteeOther, Protected: true, Entries: []AccessEntry{user, system, administrators}}, false},
		{"owned by CREATOR OWNER", AccessList{Owner: TrusteeCreatorOwner, Protected: true, Entries: []AccessEntry{user, system, administrators}}, false},
		{"owned by a kind the package does not know", AccessList{Owner: Trustee(99), Protected: true, Entries: []AccessEntry{user, system, administrators}}, false},
		{"owner not read", AccessList{Protected: true, Entries: []AccessEntry{user, system, administrators}}, false},
		{"the zero value", AccessList{}, false},
		{"an entry that names no trustee", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{user, {Allow: true, FullControl: true, Mask: fileAllAccess}}}, false},
		{"a kind of trustee that the package does not know", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{user, allowFull(Trustee(99))}}, false},
		{"no access list at all", openToAll(), false},
		{"no access list at all, protected", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: openToAll().Entries}, false},
	}
	for _, tt := range tests {
		if got := tt.list.OwnerOnly(); got != tt.want {
			t.Errorf("%s: OwnerOnly() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// An entry that code forgot to sort must not read as the entry of the user.
func TestTrusteeOtherIsTheZeroValue(t *testing.T) {
	var zero Trustee
	if zero != TrusteeOther {
		t.Errorf("the zero value of Trustee = %d, want TrusteeOther", zero)
	}
	kinds := map[Trustee]string{
		TrusteeOther:          "TrusteeOther",
		TrusteeCurrentUser:    "TrusteeCurrentUser",
		TrusteeSystem:         "TrusteeSystem",
		TrusteeAdministrators: "TrusteeAdministrators",
		TrusteeCreatorOwner:   "TrusteeCreatorOwner",
	}
	if len(kinds) != 5 {
		t.Errorf("the five kinds of trustee have %d values, want 5", len(kinds))
	}
}

// CREATOR OWNER is not one of the three trustees of an owner-only list. Its
// entries are for another account, as far as OwnerOnly and InheritsOwnerOnly
// are concerned, so a list with such an entry is never owner only.
func TestTrusteeCreatorOwnerIsNotOwnerOnly(t *testing.T) {
	inherited := func(entry AccessEntry) AccessEntry {
		entry.Inherited = true
		return entry
	}
	user, system, administrators := allowFull(TrusteeCurrentUser), allowFull(TrusteeSystem), allowFull(TrusteeAdministrators)
	creator := allowFull(TrusteeCreatorOwner)
	tests := []struct {
		name      string
		list      AccessList
		ownerOnly bool
		inherits  bool
	}{
		{"own entry beside the three", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{user, system, administrators, creator}}, false, false},
		{"the creator entry alone", AccessList{Owner: TrusteeCurrentUser, Protected: true, Entries: []AccessEntry{creator}}, false, false},
		{"inherited creator entry beside the three", AccessList{Owner: TrusteeCurrentUser, Entries: []AccessEntry{inherited(user), inherited(system), inherited(administrators), inherited(creator)}}, false, false},
		{"inherit-only creator entry", AccessList{Owner: TrusteeCurrentUser, Entries: []AccessEntry{inherited(creator)}}, false, false},
		{"creator entry that allows read only", AccessList{Owner: TrusteeCurrentUser, Entries: []AccessEntry{inherited(AccessEntry{Trustee: TrusteeCreatorOwner, Allow: true, Mask: 0x1})}}, false, false},
	}
	for _, tt := range tests {
		if got := tt.list.OwnerOnly(); got != tt.ownerOnly {
			t.Errorf("%s: OwnerOnly() = %v, want %v", tt.name, got, tt.ownerOnly)
		}
		if got := tt.list.InheritsOwnerOnly(); got != tt.inherits {
			t.Errorf("%s: InheritsOwnerOnly() = %v, want %v", tt.name, got, tt.inherits)
		}
	}
}

func TestHasFullControl(t *testing.T) {
	tests := []struct {
		name string
		mask uint32
		want bool
	}{
		{"every right of a file", 0x001F01FF, true},
		{"every right of any object", 0x10000000, true},
		{"both", 0x101F01FF, true},
		{"every right of a file and one more bit", 0x011F01FF, true},
		{"modify", 0x001301BF, false},
		{"read and execute", 0x001200A9, false},
		{"every right of a file but one", 0x001F01FE, false},
		{"every right of a file but the right to change the list", 0x001B01FF, false},
		{"generic read, write and execute", 0xE0000000, false},
		{"no right", 0, false},
	}
	for _, tt := range tests {
		if got := hasFullControl(tt.mask); got != tt.want {
			t.Errorf("%s: hasFullControl(%#x) = %v, want %v", tt.name, tt.mask, got, tt.want)
		}
	}
}

func TestOpenToAll(t *testing.T) {
	list := openToAll()
	if list.Protected || len(list.Entries) != 1 {
		t.Fatalf("openToAll() = %+v, want one entry in a list that is not protected", list)
	}
	entry := list.Entries[0]
	if entry.Trustee != TrusteeOther || !entry.Allow || !entry.FullControl || entry.Inherited {
		t.Errorf("entry = %+v, want an entry of its own that allows TrusteeOther full control", entry)
	}
	if !hasFullControl(entry.Mask) {
		t.Errorf("mask = %#x, which is not full control", entry.Mask)
	}
	// Each call gives a list of its own: a caller can change one without
	// changing the next.
	list.Entries[0].Allow = false
	if again := openToAll(); !again.Entries[0].Allow {
		t.Error("a change to one result of openToAll shows in the next")
	}
}

func TestInheritsOwnerOnly(t *testing.T) {
	inherited := func(trustee Trustee) AccessEntry {
		entry := allowFull(trustee)
		entry.Inherited = true
		return entry
	}
	own := allowFull(TrusteeCurrentUser)
	tests := []struct {
		name string
		list AccessList
		want bool
	}{
		{"the three inherited entries", AccessList{Owner: TrusteeCurrentUser, Entries: []AccessEntry{inherited(TrusteeCurrentUser), inherited(TrusteeSystem), inherited(TrusteeAdministrators)}}, true},
		{"owned by the administrators group", AccessList{Owner: TrusteeAdministrators, Entries: []AccessEntry{inherited(TrusteeCurrentUser)}}, true},
		{"an entry of its own", AccessList{Owner: TrusteeCurrentUser, Entries: []AccessEntry{inherited(TrusteeCurrentUser), own}}, false},
		{"an inherited entry for another account", AccessList{Owner: TrusteeCurrentUser, Entries: []AccessEntry{inherited(TrusteeCurrentUser), inherited(TrusteeOther)}}, false},
		{"owned by another account", AccessList{Owner: TrusteeOther, Entries: []AccessEntry{inherited(TrusteeCurrentUser)}}, false},
	}
	for _, tt := range tests {
		if got := tt.list.InheritsOwnerOnly(); got != tt.want {
			t.Errorf("%s: InheritsOwnerOnly() = %v, want %v", tt.name, got, tt.want)
		}
	}
}
