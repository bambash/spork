package config

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

// ErrNoChange is what a change function of Update returns when the settings
// need no write. Update then writes nothing and returns no error.
var ErrNoChange = errors.New("config: the settings need no write")

// lockSuffix names the lock file of a config file: the name of the config
// file with this suffix, in its folder. The file exists only while a writer
// holds it.
const lockSuffix = ".lock"

const (
	// lockWait bounds the wait for the lock. A writer holds it for one read,
	// its checks and one write. The write can retry its rename for up to one
	// second while a virus scanner holds the file.
	lockWait = 5 * time.Second
	// firstLockPoll is the first wait after a try that found the lock held.
	// Each later wait doubles, up to longestLockPoll.
	firstLockPoll   = 2 * time.Millisecond
	longestLockPoll = 50 * time.Millisecond
)

// fileLock takes the lock of a config file. Tests replace its steps to hold
// the lock and to set the clock.
type fileLock struct {
	lock  func(path string) (unlock func() error, err error)
	sleep func(ctx context.Context, d time.Duration) error
	now   func() time.Time
	wait  time.Duration
}

func systemLock() fileLock {
	return fileLock{lock: winsys.LockTransientFile, sleep: sleepContext, now: time.Now, wait: lockWait}
}

// sleepContext waits for d or until ctx ends, and then returns ctx.Err().
func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Update changes the config file at path in one step that no other writer
// can enter, also one in another process. It takes the lock of the file,
// reads the file, calls change, writes the result as Save does, and releases
// the lock. The folder of path must exist.
//
// change gets the settings as the file holds them now. It returns nil to
// write them, ErrNoChange to write nothing, or another error to write
// nothing and return that error as it is. Update judges no value: change
// runs the checks that its caller needs. change must be quick, because the
// lock is held while it runs. change must not call Save or Update for the
// same path: the lock is not re-entrant, so the call waits for the lock that
// its caller holds and fails with CodeFileBusy.
//
// Update waits up to 5 seconds for the lock. When another writer holds it
// longer, the error is a Problem with the code CodeFileBusy. A file that
// cannot be read or parsed gives the error of Load and is not written. When
// ctx ends during the wait, the error wraps ctx.Err(). Every other error is
// a Problem with the code CodeFileUnwritable, and the file is as it was.
//
// It returns the settings as the file holds them after the call.
func Update(ctx context.Context, path string, change func(*Config) error) (Config, error) {
	return systemLock().update(ctx, path, change)
}

func (l fileLock) update(ctx context.Context, path string, change func(*Config) error) (Config, error) {
	unlock, err := l.acquire(ctx, path)
	if err != nil {
		return Config{}, err
	}
	defer unlock()
	cfg, err := Load(path)
	if err != nil {
		return Config{}, err
	}
	if err := change(&cfg); err != nil {
		if errors.Is(err, ErrNoChange) {
			// change may have touched cfg before it gave up.
			return Load(path)
		}
		return Config{}, err
	}
	if err := write(path, cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// save is Save with the lock of the file held.
func (l fileLock) save(ctx context.Context, path string, cfg Config) error {
	unlock, err := l.acquire(ctx, path)
	if err != nil {
		return err
	}
	defer unlock()
	return write(path, cfg)
}

// acquire takes the lock of the config file at path. It tries again while
// another writer holds the lock, until l.wait has passed or ctx ends.
func (l fileLock) acquire(ctx context.Context, path string) (unlock func(), err error) {
	deadline := l.now().Add(l.wait)
	poll := firstLockPoll
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("wait for the lock of the config file %s: %w", path, err)
		}
		release, err := l.lock(path + lockSuffix)
		if err == nil {
			// A lock file that stays after the unlock has no holder, and the
			// next writer takes it. So its error is dropped.
			return func() { _ = release() }, nil
		}
		if !errors.Is(err, winsys.ErrLockHeld) {
			return nil, unwritable(path, systemReason(err), err)
		}
		left := deadline.Sub(l.now())
		if left <= 0 {
			return nil, lockBusy(path, l.wait, err)
		}
		if err := l.sleep(ctx, min(poll, left)); err != nil {
			return nil, fmt.Errorf("wait for the lock of the config file %s: %w", path, err)
		}
		poll = min(2*poll, longestLockPoll)
	}
}

// lockBusy is the error of a writer that waited too long for the lock.
func lockBusy(path string, waited time.Duration, cause error) error {
	return Problem{
		Code:    CodeFileBusy,
		Message: fmt.Sprintf("Spork cannot change the config file %s: another change of it still runs after %s. The file is as it was. Try again.", path, waited),
	}.withCause(cause)
}
