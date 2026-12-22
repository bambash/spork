package api

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// A signed-in request does not wait for a write of the session file. The hook
// holds a sign-in in its write, and a request with a session of the file must
// still be answered.
func TestASignedInRequestDoesNotWaitForAWriteOfTheFile(t *testing.T) {
	first := newHarness(t)
	token := first.signInToken()
	var once atomic.Bool
	entered, release := make(chan struct{}), make(chan struct{})
	h := newHarnessIn(t, first.layout, func(o *Options) {
		o.seams = storeSeams{beforeWrite: func() error {
			if once.CompareAndSwap(false, true) {
				close(entered)
				<-release
			}
			return nil
		}}
	})
	credential := h.credential(token, h.host)
	created := make(chan error, 1)
	go func() {
		_, _, err := h.srv.auth.sessions.createFor(false, false, "")
		created <- err
	}()
	<-entered

	answered := make(chan bool, 1)
	go func() {
		_, ok, _ := h.srv.auth.sessions.use(credential, h.host)
		answered <- ok
	}()
	var ok, waited bool
	select {
	case ok = <-answered:
	case <-time.After(10 * time.Second):
		waited = true
	}
	close(release)
	if err := <-created; err != nil {
		t.Fatalf("the sign-in: %v", err)
	}
	if waited {
		t.Fatal("a signed-in request waits for a write of the session file")
	}
	if !ok {
		t.Error("the session of the file does not work while a write is held")
	}
}

// A sign-out of every session that runs while the file is read ends the
// sessions of the file. The hook holds the read between the join of the file's
// sessions and the end of the read, and the sign-out waits for the read.
func TestASignOutOfEverySessionEndsTheSessionsOfTheFileWhenTheFileIsRead(t *testing.T) {
	first := newHarness(t)
	oldToken := first.signInToken()
	var held atomic.Bool
	held.Store(true)
	h := newHarnessIn(t, first.layout, func(o *Options) { o.seams = storeSeams{read: heldStoreReads(&held)} })
	held.Store(false)
	h.clock.Advance(2 * time.Second)
	credential := h.credential(oldToken, h.host)

	// The hook runs inside the read, after the sessions of the file have joined
	// the list, and while the lock of the file is held. It records what the list
	// holds and what the flag says at that point.
	sessions := h.srv.auth.sessions
	var once atomic.Bool
	var listHeld, flagSet atomic.Bool
	entered, release := make(chan struct{}), make(chan struct{})
	sessions.settledHook = func() {
		if !once.CompareAndSwap(false, true) {
			return
		}
		sessions.mu.Lock()
		listHeld.Store(len(sessions.list) == 1)
		sessions.mu.Unlock()
		flagSet.Store(sessions.settled.Load())
		close(entered)
		<-release
	}
	reading := make(chan bool, 1)
	go func() {
		_, ok, _ := sessions.use(credential, h.host)
		reading <- ok
	}()
	<-entered

	ended := make(chan error, 1)
	go func() { ended <- sessions.endAll() }()
	close(release)
	<-reading
	if err := <-ended; err != nil {
		t.Fatalf("the sign-out of every session: %v", err)
	}
	if !listHeld.Load() {
		t.Error("the list does not hold the session of the file while the file is read")
	}
	if flagSet.Load() {
		t.Error("the file counts as read before its sessions are in the list")
	}
	if _, ok, _ := h.srv.auth.sessions.use(credential, h.host); ok {
		t.Error("a session that the sign-out ended works after the file was read")
	}
	if got := len(readSessionFile(t, first.layout).Sessions); got != 0 {
		t.Errorf("the session file holds %d sessions, want none", got)
	}
}

// A session of the file is accepted in the same request that counts the file
// as read.
func TestASessionOfTheFileIsAcceptedAsSoonAsTheFileCountsAsRead(t *testing.T) {
	first := newHarness(t)
	oldToken := first.signInToken()
	var held atomic.Bool
	held.Store(true)
	h := newHarnessIn(t, first.layout, func(o *Options) { o.seams = storeSeams{read: heldStoreReads(&held)} })
	credential := h.credential(oldToken, h.host)
	if _, ok, _ := h.srv.auth.sessions.use(credential, h.host); ok {
		t.Fatal("a session of the file works while the file cannot be read")
	}
	held.Store(false)
	h.clock.Advance(2 * time.Second)
	if _, ok, _ := h.srv.auth.sessions.use(credential, h.host); !ok {
		t.Error("the session of the file is not accepted when the file counts as read")
	}
	if !h.srv.auth.sessions.settled.Load() {
		t.Error("the list does not count the file as read after the read")
	}
}

