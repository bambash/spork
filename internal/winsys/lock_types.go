package winsys

import "errors"

// ErrLockHeld is the error of LockFile when the file is locked already: by
// another process, or by an earlier call of LockFile in this process.
var ErrLockHeld = errors.New("winsys: the file is locked by another holder")
