package winsys

import "errors"

// ErrLockHeld is the error of LockFile and LockTransientFile when the file is
// locked already: by another process, or by an earlier call in this process.
var ErrLockHeld = errors.New("winsys: the file is locked by another holder")

// transientTries is how often LockTransientFile tries to open and lock its
// file: after another holder replaced the file, removed it, or had it busy.
const transientTries = 8
