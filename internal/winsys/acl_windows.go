package winsys

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// An owner-only access list takes no entry from the folder above, and it has
// three entries. Each allows full control: to the user of the calling
// process, to the system account and to the administrators group. On a folder
// the three entries pass on to every file and folder inside it.
//
// The system account and the administrators group are in the list because
// both reach every file of the machine anyway, and tools that run as one of
// them, such as a backup, fail on a file whose list leaves them out.

// MkdirOwnerOnly creates one folder with an owner-only access list. The
// folder above it must exist.
//
// The list is part of the creation call, so the folder never has another
// list. A folder that is created first and protected afterwards can be opened
// in between, and a handle that is open keeps its rights.
//
// A name that exists gives an error that is fs.ErrExist, whatever has the
// name. A missing folder above gives an error that is fs.ErrNotExist.
//
// Microsoft documents that the list has no effect on a volume that keeps no
// access lists. That was not measured.
func MkdirOwnerOnly(path string) error {
	if err := refuseStream(path); err != nil {
		return fmt.Errorf("create owner-only folder %q: %w", path, err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return fmt.Errorf("create owner-only folder %q: %w", path, err)
	}
	attributes, err := ownerOnlyAttributes(true)
	if err != nil {
		return fmt.Errorf("create owner-only folder %q: %w", path, err)
	}
	if err := windows.CreateDirectory(name, attributes); err != nil {
		return fmt.Errorf("create owner-only folder %q: CreateDirectoryW: %w", path, err)
	}
	return nil
}

// CreateOwnerOnly creates a new file with an owner-only access list and
// returns it open for reading and writing, as os.CreateTemp returns a file.
// The folder of the file must exist.
//
// The list is part of the creation call, so the file never has another list:
// no content is ever in a file that another account can open.
//
// A name that exists gives an error that is fs.ErrExist, whatever has the
// name: a file, a folder or a link, also a link that leads nowhere.
// CreateOwnerOnly never opens and never replaces what has the name, and it
// does not follow a link that has the name.
//
// Microsoft documents that the list has no effect on a volume that keeps no
// access lists. That was not measured.
func CreateOwnerOnly(path string) (*os.File, error) {
	if err := refuseStream(path); err != nil {
		return nil, fmt.Errorf("create owner-only file %q: %w", path, err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("create owner-only file %q: %w", path, err)
	}
	attributes, err := ownerOnlyAttributes(false)
	if err != nil {
		return nil, fmt.Errorf("create owner-only file %q: %w", path, err)
	}
	// The access, the sharing and the flags are the ones of os.OpenFile for a
	// new file. CREATE_NEW fails for a name that exists. Without
	// FILE_FLAG_OPEN_REPARSE_POINT, Windows would follow a link that has the
	// name and create the file that the link names.
	handle, err := windows.CreateFile(name,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		attributes,
		windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0)
	if err != nil {
		// CREATE_NEW reports a folder, and a link that leads nowhere, with
		// ERROR_ACCESS_DENIED and not with ERROR_FILE_EXISTS (measured). The
		// name tells which one it was.
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			if _, statErr := os.Lstat(path); statErr == nil {
				return nil, fmt.Errorf("create owner-only file %q: CreateFileW: %w: %w", path, err, fs.ErrExist)
			}
		}
		return nil, fmt.Errorf("create owner-only file %q: CreateFileW: %w", path, err)
	}
	file := os.NewFile(uintptr(handle), path)
	if file == nil {
		_ = windows.CloseHandle(handle)
		return nil, fmt.Errorf("create owner-only file %q: os.NewFile took no handle", path)
	}
	return file, nil
}

// refuseStream refuses a path whose last element holds a colon. NTFS reads
// "name:stream" as a data stream of the file "name", and CreateFileW then
// opens or adds a stream of an existing file and ignores the security
// descriptor of the call (the descriptor belongs to the file, not to a
// stream).
func refuseStream(path string) error {
	last := path
	if i := strings.LastIndexAny(path, `\/`); i >= 0 {
		last = path[i+1:]
	}
	if strings.Contains(last, ":") {
		return fmt.Errorf("the last element of the path holds a colon, which names a data stream: %w", fs.ErrInvalid)
	}
	return nil
}

// IsReparsePoint reports whether the name itself is a reparse point: a
// symbolic link, a junction or another kind. GetFileAttributesW describes the
// name and does not follow a link, so a link that leads nowhere gives true. A
// path that does not exist gives an error that is fs.ErrNotExist.
func IsReparsePoint(path string) (bool, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, fmt.Errorf("read attributes of %q: %w", path, err)
	}
	attributes, err := windows.GetFileAttributes(name)
	if err != nil {
		return false, fmt.Errorf("read attributes of %q: GetFileAttributesW: %w", path, err)
	}
	return attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0, nil
}

