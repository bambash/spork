package config

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/bambash/spork/internal/winsys"
)

// HomePrivacy makes the home folder private to the account of the user, and
// puts its old access rights back. It changes the home folder only: never its
// parent, and never a link. Files inside take their rights from the home
// folder, so they follow it.
//
// The steps of the system are in home_private_windows.go and
// home_private_other.go. Tests pass fakes.

// CodeHomeNotChangeable is the code of a Problem that says Spork cannot change
// who can open the home folder. Such a Problem never holds a path, a file
// name or an account name.
const CodeHomeNotChangeable = "home_not_changeable"

// ErrHomeNotRestored marks a failed change whose old rights Spork could not
// put back. The undo record is still needed then.
var ErrHomeNotRestored = errors.New("the old access rights are not back")

// errStillOpen is the reason of a change that did not make the home private.
var errStillOpen = errors.New("the folder or a file in it is still open to another account")

// elsewhere tells the user how to get a home that Spork can make private.
const elsewhere = "Set SPORK_HOME to a folder that does not exist yet, and Spork creates it private to your account."

// HomeState is who can open the home folder now.
type HomeState struct {
	// Private is true when the rights are exactly the ones that MakePrivate
	// sets.
	Private bool
	// Open is what other accounts can do with the home folder.
	Open Openness
}

// privacyOps holds the steps of the system for the home folder. Tests pass
// fakes.
type privacyOps struct {
	// admits names the accounts that keep access after the change. It is
	// for a message.
	admits string
	// caseless is true on a system whose names do not differ by case.
	caseless bool
	// recordPrefix starts every record that the system writes. A record with
	// another start is from another system.
	recordPrefix string
	// link reports whether the name itself is a link.
	link func(path string) (bool, error)
	// keeps reports whether the volume keeps the rights that Spork sets.
	keeps func(path string) (bool, error)
	// owned reports whether the owner is an account that Spork trusts.
	owned func(path string) (bool, error)
	// profile returns the folder of the user's profile.
	profile func() (string, error)
	// openness reads the folder with the rule of the access checks.
	openness func(path string) (Openness, error)
	// private reports whether the rights are exactly the ones MakePrivate sets.
	private func(path string) (bool, error)
	// access reads the list of one entry inside. Nil means that the mode of
	// the home covers what is inside.
	access func(path string) (winsys.AccessList, error)
	// protect makes the folder private.
	protect func(path string) error
	// record returns the text that restore needs, with the recordPrefix.
	record func(path string) (string, error)
	// restore puts back the rights of a record that record returned.
	restore func(path, record string) error
}

// HomePrivacy is the home folder of a Layout, and the steps to make it
// private.
type HomePrivacy struct {
	layout Layout
	ops    privacyOps
}

// NewHomePrivacy returns the privacy steps for the home folder of l.
func NewHomePrivacy(l Layout) *HomePrivacy {
	return &HomePrivacy{layout: l, ops: privacySystem()}
}

// newHomePrivacy is NewHomePrivacy with the steps given. Tests use it.
func newHomePrivacy(l Layout, ops privacyOps) *HomePrivacy {
	return &HomePrivacy{layout: l, ops: ops}
}

// Folder returns the home folder, cleaned.
func (p *HomePrivacy) Folder() string { return filepath.Clean(p.layout.Home) }

// Admits names the accounts that keep access after the change.
func (p *HomePrivacy) Admits() string { return p.ops.admits }

// refuse returns a Problem with the code CodeHomeNotChangeable. The cause, when
// there is one, stays reachable with errors.Is.
func refuse(message string, cause error) error {
	problem := Problem{Code: CodeHomeNotChangeable, Message: message}
	if cause == nil {
		return problem
	}
	return problem.withCause(cause)
}

// notReadable is the refusal for a system error on the home folder.
func notReadable(err error) error {
	return refuse(fmt.Sprintf("Spork cannot read the access rights of the home directory: %s.", systemReason(err)), err)
}

