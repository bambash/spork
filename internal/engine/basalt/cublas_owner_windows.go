package basalt

import (
	"errors"
	"io/fs"
)

// ownerOf reports that Windows gives no owner id here. The setting has no
// effect on Windows, so no check reaches it.
func ownerOf(string) (uid int, mode fs.FileMode, known bool, err error) {
	return 0, 0, false, errors.New("the owner of a file is not read on Windows")
}