// ProtectOwnerOnly gives a file or a folder that exists the owner-only access
// list. It does not change the owner. The caller needs the right to change
// the list: the owner of a file or folder always has it.
//
// For a folder, Windows also walks everything inside it. Each file and folder
// there loses the entries that it took from the folder before, and takes the
// three new entries. An entry that was set on such a file or folder itself
// stays. A file or folder inside whose own list takes nothing from above is
// not changed.
//
// A path that is a link names the link itself: the call changes the list of
// the link and never the list of what the link leads to, and the walk through
// a folder does not enter a link inside it (measured for symbolic links and
// junctions; SetNamedSecurityInfoW does not document it). A path that does
// not exist gives an error that is fs.ErrNotExist.
func ProtectOwnerOnly(path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return fmt.Errorf("make %q owner only: %w", path, err)
	}
	fileAttributes, err := windows.GetFileAttributes(name)
	if err != nil {
		return fmt.Errorf("make %q owner only: GetFileAttributesW: %w", path, err)
	}
	who, err := readTrustees()
	if err != nil {
		return fmt.Errorf("make %q owner only: %w", path, err)
	}
	list, err := who.accessList(fileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0)
	if err != nil {
		return fmt.Errorf("make %q owner only: %w", path, err)
	}
	// The protected flag removes the entries that come from the folder above.
	// No owner and no group is given, so both stay as they are.
	const information = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, information, nil, nil, list, nil); err != nil {
		return fmt.Errorf("make %q owner only: SetNamedSecurityInfoW: %w", path, err)
	}
	return nil
}

// Access reads the access list of a file or a folder. A path that is a link
// names the link itself, not what it leads to (measured; GetNamedSecurityInfoW
// does not document it). A path that does not exist gives an error that is
// fs.ErrNotExist.
//
// Access also reads the owner, with OWNER_SECURITY_INFORMATION, and gives its
// kind in the Owner field. A file or folder with no owner reads as owned by
// TrusteeOther.
//
// Access gives the kind of each trustee and never a name or a SID. An entry
// that neither allows nor denies in the plain way, such as an entry with a
// condition, reads as an allow entry for TrusteeOther, so a list with such an
// entry is never taken for owner only.
//
// A file or folder without an access list admits every account. Access gives
// that as one entry that allows TrusteeOther full control.
func Access(path string) (AccessList, error) {
	who, err := readTrustees()
	if err != nil {
		return AccessList{}, fmt.Errorf("read access list of %q: %w", path, err)
	}
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return AccessList{}, fmt.Errorf("read access list of %q: GetNamedSecurityInfoW: %w", path, err)
	}
	list, err := who.readList(descriptor)
	// The list was read through addresses inside the descriptor, and Windows
	// wrote those addresses where the garbage collector did not see them.
	runtime.KeepAlive(descriptor)
	if err != nil {
		return AccessList{}, fmt.Errorf("read access list of %q: %w", path, err)
	}
	return list, nil
}

// KeepsAccessLists reports whether the volume that holds a file or folder
// keeps access lists. A volume with a FAT file system keeps none: every file
// on it is open to every account, and no call of this package can change
// that. The path must exist. A path that is a link names what the link leads
// to.
func KeepsAccessLists(path string) (bool, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, fmt.Errorf("read volume flags of %q: %w", path, err)
	}
	// The handle is for questions about the file only, so it asks for the
	// least right and shares everything. FILE_FLAG_BACKUP_SEMANTICS is what
	// lets CreateFileW open a folder.
	handle, err := windows.CreateFile(name,
		windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0)
	if err != nil {
		return false, fmt.Errorf("read volume flags of %q: CreateFileW: %w", path, err)
	}
	defer func() { _ = windows.CloseHandle(handle) }()

	var flags uint32
	if err := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return false, fmt.Errorf("read volume flags of %q: GetVolumeInformationByHandleW: %w", path, err)
	}
	return flags&windows.FILE_PERSISTENT_ACLS != 0, nil
}

