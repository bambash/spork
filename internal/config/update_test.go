package config

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

// The helper process of the tests that need a second process. It is the
// re-run pattern of internal/winsys: the test binary runs only
// TestConfigHelperProcess, and the environment says what it does.
const (
	// configRoleEnv names the role of the helper: "hold" locks the config
	// file and waits; "append" makes Update calls.
	configRoleEnv = "SPORK_CONFIG_TEST_ROLE"
	// configFileEnv is the config file that the helper uses.
	configFileEnv = "SPORK_CONFIG_TEST_FILE"
	// configCountEnv is the number of Update calls of the "append" role.
	configCountEnv = "SPORK_CONFIG_TEST_COUNT"
	// configHelperRun selects TestConfigHelperProcess in the test binary.
	configHelperRun = "-test.run=^TestConfigHelperProcess$"
	// configHelperLifetime is the time after which the "hold" role ends by
	// itself, so a cut-off test run leaves no process behind.
	configHelperLifetime = time.Minute
	// configHelperWait is how long a test waits for one line of the helper.
	configHelperWait = 30 * time.Second
)

// TestConfigHelperProcess is not a test. With configRoleEnv set, it is a
// program for the tests that need a second process.
func TestConfigHelperProcess(t *testing.T) {
	role := os.Getenv(configRoleEnv)
	if role == "" {
		return
	}
	path := os.Getenv(configFileEnv)
	switch role {
	case "hold":
		if _, err := winsys.LockTransientFile(path + lockSuffix); err != nil {
			fmt.Println("the holder could not lock the file:", err)
			os.Exit(2)
		}
		fmt.Println("locked")
		time.Sleep(configHelperLifetime)
		os.Exit(3)
	case "append":
		count, _ := strconv.Atoi(os.Getenv(configCountEnv))
		fmt.Println("ready")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		for i := range count {
			_, err := testLock().update(context.Background(), path, func(c *Config) error {
				c.Models.ExtraDirs = append(c.Models.ExtraDirs, fmt.Sprintf("child-%d", i))
				return nil
			})
			if err != nil {
				fmt.Println(err)
				os.Exit(2)
			}
		}
		fmt.Println("done")
		os.Exit(0)
	}
	os.Exit(4)
}

// helper is a running helper process.
type helper struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

// startHelper starts the helper with role, path and count. The helper ends
// when the test ends.
func startHelper(t *testing.T, role, path string, count int) helper {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, configHelperRun)
	cmd.Env = append(os.Environ(),
		configRoleEnv+"="+role,
		configFileEnv+"="+path,
		configCountEnv+"="+strconv.Itoa(count))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the helper process: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return helper{cmd: cmd, in: stdin, out: bufio.NewReader(stdout)}
}

// say reads one line that the helper printed. It fails the test when the
// helper says nothing for configHelperWait.
func (h helper) say(t *testing.T) string {
	t.Helper()
	line := make(chan string, 1)
	go func() {
		s, _ := h.out.ReadString('\n')
		line <- strings.TrimSpace(s)
	}()
	select {
	case s := <-line:
		return s
	case <-time.After(configHelperWait):
		t.Fatal("the helper process said nothing")
		return ""
	}
}

// fakeClock is the clock of a fileLock in a test. Its sleep moves the clock
// on and does not wait.
type fakeClock struct {
	now   time.Time
	slept time.Duration
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.now = c.now.Add(d)
	c.slept += d
	return nil
}

// heldForever is a lock that another holder never gives up.
func heldForever(string) (func() error, error) {
	return nil, fmt.Errorf("lock file: %w", winsys.ErrLockHeld)
}

// testWait is the bound of the tests that write many times under contention.
// A slow disk can make a waiter lose the lock for longer than the product's
// 5 seconds, so these tests use a longer bound. The product's bound is not
// changed.
const testWait = time.Minute

// testLock is the lock of the tests that write many times: the real lock
// with testWait.
func testLock() fileLock {
	return fileLock{lock: winsys.LockTransientFile, sleep: sleepContext, now: time.Now, wait: testWait}
}

