package winsys

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The signature of LockFile. This file has no build constraint, so the
// Windows code and the code for other systems must both fit it.
var _ func(string) (func() error, error) = LockFile

// The signature of LockTransientFile, with the same constraint.
var _ func(string) (func() error, error) = LockTransientFile

const (
	// lockHolderEnv makes TestLockHolderProcess lock the file that it names.
	lockHolderEnv = "SPORK_WINSYS_TEST_LOCK_FILE"
	// lockTransientEnv makes TestLockHolderProcess lock with
	// LockTransientFile instead of LockFile.
	lockTransientEnv = "SPORK_WINSYS_TEST_TRANSIENT"
	// lockHolderRun selects that function in the test binary, so the new
	// process runs no other test.
	lockHolderRun = "-test.run=^TestLockHolderProcess$"
	// lockHolderLifetime is the time after which the holder ends by itself.
	// It keeps the holder from staying on the machine when a test run is
	// cut off before its cleanup.
	lockHolderLifetime = time.Minute
	// lockFreeLimit is the time that the system gets to release the lock of
	// a process that has ended.
	lockFreeLimit = time.Second
	// lockWait is how long a test waits for the holder process.
	lockWait = 30 * time.Second
)

// TestLockHolderProcess is not a test. With lockHolderEnv set, it is a
// program that locks the file, says so, and waits until it is ended.
func TestLockHolderProcess(t *testing.T) {
	path := os.Getenv(lockHolderEnv)
	if path == "" {
		return
	}
	lock := LockFile
	if os.Getenv(lockTransientEnv) != "" {
		lock = LockTransientFile
	}
	if _, err := lock(path); err != nil {
		fmt.Println("the holder could not lock the file:", err)
		os.Exit(2)
	}
	fmt.Println("locked")
	time.Sleep(lockHolderLifetime)
	os.Exit(3)
}

func lockPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "daemon.lock")
}

func TestLockFileHasOneHolder(t *testing.T) {
	path := lockPath(t)
	unlock, err := LockFile(path)
	if err != nil {
		t.Fatalf("LockFile: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("LockFile did not create the file: %v", err)
	}
	if !info.Mode().IsRegular() || info.Size() != 0 {
		t.Errorf("the lock file has the mode %v and %d bytes, want an empty file", info.Mode(), info.Size())
	}

	// A second call in the same process is another holder.
	for range 2 {
		second, err := LockFile(path)
		if !errors.Is(err, ErrLockHeld) {
			if err == nil {
				_ = second()
			}
			t.Fatalf("second LockFile: error = %v, want ErrLockHeld", err)
		}
	}

	if err := unlock(); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if err := unlock(); err != nil {
		t.Errorf("second unlock: %v, want nil", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the lock file is gone after the unlock: %v", err)
	}

	again, err := LockFile(path)
	if err != nil {
		t.Fatalf("LockFile after the unlock: %v", err)
	}
	if err := again(); err != nil {
		t.Errorf("unlock of the second lock: %v", err)
	}
}

// The first unlock releases the lock of its own call only.
func TestUnlockOfAnEarlierLockDoesNotReleaseALaterOne(t *testing.T) {
	path := lockPath(t)
	first, err := LockFile(path)
	if err != nil {
		t.Fatalf("LockFile: %v", err)
	}
	if err := first(); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	second, err := LockFile(path)
	if err != nil {
		t.Fatalf("second LockFile: %v", err)
	}
	defer func() { _ = second() }()

	if err := first(); err != nil {
		t.Errorf("repeated unlock of the first lock: %v, want nil", err)
	}
	if third, err := LockFile(path); !errors.Is(err, ErrLockHeld) {
		if err == nil {
			_ = third()
		}
		t.Errorf("LockFile while the second lock is held: error = %v, want ErrLockHeld", err)
	}
}

func TestLockFileKeepsAFileThatExists(t *testing.T) {
	path := lockPath(t)
	if err := os.WriteFile(path, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	unlock, err := LockFile(path)
	if err != nil {
		t.Fatalf("LockFile: %v", err)
	}
	if err := unlock(); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "kept" {
		t.Errorf("the file holds %q (error %v) after a lock and an unlock, want %q", content, err, "kept")
	}
}

func TestLockFileNeedsItsFolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no-such-folder", "daemon.lock")
	unlock, err := LockFile(path)
	if err == nil {
		_ = unlock()
		t.Fatal("LockFile in a folder that does not exist: no error")
	}
	if errors.Is(err, ErrLockHeld) {
		t.Errorf("error = %v, which says that the lock is held", err)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error = %v, want one that satisfies fs.ErrNotExist", err)
	}
}

func TestLockFileOnAFolderFails(t *testing.T) {
	unlock, err := LockFile(t.TempDir())
	if err == nil {
		_ = unlock()
		t.Fatal("LockFile on a folder: no error")
	}
	if errors.Is(err, ErrLockHeld) {
		t.Errorf("error = %v, which says that the lock is held", err)
	}
}

// startLockHolder starts this test binary again as a process that holds the
// lock on path, and returns when the process has the lock.
func startLockHolder(t *testing.T, path string, env ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test binary: %v", err)
	}
	cmd := exec.Command(exe, lockHolderRun)
	cmd.Env = append(append(os.Environ(), lockHolderEnv+"="+path), env...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the holder process: %v", err)
	}
	// The holder must go also when the test fails.
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	said := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(out).ReadString('\n')
		said <- line
	}()
	select {
	case line := <-said:
		if line != "locked\n" && line != "locked\r\n" {
			t.Fatalf("the holder process said %q, want %q", line, "locked")
		}
	case <-time.After(lockWait):
		t.Fatal("the holder process did not take the lock in time")
	}
	return cmd
}

