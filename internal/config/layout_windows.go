package config

import (
	"os"
	"path/filepath"

	"github.com/bambash/spork/internal/winsys"
)

// systemFolderOps gives the steps of Ensure on Windows. A folder mode does
// nothing there, so Ensure sets access lists through winsys.
func systemFolderOps() folderOps {
	return folderOps{
		ownerOnly:      true,
		mkdirAll:       os.MkdirAll,
		mkdirOwnerOnly: winsys.MkdirOwnerOnly,
		access:         winsys.Access,
		protect:        winsys.ProtectOwnerOnly,
		keeps:          winsys.KeepsAccessLists,
		reparse:        winsys.IsReparsePoint,
		profile:        os.UserHomeDir,
		openness: func(path string) (Openness, error) {
			list, err := winsys.Access(path)
			if err != nil {
				return Openness{}, err
			}
			return accessOpenness(list), nil
		},
		resolve: filepath.EvalSymlinks,
	}
}