// readBytes returns the bytes of the file at path.
func readBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// names returns the names of the entries of dir.
func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// mustLoad returns the config at path, and fails the test on an error.
func mustLoad(t *testing.T, path string) Config {
	t.Helper()
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

func TestUpdateChangesOneSettingAndKeepsTheOthers(t *testing.T) {
	path := writeConfig(t, "[gateway]\nport = 9000\n")
	got, err := Update(context.Background(), path, func(c *Config) error {
		c.Updates.Check = false
		return nil
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	loaded := mustLoad(t, path)
	if loaded.Gateway.Port != 9000 || loaded.Updates.Check {
		t.Errorf("file holds gateway.port %d and updates.check %t, want 9000 and false", loaded.Gateway.Port, loaded.Updates.Check)
	}
	if !reflect.DeepEqual(got, loaded) {
		t.Errorf("Update returned %+v, want what the file holds: %+v", got, loaded)
	}
}

func TestUpdateOfAMissingFileStartsFromTheDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	var seen Config
	if _, err := Update(context.Background(), path, func(c *Config) error {
		seen = *c
		return nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !reflect.DeepEqual(seen, Default()) {
		t.Errorf("change got %+v, want the defaults", seen)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("Update wrote no file: %v", err)
	}
}

// This is the sequence of the issue: a change that runs while another
// writer waits for the lock must not lose either change.
func TestUpdateTwoGoroutinesKeepBothChanges(t *testing.T) {
	path := writeConfig(t, "")
	inside := make(chan struct{})
	release := make(chan struct{})
	errA := make(chan error, 1)
	go func() {
		_, err := Update(context.Background(), path, func(c *Config) error {
			c.Control.Port = 9100
			close(inside)
			<-release
			return nil
		})
		errA <- err
	}()
	select {
	case <-inside:
	case <-time.After(configHelperWait):
		t.Fatal("the first change did not start")
	}
	var bRan atomic.Bool
	errB := make(chan error, 1)
	go func() {
		_, err := Update(context.Background(), path, func(c *Config) error {
			bRan.Store(true)
			c.Updates.Check = false
			return nil
		})
		errB <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if bRan.Load() {
		t.Fatal("the second change ran while the first one held the lock")
	}
	close(release)
	if err := <-errA; err != nil {
		t.Fatalf("first Update: %v", err)
	}
	if err := <-errB; err != nil {
		t.Fatalf("second Update: %v", err)
	}
	cfg := mustLoad(t, path)
	if cfg.Control.Port != 9100 || cfg.Updates.Check {
		t.Errorf("file holds control.port %d and updates.check %t, want 9100 and false", cfg.Control.Port, cfg.Updates.Check)
	}
}

func TestUpdateManyWritersKeepEveryChange(t *testing.T) {
	const writers, each = 8, 25
	path := writeConfig(t, "")
	var wg sync.WaitGroup
	errs := make(chan error, writers*each)
	for g := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range each {
				entry := fmt.Sprintf("w%d-%d", g, i)
				_, err := testLock().update(context.Background(), path, func(c *Config) error {
					c.Models.ExtraDirs = append(c.Models.ExtraDirs, entry)
					return nil
				})
				if err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("Update: %v", err)
	}
	seen := map[string]int{}
	for _, dir := range mustLoad(t, path).Models.ExtraDirs {
		seen[dir]++
	}
	if len(seen) != writers*each {
		t.Errorf("the file holds %d different entries, want %d", len(seen), writers*each)
	}
	for entry, n := range seen {
		if n != 1 {
			t.Errorf("entry %s is held %d times, want once", entry, n)
		}
	}
}

func TestUpdateAcrossProcessesKeepsEveryChange(t *testing.T) {
	const count = 50
	path := filepath.Join(t.TempDir(), "config.toml")
	h := startHelper(t, "append", path, count)
	if got := h.say(t); got != "ready" {
		t.Fatalf("helper said %q, want ready", got)
	}
	if _, err := io.WriteString(h.in, "go\n"); err != nil {
		t.Fatal(err)
	}
	for i := range count {
		_, err := testLock().update(context.Background(), path, func(c *Config) error {
			c.Models.ExtraDirs = append(c.Models.ExtraDirs, fmt.Sprintf("parent-%d", i))
			return nil
		})
		if err != nil {
			t.Fatalf("Update %d: %v", i, err)
		}
	}
	if got := h.say(t); got != "done" {
		t.Fatalf("helper said %q, want done", got)
	}
	seen := map[string]bool{}
	for _, dir := range mustLoad(t, path).Models.ExtraDirs {
		seen[dir] = true
	}
	if len(seen) != 2*count {
		t.Errorf("the file holds %d different entries, want %d", len(seen), 2*count)
	}
}

func TestUpdateAfterAHolderDiedTakesTheLock(t *testing.T) {
	path := writeConfig(t, "[gateway]\nport = 9000\n")
	before := readBytes(t, path)
	h := startHelper(t, "hold", path, 0)
	if got := h.say(t); got != "locked" {
		t.Fatalf("helper said %q, want locked", got)
	}
	short := fileLock{lock: winsys.LockTransientFile, sleep: sleepContext, now: time.Now, wait: 200 * time.Millisecond}
	_, err := short.update(context.Background(), path, func(*Config) error { return nil })
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeFileBusy || !errors.Is(err, winsys.ErrLockHeld) {
		t.Fatalf("error = %#v, want file_busy with the lock error in the chain", err)
	}
	if !bytes.Equal(readBytes(t, path), before) {
		t.Error("the busy Update changed the file")
	}
	_ = h.cmd.Process.Kill()
	_ = h.cmd.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := Update(ctx, path, func(c *Config) error {
		c.Updates.Check = false
		return nil
	}); err != nil {
		t.Fatalf("Update after the holder died: %v", err)
	}
	if _, err := os.Stat(path + lockSuffix); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the lock file stays after the Update: %v", err)
	}
}

func TestUpdateSaysBusyWhenTheLockStaysHeld(t *testing.T) {
	path := writeConfig(t, "[gateway]\nport = 9000\n")
	before := readBytes(t, path)
	clk := &fakeClock{now: time.Unix(0, 0)}
	l := fileLock{lock: heldForever, sleep: clk.Sleep, now: clk.Now, wait: lockWait}
	ran := false
	_, err := l.update(context.Background(), path, func(*Config) error {
		ran = true
		return nil
	})
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeFileBusy {
		t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeFileBusy)
	}
	want := "Spork cannot change the config file " + path + ": another change of it still runs after 5s. The file is as it was. Try again."
	if err.Error() != want {
		t.Errorf("message = %q\nwant %q", err.Error(), want)
	}
	if !errors.Is(err, winsys.ErrLockHeld) {
		t.Errorf("the error does not keep winsys.ErrLockHeld")
	}
	if ran {
		t.Error("change ran without the lock")
	}
	if clk.slept != lockWait {
		t.Errorf("slept %s, want %s", clk.slept, lockWait)
	}
	if !bytes.Equal(readBytes(t, path), before) {
		t.Error("the busy Update changed the file")
	}
}

func TestUpdateStopsWhenTheContextEnds(t *testing.T) {
	clk := &fakeClock{now: time.Unix(0, 0)}
	l := fileLock{lock: heldForever, sleep: clk.Sleep, now: clk.Now, wait: lockWait}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ran := false
	_, err := l.update(ctx, filepath.Join(t.TempDir(), "config.toml"), func(*Config) error {
		ran = true
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want one that is context.Canceled", err)
	}
	var p Problem
	if errors.As(err, &p) {
		t.Errorf("error = %#v, want no Problem", err)
	}
	if ran {
		t.Error("change ran after the context ended")
	}
}

// A change that calls Update on the same path waits for its own lock, so the
// inner call fails with file_busy after the bound. The fake clock keeps the
// test quick.
func TestUpdateCalledInsideItsOwnChangeIsBusy(t *testing.T) {
	path := writeConfig(t, "")
	clk := &fakeClock{now: time.Unix(0, 0)}
	l := fileLock{lock: winsys.LockTransientFile, sleep: clk.Sleep, now: clk.Now, wait: lockWait}
	var inner error
	innerRan := false
	if _, err := l.update(context.Background(), path, func(*Config) error {
		_, inner = l.update(context.Background(), path, func(*Config) error {
			innerRan = true
			return nil
		})
		return nil
	}); err != nil {
		t.Fatalf("outer Update: %v", err)
	}
	var p Problem
	if !errors.As(inner, &p) || p.Code != CodeFileBusy {
		t.Errorf("inner error = %#v, want file_busy", inner)
	}
	if innerRan {
		t.Error("the inner change ran while the lock was held")
	}
}

func TestUpdateWritesNothingWhenTheChangeFails(t *testing.T) {
	path := writeConfig(t, "# my note\n[updates]\ncheck = false\n")
	before := readBytes(t, path)
	refused := errors.New("refused")
	_, err := Update(context.Background(), path, func(c *Config) error {
		c.Gateway.Port = 9001
		return refused
	})
	if !errors.Is(err, refused) {
		t.Fatalf("error = %v, want the error of change", err)
	}
	if !bytes.Equal(readBytes(t, path), before) {
		t.Error("a failed change wrote the file")
	}
	if got := names(t, filepath.Dir(path)); !reflect.DeepEqual(got, []string{"config.toml"}) {
		t.Errorf("the folder holds %v, want only config.toml", got)
	}
}

func TestUpdateWritesNothingForAFileItCannotParse(t *testing.T) {
	path := writeConfig(t, "[gateway]\nport = 'x'\n")
	before := readBytes(t, path)
	ran := false
	_, err := Update(context.Background(), path, func(*Config) error {
		ran = true
		return nil
	})
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeInvalidFile {
		t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeInvalidFile)
	}
	if ran {
		t.Error("change ran for a file that does not parse")
	}
	if !bytes.Equal(readBytes(t, path), before) {
		t.Error("the file that does not parse was written")
	}
}

func TestUpdateWritesNothingForErrNoChange(t *testing.T) {
	t.Run("a file with a comment", func(t *testing.T) {
		path := writeConfig(t, "# keep me\n[gateway]\nport = 9000\n")
		before := readBytes(t, path)
		loaded := mustLoad(t, path)
		got, err := Update(context.Background(), path, func(c *Config) error {
			// The change touches the settings and then gives up.
			c.Updates.Check = false
			return ErrNoChange
		})
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		if !bytes.Equal(readBytes(t, path), before) {
			t.Error("ErrNoChange wrote the file")
		}
		if !reflect.DeepEqual(got, loaded) {
			t.Errorf("Update returned %+v, want the file as it is: %+v", got, loaded)
		}
	})
	t.Run("a missing file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		got, err := Update(context.Background(), path, func(*Config) error {
			return ErrNoChange
		})
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("ErrNoChange created the file: %v", err)
		}
		if !reflect.DeepEqual(got, Default()) {
			t.Errorf("Update returned %+v, want the defaults", got)
		}
	})
}