func TestLockOfAnotherProcess(t *testing.T) {
	path := lockPath(t)
	holder := startLockHolder(t, path)

	if unlock, err := LockFile(path); !errors.Is(err, ErrLockHeld) {
		if err == nil {
			_ = unlock()
		}
		t.Fatalf("LockFile while another process holds the lock: error = %v, want ErrLockHeld", err)
	}

	// The holder never unlocks. The system must release the lock of a
	// process that is ended by force, or a daemon that crashed would keep
	// every later daemon out.
	if err := holder.Process.Kill(); err != nil {
		t.Fatalf("end the holder process: %v", err)
	}
	_ = holder.Wait()
	ended := time.Now()
	for try := 1; ; try++ {
		unlock, err := LockFile(path)
		if err == nil {
			t.Logf("the lock was free on try %d, %.1f ms after the end of the holder", try, float64(time.Since(ended))/float64(time.Millisecond))
			if err := unlock(); err != nil {
				t.Errorf("unlock: %v", err)
			}
			return
		}
		if !errors.Is(err, ErrLockHeld) {
			t.Fatalf("LockFile after the end of the holder: %v", err)
		}
		if time.Since(ended) >= lockFreeLimit {
			t.Fatalf("the lock was still held %v after the end of the holder, in %d tries", lockFreeLimit, try)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLockTransientFileHasOneHolder(t *testing.T) {
	path := lockPath(t)
	unlock, err := LockTransientFile(path)
	if err != nil {
		t.Fatalf("LockTransientFile: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("LockTransientFile did not create the file: %v", err)
	}

	// A second call in the same process is another holder.
	second, err := LockTransientFile(path)
	if !errors.Is(err, ErrLockHeld) {
		if err == nil {
			_ = second()
		}
		t.Fatalf("second LockTransientFile: error = %v, want ErrLockHeld", err)
	}

	if err := unlock(); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if err := unlock(); err != nil {
		t.Errorf("second unlock: %v, want nil", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat after the unlock: %v, want the file gone", err)
	}

	again, err := LockTransientFile(path)
	if err != nil {
		t.Fatalf("LockTransientFile after the unlock: %v", err)
	}
	if err := again(); err != nil {
		t.Errorf("unlock of the second lock: %v", err)
	}
}

func TestLockTransientFileTakesAFileWithoutAHolder(t *testing.T) {
	path := lockPath(t)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	unlock, err := LockTransientFile(path)
	if err != nil {
		t.Fatalf("LockTransientFile on a file without a holder: %v", err)
	}
	if err := unlock(); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat after the unlock: %v, want the file gone", err)
	}
}

// A holder that removed its file after this call opened it must not let the
// call hold a file that another caller has not locked.
func TestLockTransientFileOpensAgainAfterAReplacement(t *testing.T) {
	path := lockPath(t)
	calls := 0
	afterLock := func() {
		calls++
		if calls != 1 {
			return
		}
		if err := os.Rename(path, path+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	noWait := func(d time.Duration) { t.Errorf("a wait of %v after a replacement, want none", d) }
	unlock, err := lockTransient(path, afterLock, noWait)
	if err != nil {
		t.Fatalf("lockTransient: %v", err)
	}
	if calls != 2 {
		t.Errorf("the lock was taken %d times, want 2: once on the replaced file, once on the new one", calls)
	}
	if third, err := LockTransientFile(path); !errors.Is(err, ErrLockHeld) {
		if err == nil {
			_ = third()
		}
		t.Errorf("LockTransientFile while the new file is held: error = %v, want ErrLockHeld", err)
	}
	if err := unlock(); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the path after the unlock: %v, want the file gone", err)
	}
	if _, err := os.Stat(path + ".old"); err != nil {
		t.Errorf("the replaced file: %v", err)
	}
}

func TestLockTransientFileKeepsOneHolderUnderLoad(t *testing.T) {
	path := lockPath(t)
	const goroutines, rounds = 8, 300
	var holders, taken atomic.Int32
	var wg sync.WaitGroup
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range rounds {
				unlock, err := LockTransientFile(path)
				if errors.Is(err, ErrLockHeld) {
					continue
				}
				if err != nil {
					t.Error(err)
					return
				}
				if holders.Add(1) != 1 {
					t.Error("two holders at once")
				}
				runtime.Gosched()
				holders.Add(-1)
				if err := unlock(); err != nil {
					t.Error(err)
				}
				taken.Add(1)
			}
		}()
	}
	wg.Wait()
	if taken.Load() == 0 {
		t.Error("no round took the lock")
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat after the last unlock: %v, want the file gone", err)
	}
}

func TestLockTransientFileOfAnotherProcess(t *testing.T) {
	path := lockPath(t)
	holder := startLockHolder(t, path, lockTransientEnv+"=1")

	if unlock, err := LockTransientFile(path); !errors.Is(err, ErrLockHeld) {
		if err == nil {
			_ = unlock()
		}
		t.Fatalf("LockTransientFile while another process holds the lock: error = %v, want ErrLockHeld", err)
	}

	// The holder never unlocks, so it leaves its file behind. The system
	// must release its lock, and the next call must take the file.
	if err := holder.Process.Kill(); err != nil {
		t.Fatalf("end the holder process: %v", err)
	}
	_ = holder.Wait()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the ended holder left no file: %v", err)
	}
	ended := time.Now()
	for try := 1; ; try++ {
		unlock, err := LockTransientFile(path)
		if err == nil {
			t.Logf("the lock was free on try %d, %.1f ms after the end of the holder", try, float64(time.Since(ended))/float64(time.Millisecond))
			if err := unlock(); err != nil {
				t.Errorf("unlock: %v", err)
			}
			if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("stat after the unlock: %v, want the file gone", err)
			}
			return
		}
		if !errors.Is(err, ErrLockHeld) {
			t.Fatalf("LockTransientFile after the end of the holder: %v", err)
		}
		if time.Since(ended) >= lockFreeLimit {
			t.Fatalf("the lock was still held %v after the end of the holder, in %d tries", lockFreeLimit, try)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