// AccessText records the access list of a file or a folder as text, in the
// form of a security descriptor string (SDDL). The text holds SIDs, so a caller
// stores it in a private file and never shows or logs it. RestoreAccess reads
// it back.
//
// The text keeps the own entries of the list, in their order, and the flag
// that says whether the list takes entries from the folder above. It does not
// keep the entries that come from the folder above. A file or folder without
// a list, or whose text does not read back the same, gives ErrAccessNotRecorded.
func AccessText(path string) (string, error) {
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", fmt.Errorf("record access list of %q: GetNamedSecurityInfoW: %w", path, err)
	}
	defer runtime.KeepAlive(descriptor)
	if descriptor == nil {
		return "", ErrAccessNotRecorded
	}
	control, _, err := descriptor.Control()
	if err != nil {
		return "", fmt.Errorf("record access list of %q: GetSecurityDescriptorControl: %w", path, err)
	}
	if control&windows.SE_DACL_PRESENT == 0 {
		return "", ErrAccessNotRecorded
	}
	list, _, err := descriptor.DACL()
	if err != nil {
		return "", fmt.Errorf("record access list of %q: GetSecurityDescriptorDacl: %w", path, err)
	}
	if list == nil {
		return "", ErrAccessNotRecorded
	}
	text := descriptor.String()
	if text == "" {
		return "", ErrAccessNotRecorded
	}
	parsed, err := windows.SecurityDescriptorFromString(text)
	if err != nil {
		return "", fmt.Errorf("record access list of %q: read the text back: %w", path, err)
	}
	defer runtime.KeepAlive(parsed)
	same, err := sameOwnRules(descriptor, parsed)
	if err != nil {
		return "", fmt.Errorf("record access list of %q: compare the text: %w", path, err)
	}
	if !same {
		return "", ErrAccessNotRecorded
	}
	return text, nil
}

// The errors of RestoreAccess that name no path. A caller that shows an error
// to a person shows the innermost error, so these hold the reason and nothing
// that identifies the folder.
var (
	errRecordHasNoList = errors.New("the record holds no access list")
	errListDiffers     = errors.New("the access list differs from the record")
)

// RestoreAccess puts back the access list that AccessText recorded. The
// protected flag and the own entries come back exactly. The entries that the
// folder above passes on come again from that folder, as it is at the time of
// the call. The owner and the group do not change.
//
// Windows does not document that SetNamedSecurityInfoW drops the inherited
// entries of a list it is given, so they are deleted first. The result is read
// again and compared with the record, and a difference is an error.
//
// The text holds SIDs. An error never holds the text. The innermost error of
// each failure is a Windows error or one of the sentinels above, so a caller
// that shows the innermost error shows no path either.
func RestoreAccess(path, text string) error {
	want, err := windows.SecurityDescriptorFromString(text)
	if err != nil {
		return fmt.Errorf("restore access list of %q: read the record: %w", path, err)
	}
	defer runtime.KeepAlive(want)
	control, _, err := want.Control()
	if err != nil {
		return fmt.Errorf("restore access list of %q: GetSecurityDescriptorControl: %w", path, err)
	}
	if control&windows.SE_DACL_PRESENT == 0 {
		return fmt.Errorf("restore access list: %w", errRecordHasNoList)
	}
	list, _, err := want.DACL()
	if err != nil {
		return fmt.Errorf("restore access list of %q: GetSecurityDescriptorDacl: %w", path, err)
	}
	if list == nil {
		return fmt.Errorf("restore access list: %w", errRecordHasNoList)
	}
	protected := control&windows.SE_DACL_PROTECTED != 0
	if !protected {
		if err := deleteInherited(list); err != nil {
			return fmt.Errorf("restore access list of %q: %w", path, err)
		}
	}
	information := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.UNPROTECTED_DACL_SECURITY_INFORMATION)
	if protected {
		information = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, information, nil, nil, list, nil); err != nil {
		return fmt.Errorf("restore access list of %q: SetNamedSecurityInfoW: %w", path, err)
	}
	runtime.KeepAlive(list)

	now, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("restore access list of %q: read it back: GetNamedSecurityInfoW: %w", path, err)
	}
	defer runtime.KeepAlive(now)
	same, err := sameOwnRules(now, want)
	if err != nil {
		return fmt.Errorf("restore access list of %q: compare it: %w", path, err)
	}
	if !same {
		return fmt.Errorf("restore access list: %w", errListDiffers)
	}
	return nil
}