// Refusal returns the reason why Spork cannot make the home folder private, or
// nil. It runs the cheap tests in order and never walks the folder. It does not
// change anything.
func (p *HomePrivacy) Refusal() error {
	home := p.Folder()
	link, err := p.ops.link(home)
	if errors.Is(err, fs.ErrNotExist) {
		return refuse("The home directory does not exist yet. Spork makes it at its first start.", nil)
	}
	if err != nil {
		return notReadable(err)
	}
	if link {
		return refuse("The home directory is a link, and Spork does not change the access rights of a link or of the folder behind it. "+elsewhere, nil)
	}
	if filepath.Dir(home) == home || p.profileInside(home) {
		return refuse("The home directory is the root of a drive, your user folder, or a folder above it, so it holds more than Spork. "+elsewhere, nil)
	}
	keeps, err := p.ops.keeps(home)
	if err != nil {
		return notReadable(err)
	}
	if !keeps {
		return refuse("The home directory is on a volume that keeps no access rights that Spork can set, such as a FAT volume or a Windows drive in WSL. Set SPORK_HOME to a folder on an NTFS volume, or on a disk of Linux.", nil)
	}
	owned, err := p.ops.owned(home)
	if err != nil {
		return notReadable(err)
	}
	if !owned {
		return refuse("Another account owns the home directory and can change its access rights at any time. "+elsewhere, nil)
	}
	unknown, linked, err := p.scanTop(home)
	if err != nil {
		return refuse(fmt.Sprintf("Spork cannot list the home directory: %s.", systemReason(err)), err)
	}
	switch {
	case unknown == 1:
		return refuse("The home directory holds 1 file or folder that Spork does not know, so another program may use it. Move it out and run the fix again.", nil)
	case unknown > 1:
		return refuse(fmt.Sprintf("The home directory holds %d files or folders that Spork does not know, so another program may use them. Move them out and run the fix again.", unknown), nil)
	case linked:
		return refuse("A folder of Spork in the home directory is a link, so the access rights of the home directory do not protect it. "+elsewhere, nil)
	}
	open, err := p.ops.openness(home)
	if err != nil {
		return notReadable(err)
	}
	if !open.Change && !open.Read {
		return refuse("Other accounts cannot open the home directory, so there is nothing to change.", nil)
	}
	return nil
}

// profileInside reports whether the user's profile is the home or lies below
// it. A profile that cannot be found is not inside.
func (p *HomePrivacy) profileInside(home string) bool {
	profile, err := p.ops.profile()
	if err != nil {
		return false
	}
	return contains(home, profile)
}

// contains reports whether child is parent or a folder below it.
func contains(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// scanTop counts the entries of the home that Spork does not know, and reports
// whether an entry is a link or another kind that a link can be.
func (p *HomePrivacy) scanTop(home string) (unknown int, linked bool, err error) {
	entries, err := os.ReadDir(home)
	if err != nil {
		return 0, false, err
	}
	known := p.knownNames()
	for _, entry := range entries {
		if !p.isKnown(entry.Name(), known) {
			unknown++
		}
		if entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			linked = true
		}
	}
	return unknown, linked, nil
}

// knownNames returns the names and the prefixes that Spork uses at the top of
// the home. The prefixes end with a dot, or are the start of a temporary name.
func (p *HomePrivacy) knownNames() []string {
	l := p.layout
	paths := []string{
		l.ConfigFile(), l.RunDir(), l.StateDir(), l.RecipesDir(),
		l.EnginesDir(), l.ToolsDir(), l.LogsDir(), l.CacheDir(), l.HistoryDir(),
	}
	names := make([]string, 0, len(paths)+2)
	for _, path := range paths {
		names = append(names, filepath.Base(path))
	}
	// The temporary files of a write start with the same prefix as the
	// settings file, and the Doctor journal writes its temporary file with a
	// dot.
	names = append(names, filepath.Base(l.ConfigFile())+".", ".doctor-")
	return names
}

