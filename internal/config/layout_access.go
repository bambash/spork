package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bambash/spork/internal/winsys"
)

// The stable codes of the Problems that Ensure returns for the access rules of
// the home.
const (
	// CodeHomeUnprotected: the run folder holds the admin token, and Spork
	// cannot make it private to the current account.
	CodeHomeUnprotected = "home_unprotected"
	// CodeHomeOpen: another account can change the home folder, or the
	// engines or tools folder in it. Spork runs programs from them as the
	// user.
	CodeHomeOpen = "home_open"
)

// folderOps holds the steps of Ensure that depend on the system. Tests pass
// fakes.
type folderOps struct {
	// ownerOnly is false on a system where a folder mode keeps a folder
	// private. Ensure then makes every folder with mode 0o700 and calls
	// nothing else below.
	ownerOnly bool
	mkdirAll  func(path string, perm os.FileMode) error
	// mkdirOwnerOnly makes one folder with an owner-only access list.
	mkdirOwnerOnly func(path string) error
	access         func(path string) (winsys.AccessList, error)
	protect        func(path string) error
	keeps          func(path string) (bool, error)
	// reparse reports whether the name itself is a reparse point: a symbolic
	// link, a junction or another kind. It does not follow the name.
	reparse func(path string) (bool, error)
	// profile returns the folder of the user's profile.
	profile func() (string, error)
	// openness reads one folder with the rule of CheckHomeAccess. It does not
	// follow a link: the caller resolves the link first.
	openness func(path string) (Openness, error)
	// resolve returns the folder that a path leads to, with each link on the
	// way followed.
	resolve func(path string) (string, error)
}

// makeHome makes the home folder and its parents. Spork gives the home an
// owner-only access list only when it makes the folder itself and the folder
// is not under the user's profile, where the rules of the parents already
// admit the owner only. A home that exists is never changed: the user may
// share it on purpose.
func (l Layout) makeHome(ops folderOps) error {
	if !ops.ownerOnly {
		return ops.mkdirAll(l.Home, 0o700)
	}
	if _, err := os.Stat(l.Home); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return ops.mkdirAll(l.Home, 0o700)
	}
	// A profile that cannot be found counts as no profile: the folder is then
	// made private, which is the safe side.
	if profile, err := ops.profile(); err == nil && isUnder(profile, l.Home) {
		return ops.mkdirAll(l.Home, 0o700)
	}
	if err := ops.mkdirAll(filepath.Dir(l.Home), 0o700); err != nil {
		return err
	}
	err := ops.mkdirOwnerOnly(l.Home)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return nil
	}
	if keeps, keepsErr := ops.keeps(filepath.Dir(l.Home)); keepsErr == nil && !keeps {
		return noAccessLists(l.Home)
	}
	return err
}

// makeRun makes the run folder, or makes the one that exists owner only, and
// then checks the result. The folder is Spork's own, wherever the home is. The
// home folder exists.
//
// A run folder that is a reparse point is refused, and so is one that another
// account owns: the owner of a folder can change its list at any time, and a
// link can lead the daemon's files into a folder that somebody else controls.
// Spork never changes the list of such a folder.
func (l Layout) makeRun(ops folderOps) error {
	run := l.RunDir()
	if !ops.ownerOnly {
		return ops.mkdirAll(run, 0o700)
	}
	keeps, err := ops.keeps(l.Home)
	if err != nil {
		return unprotected(run, fmt.Errorf("check the volume: %w", err))
	}
	if !keeps {
		return noAccessLists(l.Home)
	}
	reparse, err := ops.reparse(run)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		err = ops.mkdirOwnerOnly(run)
		if err != nil && !errors.Is(err, fs.ErrExist) {
			return unprotected(run, err)
		}
	case err != nil:
		return unprotected(run, fmt.Errorf("read the attributes: %w", err))
	case reparse:
		return unprotected(run, errors.New("the folder is a link, and Spork does not use a link for it"))
	}
	if info, err := os.Lstat(run); err == nil && !info.IsDir() {
		// A file has the name. MkdirAll says what is wrong.
		return ops.mkdirAll(run, 0o700)
	}
	list, err := ops.access(run)
	if err != nil {
		return unprotected(run, fmt.Errorf("read the access list: %w", err))
	}
	if !list.OwnedByTrusted() {
		return unprotected(run, errors.New("the folder is owned by another account, which can change who may open it"))
	}
	if !list.OwnerOnly() {
		if err := ops.protect(run); err != nil {
			return unprotected(run, err)
		}
		// Read the list again: the call must have made it what Spork wants.
		if list, err = ops.access(run); err != nil {
			return unprotected(run, fmt.Errorf("read the access list: %w", err))
		}
		if !list.OwnerOnly() {
			return unprotected(run, errors.New("the access list is still not owner only after Spork set it"))
		}
	}
	return l.checkRunContents(ops)
}