// deleteInherited deletes each entry of the list that has the inherited flag,
// from the last to the first, so that the indexes of the others do not move.
func deleteInherited(list *windows.ACL) error {
	for index := int(list.AceCount) - 1; index >= 0; index-- {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(list, uint32(index), &ace); err != nil {
			return fmt.Errorf("GetAce: %w", err)
		}
		if ace == nil {
			return errors.New("GetAce: Windows returned no entry")
		}
		if ace.Header.AceFlags&windows.INHERITED_ACE == 0 {
			continue
		}
		if err := deleteAce(list, uint32(index)); err != nil {
			return err
		}
	}
	return nil
}

// ownEntries returns the bytes of each entry of the list that is not
// inherited, in order. The bytes are a copy, so they outlive the list.
func ownEntries(list *windows.ACL) ([][]byte, error) {
	if list == nil {
		return nil, nil
	}
	var entries [][]byte
	for index := range uint32(list.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(list, index, &ace); err != nil {
			return nil, fmt.Errorf("GetAce: %w", err)
		}
		if ace == nil {
			return nil, errors.New("GetAce: Windows returned no entry")
		}
		if ace.Header.AceFlags&windows.INHERITED_ACE != 0 {
			continue
		}
		raw := unsafe.Slice((*byte)(unsafe.Pointer(ace)), ace.Header.AceSize)
		entries = append(entries, append([]byte(nil), raw...))
	}
	return entries, nil
}

// sameOwnRules compares the protected flag and the own entries of two
// descriptors. The entries that come from the folder above do not count,
// because they depend on that folder.
func sameOwnRules(a, b *windows.SECURITY_DESCRIPTOR) (bool, error) {
	protectedA, listA, err := protectionAndList(a)
	if err != nil {
		return false, err
	}
	protectedB, listB, err := protectionAndList(b)
	if err != nil {
		return false, err
	}
	if protectedA != protectedB {
		return false, nil
	}
	ownA, err := ownEntries(listA)
	if err != nil {
		return false, err
	}
	ownB, err := ownEntries(listB)
	if err != nil {
		return false, err
	}
	if len(ownA) != len(ownB) {
		return false, nil
	}
	for index := range ownA {
		if !bytes.Equal(ownA[index], ownB[index]) {
			return false, nil
		}
	}
	return true, nil
}

// protectionAndList returns the protected flag and the list of a descriptor.
// The list is nil when the descriptor has none.
func protectionAndList(sd *windows.SECURITY_DESCRIPTOR) (bool, *windows.ACL, error) {
	control, _, err := sd.Control()
	if err != nil {
		return false, nil, fmt.Errorf("GetSecurityDescriptorControl: %w", err)
	}
	if control&windows.SE_DACL_PRESENT == 0 {
		return control&windows.SE_DACL_PROTECTED != 0, nil, nil
	}
	list, _, err := sd.DACL()
	if err != nil {
		return false, nil, fmt.Errorf("GetSecurityDescriptorDacl: %w", err)
	}
	return control&windows.SE_DACL_PROTECTED != 0, list, nil
}

// advapi32 holds DeleteAce, which x/sys does not bind.
var advapi32 = windows.NewLazySystemDLL("advapi32.dll")

var procDeleteAce = advapi32.NewProc("DeleteAce")

// deleteAce deletes the entry at the index of the list.
func deleteAce(list *windows.ACL, index uint32) error {
	if err := findProcs(procDeleteAce); err != nil {
		return fmt.Errorf("DeleteAce: %w", err)
	}
	result, _, callErr := procDeleteAce.Call(uintptr(unsafe.Pointer(list)), uintptr(index))
	runtime.KeepAlive(list)
	if !succeeded(result) {
		return fmt.Errorf("DeleteAce: %w", lastError(callErr))
	}
	return nil
}