// isKnown reports whether a top-level name is one that Spork uses. A name in
// the list that ends with a dot or a dash is a prefix.
func (p *HomePrivacy) isKnown(name string, known []string) bool {
	name = p.fold(name)
	for _, k := range known {
		k = p.fold(k)
		if strings.HasSuffix(k, ".") || strings.HasSuffix(k, "-") {
			if strings.HasPrefix(name, k) {
				return true
			}
			continue
		}
		if name == k {
			return true
		}
	}
	return false
}

// fold returns the text in the form that names compare in on this system.
func (p *HomePrivacy) fold(s string) string {
	if p.ops.caseless {
		return strings.ToLower(s)
	}
	return s
}

// staysOpen reports whether an entry inside admits another account after the
// home is private: another owner, or an allow entry that does not come from
// the home.
func staysOpen(list winsys.AccessList) bool {
	if !list.OwnedByTrusted() {
		return true
	}
	for _, e := range list.Entries {
		if e.Allow && admitsOthers(e.Trustee) && (!e.Inherited || list.Protected) {
			return true
		}
	}
	return false
}

// Check returns nil when the home folder can be made private. It runs
// Refusal, then it walks the folder and counts what would stay open. It
// changes nothing. A cancelled context returns its error.
func (p *HomePrivacy) Check(ctx context.Context) error {
	if err := p.Refusal(); err != nil {
		return err
	}
	count, err := p.countOpen(ctx, p.Folder(), staysOpen)
	if err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	if count == 1 {
		return refuse("The home directory holds 1 file or folder that another account owns or can open by a rule of its own, so a private home directory does not protect it. "+elsewhere, nil)
	}
	return refuse(fmt.Sprintf("The home directory holds %d files or folders that another account owns or can open by a rule of their own, so a private home directory does not protect them. %s", count, elsewhere), nil)
}