// A session file that the checks of the start do not trust is never joined,
// also when its replacement failed at the start. The replacement is tried again
// at each request, and a file that is not trusted gives no session.
func TestASessionFileThatOthersCanWriteIsNeverJoined(t *testing.T) {
	t.Run("a file that other users can write", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows has no file modes; the link case below runs the same check")
		}
		first := newHarness(t)
		oldToken := first.signInToken()
		if err := os.Chmod(first.sessionsPath(), 0o644); err != nil {
			t.Fatal(err)
		}
		checkNeverJoined(t, first, oldToken)
	})
	t.Run("a link", func(t *testing.T) {
		first := newHarness(t)
		oldToken := first.signInToken()
		path := first.sessionsPath()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		elsewhere := filepath.Join(t.TempDir(), "elsewhere.json")
		if err := os.WriteFile(elsewhere, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, path); err != nil {
			t.Skipf("this platform makes no link for the test: %v", err)
		}
		checkNeverJoined(t, first, oldToken)
		// The replacement replaces the link, and does not write the file that
		// the link names.
		if got, _ := os.ReadFile(elsewhere); !bytes.Equal(got, raw) {
			t.Error("the replacement wrote the file that the link names")
		}
	})
}

// A session file that is trusted at the start, and that changes before its read
// succeeds, is never joined. The read is held at the start, the file changes
// while it is held, and the file is read after the hold.
func TestASessionFileThatChangesBeforeItsReadIsNeverJoined(t *testing.T) {
	t.Run("a file that other users can write", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows has no file modes")
		}
		first := newHarness(t)
		oldToken := first.signInToken()
		checkNotJoinedAfterChange(t, first, oldToken, func(path string) {
			if err := os.Chmod(path, 0o644); err != nil {
				t.Fatal(err)
			}
		})
	})
	t.Run("a link", func(t *testing.T) {
		first := newHarness(t)
		oldToken := first.signInToken()
		checkNotJoinedAfterChange(t, first, oldToken, func(path string) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			elsewhere := filepath.Join(t.TempDir(), "elsewhere.json")
			if err := os.WriteFile(elsewhere, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, path); err != nil {
				t.Skipf("this platform makes no link for the test: %v", err)
			}
		})
	})
}

// A replacement of a session file that the checks do not trust, and that keeps
// failing, is tried once in the gap between two requests. A request inside the
// gap makes no try, and a request after the gap makes the next one.
func TestAReplacementThatKeepsFailingIsTriedOncePerGap(t *testing.T) {
	first := newHarness(t)
	oldToken := first.signInToken()
	path := first.sessionsPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.WriteFile(elsewhere, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, path); err != nil {
		t.Skipf("this platform makes no link for the test: %v", err)
	}
	var writes atomic.Int32
	h := newHarnessIn(t, first.layout, func(o *Options) {
		o.seams = storeSeams{beforeWrite: func() error {
			writes.Add(1)
			return errors.New("the replacement is held")
		}}
	})
	credential := h.credential(oldToken, h.host)
	base := writes.Load()
	h.srv.auth.sessions.use(credential, h.host)
	h.srv.auth.sessions.use(credential, h.host)
	if got := writes.Load() - base; got != 1 {
		t.Errorf("two requests in one gap made %d tries, want 1", got)
	}
	h.clock.Advance(2 * time.Second)
	h.srv.auth.sessions.use(credential, h.host)
	if got := writes.Load() - base; got != 2 {
		t.Errorf("a request after the gap made %d tries in all, want 2", got)
	}
}

// checkNotJoinedAfterChange starts a daemon whose read of the session file is
// held, lets change alter the file, releases the hold, and then asks for a
// session of the file. The session must not work.
func checkNotJoinedAfterChange(t *testing.T, first *harness, oldToken string, change func(path string)) {
	t.Helper()
	var held atomic.Bool
	held.Store(true)
	h := newHarnessIn(t, first.layout, func(o *Options) { o.seams = storeSeams{read: heldStoreReads(&held)} })
	change(first.sessionsPath())
	held.Store(false)
	h.clock.Advance(2 * time.Second)
	credential := h.credential(oldToken, h.host)
	if _, ok, _ := h.srv.auth.sessions.use(credential, h.host); ok {
		t.Error("a session of a file that changed to an untrusted one works")
	}
	if got := len(readSessionFile(t, first.layout).Sessions); got != 0 {
		t.Errorf("the session file holds %d sessions, want none", got)
	}
}

// checkNeverJoined starts a daemon on the home of first, with the first write
// of the session file failing. A session of the untrusted file must not work,
// and the file must then hold no session.
func checkNeverJoined(t *testing.T, first *harness, oldToken string) {
	t.Helper()
	var failOnce atomic.Bool
	failOnce.Store(true)
	h := newHarnessIn(t, first.layout, func(o *Options) {
		o.seams = storeSeams{beforeWrite: func() error {
			if failOnce.Swap(false) {
				return errors.New("the replacement is held")
			}
			return nil
		}}
	})
	credential := h.credential(oldToken, h.host)
	if _, ok, _ := h.srv.auth.sessions.use(credential, h.host); ok {
		t.Error("a session of a file that the start does not trust works")
	}
	if got := len(readSessionFile(t, first.layout).Sessions); got != 0 {
		t.Errorf("the session file holds %d sessions, want none", got)
	}
	if !h.srv.auth.sessions.settled.Load() {
		t.Error("the replacement did not settle the file")
	}
}