// trustees holds the SIDs of the three trustees of an owner-only access list.
// Only AccessText turns SIDs into text, for the undo record. A SID never leaves
// this file in any other form: no code turns one into a name.
type trustees struct {
	user           *windows.SID
	system         *windows.SID
	administrators *windows.SID
	creatorOwner   *windows.SID
}

// readTrustees returns the SIDs of the user of the calling process, of the
// system account, of the administrators group and of CREATOR OWNER.
func readTrustees() (trustees, error) {
	// The value stands for the token of the calling process. It is not a
	// handle that Windows opened, so there is nothing to close.
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return trustees{}, fmt.Errorf("GetTokenInformation: %w", err)
	}
	// The SID of the answer is a part of the memory of the answer. The copy is
	// a block of its own.
	user, err := tokenUser.User.Sid.Copy()
	if err != nil {
		return trustees{}, fmt.Errorf("CopySid: %w", err)
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return trustees{}, fmt.Errorf("CreateWellKnownSid for the system account: %w", err)
	}
	administrators, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return trustees{}, fmt.Errorf("CreateWellKnownSid for the administrators group: %w", err)
	}
	creatorOwner, err := windows.CreateWellKnownSid(windows.WinCreatorOwnerSid)
	if err != nil {
		return trustees{}, fmt.Errorf("CreateWellKnownSid for CREATOR OWNER: %w", err)
	}
	return trustees{user: user, system: system, administrators: administrators, creatorOwner: creatorOwner}, nil
}

// kind returns the kind of the trustee that a SID names.
func (t trustees) kind(sid *windows.SID) Trustee {
	switch {
	case windows.EqualSid(sid, t.user):
		return TrusteeCurrentUser
	case windows.EqualSid(sid, t.system):
		return TrusteeSystem
	case windows.EqualSid(sid, t.administrators):
		return TrusteeAdministrators
	case windows.EqualSid(sid, t.creatorOwner):
		return TrusteeCreatorOwner
	default:
		return TrusteeOther
	}
}

// accessList builds the owner-only access list, for a folder or for a file.
// It is never nil when the error is nil: a nil list would give every account
// full control.
func (t trustees) accessList(folder bool) (*windows.ACL, error) {
	inheritance := uint32(windows.NO_INHERITANCE)
	if folder {
		inheritance = windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT
	}
	// An EXPLICIT_ACCESS holds the address of its SID as a number, which the
	// garbage collector does not follow. The pinner keeps each SID alive and
	// in place until SetEntriesInAclW has copied it.
	var pinner runtime.Pinner
	defer pinner.Unpin()
	sids := []*windows.SID{t.user, t.system, t.administrators}
	entries := make([]windows.EXPLICIT_ACCESS, 0, len(sids))
	for _, sid := range sids {
		pinner.Pin(sid)
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: fileAllAccess,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       inheritance,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		})
	}
	list, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return nil, fmt.Errorf("SetEntriesInAclW: %w", err)
	}
	if list == nil {
		return nil, errors.New("SetEntriesInAclW: Windows returned no access list")
	}
	return list, nil
}

// ownerOnlyAttributes returns the security attributes that give a new folder
// or a new file the owner-only access list in its creation call. The
// descriptor in them is never nil when the error is nil: without a descriptor
// the new file would take the list of its folder.
func ownerOnlyAttributes(folder bool) (*windows.SecurityAttributes, error) {
	who, err := readTrustees()
	if err != nil {
		return nil, err
	}
	list, err := who.accessList(folder)
	if err != nil {
		return nil, err
	}
	absolute, err := windows.NewSecurityDescriptor()
	if err != nil {
		return nil, fmt.Errorf("InitializeSecurityDescriptor: %w", err)
	}
	if err := absolute.SetDACL(list, true, false); err != nil {
		return nil, fmt.Errorf("SetSecurityDescriptorDacl: %w", err)
	}
	// Without this flag Windows adds the entries that the folder above passes
	// on to the list of the new file or folder.
	if err := absolute.SetControl(windows.SE_DACL_PROTECTED, windows.SE_DACL_PROTECTED); err != nil {
		return nil, fmt.Errorf("SetSecurityDescriptorControl: %w", err)
	}
	// The descriptor above holds the address of the list, and Windows wrote
	// that address where the garbage collector did not see it. The
	// self-relative form is one block of memory that holds the list itself,
	// so the creation call depends on that one block only.
	descriptor, err := absolute.ToSelfRelative()
	runtime.KeepAlive(list)
	if err != nil {
		return nil, fmt.Errorf("MakeSelfRelativeSD: %w", err)
	}
	if descriptor == nil {
		return nil, errors.New("MakeSelfRelativeSD: Windows returned no security descriptor")
	}
	return &windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: descriptor,
	}, nil
}

