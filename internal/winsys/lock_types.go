package winsys

import "errors"

// ErrLockHeld is the error of LockFile and LockTransientFile when the file is
// locked already: by another process, or by an earlier call in this process.
var ErrLockHeld = errors.New("winsys: the file is locked by another holder")

// transientTries is how often LockTransientFile opens its file again after
// another holder removed the file between the open and the lock.
const transientTries = 8
