//go:build !windows

package config

import "os"

// systemFolderOps gives the steps of Ensure on this system. The mode 0o700 of
// a new folder keeps it private, so only mkdirAll is used.
func systemFolderOps() folderOps {
	return folderOps{mkdirAll: os.MkdirAll}
}