// checkRunContents walks the run folder without following links. Every entry
// inside must be owned by the current user, the system account or the
// administrators group, and must be owner only or hold nothing but entries
// that it inherited for those three. An entry with a list of its own that
// admits others stays open after the list of the folder is set, so it is an
// error. The error names the entry by its path under the home.
func (l Layout) checkRunContents(ops folderOps) error {
	run := l.RunDir()
	return filepath.WalkDir(run, func(path string, entry fs.DirEntry, walkErr error) error {
		if path == run {
			return walkErr
		}
		name := path
		if rel, err := filepath.Rel(l.Home, path); err == nil {
			name = rel
		}
		if walkErr != nil {
			return unprotected(run, fmt.Errorf("list %s: %w", name, walkErr))
		}
		list, err := ops.access(path)
		if err != nil {
			return unprotected(run, fmt.Errorf("read the access list of %s: %w", name, err))
		}
		if !list.OwnerOnly() && !list.InheritsOwnerOnly() {
			return unprotected(run, fmt.Errorf("%s can be opened by another account, or is owned by one", name))
		}
		return nil
	})
}

// refuseOpen returns a Problem with the code CodeHomeOpen when another account
// can change the home, engines or tools folder, by the rule of
// CheckHomeAccess. Ensure calls it after it has made the home and before it
// makes anything inside, so it adds nothing to a home that it refuses. It
// changes no list and no mode.
//
// A folder that does not exist yet passes: Ensure makes it inside a home that
// passed, and it takes the rules of that home. A folder whose rules cannot be
// read passes too: a failed read is no proof that the folder is open, and
// Doctor reports it as a warning. The run folder keeps its own rule, which
// refuses a list that it cannot read. A home on a volume without access lists
// is left to that rule as well, so it keeps the code CodeHomeUnprotected.
func (l Layout) refuseOpen(ops folderOps) error {
	access, err := checkHomeAccess(l, ops)
	if err != nil {
		// ensure checks for a full path first, so this is not expected.
		return Problem{
			Code:    CodeHomeNotResolved,
			Message: fmt.Sprintf("Spork cannot check the home directory %s: %s.", quote(l.Home), err),
		}.withCause(err)
	}
	paths := map[string]string{
		RoleHome:    l.Home,
		RoleEngines: l.EnginesDir(),
		RoleTools:   l.ToolsDir(),
	}
	for _, folder := range access.Folders {
		switch {
		case folder.Err != nil:
		case folder.NoAccessLists && folder.Role == RoleHome:
		case folder.NoAccessLists:
			return openFolder(folder.Role, paths[folder.Role], true)
		case folder.Open.Change:
			return openFolder(folder.Role, paths[folder.Role], false)
		}
	}
	return nil
}

// openFolder is the error of Ensure for a folder that Spork runs programs from
// and that another account can change. The message names the folder and no
// account. The home folder has its own message: Doctor can make it private.
func openFolder(role, dir string, noAccessLists bool) error {
	if noAccessLists {
		return Problem{
			Code: CodeHomeOpen,
			Message: fmt.Sprintf("The folder %s is on a volume that keeps no access lists, so every account on this computer can change the programs that Spork runs from it. Set %s to a folder on an NTFS volume.",
				dir, EnvHome),
		}
	}
	if role == RoleHome {
		return Problem{
			Code: CodeHomeOpen,
			Message: fmt.Sprintf("Other accounts on this computer can change files in the folder %s, and Spork runs programs from it as you. Run spork doctor --fix home-private to make the folder private, or set %s to a folder that does not exist yet, and Spork creates it private to your account. Run spork doctor --check home-access to see what is open.",
				dir, EnvHome),
		}
	}
	return Problem{
		Code: CodeHomeOpen,
		Message: fmt.Sprintf("Other accounts on this computer can change files in the folder %s, and Spork runs programs from it as you. Set %s to a folder that does not exist yet, and Spork creates it private to your account. Run spork doctor --check home-access to see what is open.",
			dir, EnvHome),
	}
}

// noAccessLists is the error of Ensure for a home on a volume that keeps no
// access lists.
func noAccessLists(home string) error {
	return Problem{
		Code: CodeHomeUnprotected,
		Message: fmt.Sprintf("Spork cannot keep its files private in %s: the volume keeps no access lists (a FAT volume, for example), so every account on this computer could read the admin token. Set %s to a folder on an NTFS volume.",
			quote(home), EnvHome),
	}
}

// unprotected is the error of Ensure for a run folder that cannot be made
// private.
func unprotected(run string, cause error) error {
	return Problem{
		Code: CodeHomeUnprotected,
		Message: fmt.Sprintf("Spork cannot make the folder %s private to your account, so other accounts on this computer might read the admin token: %s. Check that your account owns the folder and can change its permissions, or set %s to another folder.",
			run, systemReason(cause)+".", EnvHome),
	}.withCause(cause)
}

// isUnder reports whether child is parent or a folder below it. It treats
// both as Windows paths: it takes "\" and "/" as separators, resolves "." and
// "..", and compares the elements without regard to case, the volume name
// included. It does not follow links. The text is not compared as a prefix, so
// "C:\Users\ada" is not a parent of "C:\Users\adam".
func isUnder(parent, child string) bool {
	p, c := splitWindowsPath(parent), splitWindowsPath(child)
	if len(p) == 0 || len(c) < len(p) {
		return false
	}
	for i := range p {
		if !strings.EqualFold(p[i], c[i]) {
			return false
		}
	}
	return true
}

// splitWindowsPath returns the elements of a path, the volume first. A path
// with no elements gives nil.
func splitWindowsPath(path string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '\\' || r == '/' }) {
		switch part {
		case ".":
		case "..":
			if len(out) > 1 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, part)
		}
	}
	return out
}