// readList turns the access list of a security descriptor into an AccessList.
// A nil descriptor is a file or folder without a security descriptor.
func (t trustees) readList(descriptor *windows.SECURITY_DESCRIPTOR) (AccessList, error) {
	if descriptor == nil {
		return openToAll(), nil
	}
	owner := TrusteeOther
	ownerSID, _, err := descriptor.Owner()
	if err != nil {
		return AccessList{}, fmt.Errorf("GetSecurityDescriptorOwner: %w", err)
	}
	if ownerSID != nil {
		owner = t.kind(ownerSID)
	}
	list, err := t.readDACL(descriptor)
	list.Owner = owner
	return list, err
}

// readDACL reads the entries of the descriptor. The owner is not set.
func (t trustees) readDACL(descriptor *windows.SECURITY_DESCRIPTOR) (AccessList, error) {
	control, _, err := descriptor.Control()
	if err != nil {
		return AccessList{}, fmt.Errorf("GetSecurityDescriptorControl: %w", err)
	}
	if control&windows.SE_DACL_PRESENT == 0 {
		return openToAll(), nil
	}
	list, _, err := descriptor.DACL()
	if err != nil {
		return AccessList{}, fmt.Errorf("GetSecurityDescriptorDacl: %w", err)
	}
	protected := control&windows.SE_DACL_PROTECTED != 0
	if list == nil {
		// The descriptor says that it has a list, and holds none.
		open := openToAll()
		open.Protected = protected
		return open, nil
	}
	result := AccessList{Protected: protected, Entries: make([]AccessEntry, 0, list.AceCount)}
	for index := range uint32(list.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(list, index, &ace); err != nil {
			return AccessList{}, fmt.Errorf("GetAce: %w", err)
		}
		if ace == nil {
			return AccessList{}, errors.New("GetAce: Windows returned no entry")
		}
		entry, err := t.entry(ace)
		if err != nil {
			return AccessList{}, fmt.Errorf("entry %d of %d: %w", index+1, list.AceCount, err)
		}
		result.Entries = append(result.Entries, entry)
	}
	return result, nil
}

// sidHeaderSize is the size of a SID without its sub-authorities: the
// revision, the count of the sub-authorities and the authority.
const sidHeaderSize = 8

// entry reads one entry of an access list. Windows gives every kind of entry
// through the structure of an allow entry: the header and the mask are at the
// same place in all of them.
func (t trustees) entry(ace *windows.ACCESS_ALLOWED_ACE) (AccessEntry, error) {
	sidOffset := unsafe.Offsetof(ace.SidStart)
	size := uintptr(ace.Header.AceSize)
	if size < sidOffset {
		return AccessEntry{}, errors.New("the entry is shorter than its header and its mask")
	}
	entry := AccessEntry{
		FullControl: hasFullControl(uint32(ace.Mask)),
		Mask:        uint32(ace.Mask),
		Inherited:   ace.Header.AceFlags&windows.INHERITED_ACE != 0,
	}
	switch ace.Header.AceType {
	case windows.ACCESS_ALLOWED_ACE_TYPE:
		entry.Allow = true
	case windows.ACCESS_DENIED_ACE_TYPE:
	default:
		// Another kind of entry can give rights by a rule that this package
		// does not read, and its SID can be at another place. It reads as an
		// allow entry for TrusteeOther, which no caller takes for harmless.
		entry.Allow = true
		return entry, nil
	}
	// The SID must lie inside the entry before any call reads it.
	sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if size < sidOffset+sidHeaderSize || !sid.IsValid() || size < sidOffset+uintptr(sid.Len()) {
		return AccessEntry{}, errors.New("the entry does not hold a whole SID")
	}
	entry.Trustee = t.kind(sid)
	return entry, nil
}