func TestUpdateNeedsTheFolder(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "missing", "config.toml")
	_, err := Update(context.Background(), path, func(c *Config) error {
		c.Updates.Check = false
		return nil
	})
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeFileUnwritable {
		t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeFileUnwritable)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error = %v, want one that is fs.ErrNotExist", err)
	}
	start, end := "Spork cannot write the config file "+path+": ", ". The file is as it was."
	if !strings.HasPrefix(p.Message, start) || !strings.HasSuffix(p.Message, end) {
		t.Errorf("message = %q\nwant %q, the words of the system, and %q", p.Message, start, end)
	}
	if got := names(t, base); len(got) != 0 {
		t.Errorf("the folder holds %v, want nothing", got)
	}
}

func TestUpdateLeavesOnlyTheConfigFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if _, err := Update(context.Background(), path, func(c *Config) error {
		c.Updates.Check = false
		return nil
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got := names(t, filepath.Dir(path)); !reflect.DeepEqual(got, []string{"config.toml"}) {
		t.Errorf("the folder holds %v, want only config.toml", got)
	}
}

func TestSaveWaitsForTheLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	unlock, err := winsys.LockTransientFile(path + lockSuffix)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	cfg := Default()
	cfg.Control.Port = 9100
	done := make(chan error, 1)
	go func() { done <- Save(path, cfg) }()
	select {
	case <-done:
		t.Fatal("Save returned while the lock was held")
	case <-time.After(50 * time.Millisecond):
	}
	if err := unlock(); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Save: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Save did not return after the lock was released")
	}
	if got := mustLoad(t, path).Control.Port; got != 9100 {
		t.Errorf("control.port = %d, want 9100", got)
	}
}

