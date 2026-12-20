package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/winsys"
)

const (
	// lockWait is how long a daemon waits for the lock when the lock is
	// held and there is no run file. The holder is then between its lock
	// and its run file, or between the removal of its run file and its end.
	// The second case comes in every restart: the stop command returns when
	// the run file is gone, just before the lock is free.
	lockWait = 2 * time.Second
	// lockRetryStep is the wait between two tries of the lock.
	lockRetryStep = 50 * time.Millisecond
	// removeWait is how long the daemon tries to remove its run file. On
	// Windows a reader that has the file open blocks the removal.
	removeWait = time.Second
	// removeRetryStep is the wait between two tries of the removal.
	removeRetryStep = 20 * time.Millisecond
)

// takeInstance takes the single-instance lock of the home. It returns the
// function that releases the lock. When another daemon holds the lock, the
// error is an *Error with the code CodeAlreadyRunning, which carries the
// address from the run file of that daemon.
//
// The address counts only when the run file names a process that runs. A
// stale run file can sit beside the lock of a daemon that is still starting,
// and its address can belong to another program by now.
func takeInstance(ctx context.Context, sys system, layout config.Layout) (release func(), err error) {
	clk := sys.clock
	deadline := clk.Now().Add(lockWait)
	for {
		unlock, err := winsys.LockFile(layout.DaemonLock())
		if err == nil {
			return func() { _ = unlock() }, nil
		}
		if !errors.Is(err, winsys.ErrLockHeld) {
			return nil, fmt.Errorf("take the single-instance lock: %w", err)
		}
		if info, err := client.ReadRunInfo(layout); err == nil && info.ControlAddr != "" &&
			sys.alive(proc.Identity{PID: info.PID, Created: info.Created}) {
			return nil, alreadyRunning(info.ControlAddr)
		}
		if !clk.Now().Before(deadline) {
			return nil, alreadyRunning("")
		}
		if err := clk.Sleep(ctx, lockRetryStep); err != nil {
			return nil, fmt.Errorf("take the single-instance lock: %w", err)
		}
	}
}

// staleRunFile reports whether a run file is there. The caller holds the
// lock, so such a file belongs to a daemon that did not stop cleanly. It
// also returns what the file holds, when it can be read, for the log.
func staleRunFile(layout config.Layout) (stale bool, info client.RunInfo) {
	if _, err := os.Lstat(layout.DaemonFile()); err != nil {
		return false, client.RunInfo{}
	}
	info, _ = client.ReadRunInfo(layout)
	return true, info
}

// removeRunFile removes the run file of the layout. It tries again for a
// short time, because on Windows a reader that has the file open blocks the
// removal.
func removeRunFile(ctx context.Context, clk clock, layout config.Layout) error {
	deadline := clk.Now().Add(removeWait)
	for {
		err := os.Remove(layout.DaemonFile())
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if !clk.Now().Before(deadline) {
			return fmt.Errorf("remove the run file: %w", err)
		}
		if err := clk.Sleep(ctx, removeRetryStep); err != nil {
			return fmt.Errorf("remove the run file: %w", err)
		}
	}
}