// countOpen counts the entries inside the home for which open is true. With
// the access list of each entry, it walks the folder without following a
// link. Without it, which is the mode system, it counts the engines and tools
// folders that another account can change. An entry that vanishes is skipped.
func (p *HomePrivacy) countOpen(ctx context.Context, home string, open func(winsys.AccessList) bool) (int, error) {
	if p.ops.access == nil {
		return p.countModeOpen(home)
	}
	count := 0
	err := filepath.WalkDir(home, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == home {
			if walkErr != nil {
				return refuse(fmt.Sprintf("Spork cannot list the home directory: %s.", systemReason(walkErr)), walkErr)
			}
			return nil
		}
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			return refuse(fmt.Sprintf("Spork cannot read the access rights of a file in the home directory: %s.", systemReason(walkErr)), walkErr)
		}
		list, err := p.ops.access(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return refuse(fmt.Sprintf("Spork cannot read the access rights of a file in the home directory: %s.", systemReason(err)), err)
		}
		if open(list) {
			count++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

// countModeOpen counts the engines and tools folders that another account can
// change. A read right does not count: mode 0700 on the home blocks it.
func (p *HomePrivacy) countModeOpen(home string) (int, error) {
	l := Layout{Home: home}
	count := 0
	for _, dir := range []string{l.EnginesDir(), l.ToolsDir()} {
		open, err := p.ops.openness(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, refuse(fmt.Sprintf("Spork cannot read the access rights of a file in the home directory: %s.", systemReason(err)), err)
		}
		if open.Change {
			count++
		}
	}
	return count, nil
}

// verify checks that the home is private, and that no entry inside is open to
// another account. The caller passes a context that does not end.
func (p *HomePrivacy) verify(ctx context.Context, home string) error {
	private, err := p.ops.private(home)
	if err != nil {
		return err
	}
	if !private {
		return errStillOpen
	}
	if p.ops.access == nil {
		return nil
	}
	count, err := p.countOpen(ctx, home, func(list winsys.AccessList) bool {
		o := accessOpenness(list)
		return o.Change || o.Read
	})
	if err != nil {
		return err
	}
	if count > 0 {
		return errStillOpen
	}
	return nil
}

// target checks that folder is the home folder of this Layout. The undo
// record names the folder of the fix, and a change never goes to another.
func (p *HomePrivacy) target(folder string) error {
	home := p.Folder()
	if p.fold(filepath.Clean(folder)) != p.fold(home) {
		return refuse("The undo journal names another folder than the home directory that Spork uses now. Spork changed nothing. Set SPORK_HOME to the folder of the fix, then run the undo again.", nil)
	}
	// A link at the home reads the list of the link itself. Changing or
	// restoring through it would touch a folder that the fix did not name.
	link, err := p.ops.link(home)
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return notReadable(err)
	case err == nil && link:
		return refuse("The home directory is a link, and Spork does not change the access rights of a link or of the folder behind it. Spork changed nothing.", nil)
	}
	return nil
}

// State returns who can open the home folder now. folder must be the home
// folder.
func (p *HomePrivacy) State(folder string) (HomeState, error) {
	if err := p.target(folder); err != nil {
		return HomeState{}, err
	}
	home := p.Folder()
	open, err := p.ops.openness(home)
	if err != nil {
		return HomeState{}, notReadable(err)
	}
	private, err := p.ops.private(home)
	if err != nil {
		return HomeState{}, notReadable(err)
	}
	return HomeState{Private: private, Open: open}, nil
}

// Record returns the text that Restore needs to put back the rights of the
// home folder as they are now. The text holds SIDs on Windows, so the caller
// stores it in the journal only.
func (p *HomePrivacy) Record(folder string) (string, error) {
	if err := p.target(folder); err != nil {
		return "", err
	}
	return p.record()
}

// record returns the record of the home folder, or the Problem that says Spork
// changed nothing.
func (p *HomePrivacy) record() (string, error) {
	text, err := p.ops.record(p.Folder())
	if err != nil {
		return "", refuse("Spork cannot record the access rights of the home directory exactly, so an undo could not put them back. Spork changed nothing. "+elsewhere, err)
	}
	return text, nil
}

// MakePrivate makes the home folder private. It checks the home, records the
// old rights, makes the change, and verifies the result. When a step after the
// record fails, it puts the old rights back and returns the reason. A cancelled
// context does not stop the verification, so a change that was made is always
// checked.
func (p *HomePrivacy) MakePrivate(ctx context.Context, folder string) error {
	if err := p.target(folder); err != nil {
		return err
	}
	if err := p.Refusal(); err != nil {
		return err
	}
	home := p.Folder()
	before, err := p.record()
	if err != nil {
		return err
	}
	if err := p.ops.protect(home); err != nil {
		return p.putBack(home, before, err, errors.Is(err, fs.ErrPermission))
	}
	if err := p.verify(context.WithoutCancel(ctx), home); err != nil {
		return p.putBack(home, before, err, false)
	}
	return nil
}

// putBack restores the record after a failed change, and returns the reason of
// the failure with the state of the restore.
func (p *HomePrivacy) putBack(home, before string, cause error, permission bool) error {
	if err := p.ops.restore(home, before); err != nil {
		return refuse(fmt.Sprintf("Spork could not make the home directory private, and could not put the old access rights back: %s. Run spork doctor --undo home-private, then check who can open the folder.", systemReason(err)), ErrHomeNotRestored)
	}
	if permission {
		return refuse("The system refused the change of the home directory. Your account needs the right to change its permissions. On Windows, run the command in a terminal that runs as administrator. The access rights are as they were before.", cause)
	}
	return refuse(fmt.Sprintf("Spork could not make the home directory private: %s. The access rights are as they were before.", systemReason(cause)), cause)
}

// Restore puts back the rights of the home folder from a record that Record
// returned. folder must be the home folder.
func (p *HomePrivacy) Restore(folder, record string) error {
	if err := p.target(folder); err != nil {
		return err
	}
	if !strings.HasPrefix(record, p.ops.recordPrefix) {
		return refuse("The undo record is from another system, so Spork cannot use it here. Spork changed nothing.", nil)
	}
	if err := p.ops.restore(p.Folder(), record); err != nil {
		return refuse(fmt.Sprintf("Spork could not put the old access rights of the home directory back: %s. The undo record stays in the journal.", systemReason(err)), err)
	}
	return nil
}
