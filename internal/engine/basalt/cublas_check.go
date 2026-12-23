package basalt

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// maxFolderEntries bounds the entries that the folder check reads. A folder
// with more entries is refused, so the check never scans a folder without end.
const maxFolderEntries = 4096

// maxLinkHops bounds the links that the check follows from one entry.
const maxLinkHops = 16

// loaderSubfolders are the subfolders that the loader of Linux searches inside
// a folder of its search list, before the folder itself. A folder that holds
// one is refused. glibc added glibc-hwcaps in version 2.33, and stopped
// searching tls in version 2.37. An older loader also searches the subfolders
// that are named for the processor and its features, and the check cannot name
// them all. So every subfolder must pass the owner rule, and the check does not
// look inside a subfolder.
var loaderSubfolders = []string{"glibc-hwcaps", "tls"}

// entryKind is what an entry of a folder is, without its links followed.
type entryKind int

const (
	kindOther entryKind = iota
	kindFile
	kindLink
	kindDir
)

// entryInfo is what the folder check reads of one entry.
type entryInfo struct {
	Kind entryKind
	// Owner is the owner id. Known is false when the system gives none.
	Owner int
	Known bool
	// Mode holds the permission bits.
	Mode fs.FileMode
}

// folderSystem is the disk as the folder check sees it. The system version is
// in cublas_fs_other.go. A test gives a fake, so every rule runs on any system.
type folderSystem interface {
	// Resolve returns the path that a path leads to after its links are
	// followed. It fails when the path does not exist.
	Resolve(path string) (string, error)
	// Entries returns the names of the entries directly in dir, at most
	// limit+1 of them.
	Entries(dir string, limit int) ([]string, error)
	// Lstat returns the entry at path, without following a link.
	Lstat(path string) (entryInfo, error)
	// Readlink returns the target of the link at path.
	Readlink(path string) (string, error)
}

// safeOwnership is the owner rule: the owner is known, it is root or me, and
// no group or world write bit is set. A link has no mode of its own, so a link
// gets ownerOnly instead.
func safeOwnership(uid int, known bool, mode fs.FileMode, me int) bool {
	return known && mode.Perm()&0o022 == 0 && (uid == 0 || uid == me)
}

// ownerOnly is the owner rule for a link: root or me owns it.
func ownerOnly(uid int, known bool, me int) bool {
	return known && (uid == 0 || uid == me)
}

// checkLoaderFolder checks a folder that the loader of Linux would search, and
// returns its resolved path: the path with every link followed. The resolved
// path is the one that goes into the variable. label names the folder in the
// messages, and key is the setting or the code that the error names. me is the
// user of the daemon.
//
// The rules, in order: a full path without "..", a path that exists, no colon,
// semicolon or dollar sign in the resolved path, a folder that me or root owns
// without a group or world write bit, at most maxFolderEntries entries, both
// libraries in the folder, no subfolder that the loader searches first, and
// for each entry that the loader can take a library from: a file with the owner
// rule, or a link that leads to a file with the owner rule inside the folder.
// Entries of other kinds are refused, because the loader takes a library from
// any of them.
func checkLoaderFolder(sys folderSystem, folder, label, key string, me int) (string, error) {
	fail := func(format string, args ...any) error {
		return engine.NewError(CodeCublasDir, key, format, args...)
	}
	if !filepath.IsAbs(folder) {
		return "", fail("%s is not a full path. Give the folder with its full path, from the root.", label)
	}
	if slices.Contains(strings.Split(filepath.ToSlash(folder), "/"), "..") {
		return "", fail("%s has \"..\" in its path. Give the folder without \"..\".", label)
	}
	resolved, err := sys.Resolve(folder)
	if err != nil {
		return "", fail("%s does not exist, or a link in its path does not lead to a folder. Make it a folder that holds both libraries.", label)
	}
	if !plainLoaderFolder(resolved) {
		return "", fail("%s leads to a folder with a colon, a semicolon or a dollar sign in its path. The loader of Linux cannot take such a folder. Use a folder without these characters.", label)
	}
	dir, err := sys.Lstat(resolved)
	if err != nil {
		return "", fail("Spork cannot read %s.", label)
	}
	if dir.Kind != kindDir {
		return "", fail("%s is not a folder.", label)
	}
	if !safeOwnership(dir.Owner, dir.Known, dir.Mode, me) {
		return "", fail("another account can change %s. Run \"chmod go-w\" on the folder, and make sure that your account or root owns it.", label)
	}
	names, err := sys.Entries(resolved, maxFolderEntries)
	if err != nil {
		return "", fail("Spork cannot list %s.", label)
	}
	if len(names) > maxFolderEntries {
		return "", fail("%s holds more than %d entries. Keep only the libraries that Basalt needs in it.", label, maxFolderEntries)
	}
	for _, name := range LoaderLibraries() {
		if !slices.Contains(names, name) {
			return "", fail("%s has no file %s. Put %s into the folder.", label, name, strings.Join(LoaderLibraries(), " and "))
		}
	}
	for _, name := range names {
		if slices.Contains(loaderSubfolders, name) {
			return "", fail("%s holds %s. The loader of Linux searches that folder first, so Spork does not load from %s. Remove it from the folder.", label, name, label)
		}
		if err := checkEntry(sys, resolved, name, label, key, me); err != nil {
			return "", err
		}
	}
	return resolved, nil
}

