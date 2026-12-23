package basalt

import "errors"

// errNoFolderCheck is returned on Windows, where the folder check never runs:
// the setting has no effect there, and no copy loads through a folder.
var errNoFolderCheck = errors.New("the folder check does not run on Windows")

// osFolderSystem is the folder check on Windows. Every call fails.
type osFolderSystem struct{}

// Resolve fails on Windows.
func (osFolderSystem) Resolve(string) (string, error) { return "", errNoFolderCheck }

// Entries fails on Windows.
func (osFolderSystem) Entries(string, int) ([]string, error) { return nil, errNoFolderCheck }

// Lstat fails on Windows.
func (osFolderSystem) Lstat(string) (entryInfo, error) { return entryInfo{}, errNoFolderCheck }

// Readlink fails on Windows.
func (osFolderSystem) Readlink(string) (string, error) { return "", errNoFolderCheck }