// A context that ends during the wait ends the wait. The lock is held, so
// the first try fails and the second sleep cancels the context.
func TestUpdateStopsWhenTheContextEndsDuringTheWait(t *testing.T) {
	path := writeConfig(t, "[gateway]\nport = 9000\n")
	before := readBytes(t, path)
	clk := &fakeClock{now: time.Unix(0, 0)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sleeps := 0
	l := fileLock{
		lock: heldForever,
		sleep: func(ctx context.Context, d time.Duration) error {
			sleeps++
			if sleeps == 2 {
				cancel()
			}
			return clk.Sleep(ctx, d)
		},
		now:  clk.Now,
		wait: lockWait,
	}
	ran := false
	_, err := l.update(ctx, path, func(*Config) error {
		ran = true
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want one that is context.Canceled", err)
	}
	var p Problem
	if errors.As(err, &p) && p.Code == CodeFileBusy {
		t.Errorf("error = %#v, want the context's error and not file_busy", err)
	}
	if sleeps != 2 {
		t.Errorf("slept %d times, want 2", sleeps)
	}
	if ran {
		t.Error("change ran after the context ended")
	}
	if !bytes.Equal(readBytes(t, path), before) {
		t.Error("the cancelled Update changed the file")
	}
}

// A panic in change must release the lock: the next Update on the same path
// runs at once, and the first call wrote nothing.
func TestUpdateReleasesTheLockWhenChangePanics(t *testing.T) {
	path := writeConfig(t, "# keep me\n[gateway]\nport = 9000\n")
	before := readBytes(t, path)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic of change did not reach the caller")
			}
		}()
		_, _ = Update(context.Background(), path, func(c *Config) error {
			c.Updates.Check = false
			panic("change failed")
		})
	}()
	if !bytes.Equal(readBytes(t, path), before) {
		t.Error("a panicking change wrote the file")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := Update(ctx, path, func(c *Config) error {
		c.Updates.Check = false
		return nil
	}); err != nil {
		t.Fatalf("Update after a panic: %v", err)
	}
	if mustLoad(t, path).Updates.Check {
		t.Error("the second Update did not write its change")
	}
}

// Save waits for the same bound as Update, and then answers file_busy.
func TestSaveSaysBusyWhenTheLockStaysHeld(t *testing.T) {
	path := writeConfig(t, "[gateway]\nport = 9000\n")
	before := readBytes(t, path)
	clk := &fakeClock{now: time.Unix(0, 0)}
	l := fileLock{lock: heldForever, sleep: clk.Sleep, now: clk.Now, wait: lockWait}
	cfg := Default()
	cfg.Control.Port = 9100
	err := l.save(context.Background(), path, cfg)
	var p Problem
	if !errors.As(err, &p) || p.Code != CodeFileBusy {
		t.Fatalf("error = %#v, want a Problem with the code %s", err, CodeFileBusy)
	}
	if clk.slept != lockWait {
		t.Errorf("slept %s, want %s", clk.slept, lockWait)
	}
	if !bytes.Equal(readBytes(t, path), before) {
		t.Error("the busy Save changed the file")
	}
}