// checkEntry applies the rules to one entry of the folder at dir. A subfolder
// must pass the owner rule, and its files are not read.
func checkEntry(sys folderSystem, dir, name, label, key string, me int) error {
	fail := func(format string, args ...any) error {
		return engine.NewError(CodeCublasDir, key, format, args...)
	}
	path := filepath.Join(dir, name)
	info, err := sys.Lstat(path)
	if err != nil {
		return fail("Spork cannot read %s in %s.", name, label)
	}
	switch info.Kind {
	case kindDir:
		if !safeOwnership(info.Owner, info.Known, info.Mode, me) {
			return fail("another account can change the folder %s in %s. An older loader of Linux searches such a folder. Run \"chmod go-w\" on it, or remove it.", name, label)
		}
		return nil
	case kindFile:
		if !safeOwnership(info.Owner, info.Known, info.Mode, me) {
			return fail("another account can change the file %s in %s, so Spork does not load libraries from it. Run \"chmod go-w\" on the file, and make sure that your account or root owns it.", name, label)
		}
		return nil
	case kindLink:
		return checkLink(sys, dir, name, label, key, me)
	}
	return fail("%s in %s is not a regular file or a link. Remove it from the folder.", name, label)
}

// checkLink follows the chain of links from the entry name in dir, and checks
// each link and the file at the end. Every hop must stay in dir: a chain that
// leaves the folder and comes back is refused too.
func checkLink(sys folderSystem, dir, name, label, key string, me int) error {
	fail := func(format string, args ...any) error {
		return engine.NewError(CodeCublasDir, key, format, args...)
	}
	cur := filepath.Join(dir, name)
	for hop := 0; hop < maxLinkHops; hop++ {
		link, err := sys.Lstat(cur)
		if err != nil {
			return fail("Spork cannot read %s in %s.", name, label)
		}
		if !ownerOnly(link.Owner, link.Known, me) {
			return fail("another account can change the link %s in %s, so Spork does not load libraries from it. Make sure that your account or root owns the link.", name, label)
		}
		target, err := sys.Readlink(cur)
		if err != nil {
			return fail("Spork cannot read %s in %s.", name, label)
		}
		next := target
		if !filepath.IsAbs(target) {
			next = filepath.Join(dir, target)
		}
		if filepath.Clean(target) != target || filepath.Dir(next) != dir {
			return fail("%s in %s is a link that leads out of the folder. Put a copy of the file into the folder.", name, label)
		}
		info, err := sys.Lstat(next)
		if err != nil {
			return fail("%s in %s is a link that does not lead to a file. Put a copy of the file into the folder.", name, label)
		}
		switch info.Kind {
		case kindLink:
			cur = next
			continue
		case kindFile:
			// The target is an entry of the folder, so checkEntry applies the
			// owner rule to it.
			return nil
		}
		return fail("%s in %s is a link to something that is not a file. Put a copy of the file into the folder.", name, label)
	}
	return fail("%s in %s is a chain of links that is too long. Put a copy of the file into the folder.", name, label)
}
