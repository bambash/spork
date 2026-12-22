package store

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

var (
	errBoom = errors.New("boom")
	errHeld = errors.New("held by another program")
)

// fakeOps returns the system operations with no real waiting. A test
// replaces the steps it wants to fail.
func fakeOps(waits *[]time.Duration) fileOps {
	ops := systemOps()
	ops.held = func(err error) bool { return errors.Is(err, errHeld) }
	ops.sleep = func(d time.Duration) {
		if waits != nil {
			*waits = append(*waits, d)
		}
	}
	ops.pause = func(ctx context.Context, d time.Duration) error {
		if waits != nil {
			*waits = append(*waits, d)
		}
		return ctx.Err()
	}
	return ops
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func fileNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("list %s: %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func wantOnlyFile(t *testing.T, dir, name string) {
	t.Helper()
	names := fileNames(t, dir)
	if len(names) != 1 || names[0] != name {
		t.Errorf("folder holds %q, want only %q", names, name)
	}
}

func TestWriteFileAtomicCreatesAndReplaces(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")

	if err := WriteFileAtomic(path, []byte("first"), 0o600); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if got := readFile(t, path); got != "first" {
		t.Errorf("content = %q, want %q", got, "first")
	}

	if err := WriteFileAtomic(path, []byte("second, and longer"), 0o600); err != nil {
		t.Fatalf("second write: %v", err)
	}
	if got := readFile(t, path); got != "second, and longer" {
		t.Errorf("content = %q, want %q", got, "second, and longer")
	}

	if err := WriteFileAtomic(path, nil, 0o600); err != nil {
		t.Fatalf("empty write: %v", err)
	}
	if got := readFile(t, path); got != "" {
		t.Errorf("content = %q, want it empty", got)
	}
	wantOnlyFile(t, dir, "state.json")
}

func TestWriteFileAtomicSetsTheMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no file modes")
	}
	path := filepath.Join(t.TempDir(), "state.json")
	// 0o640 then 0o600: the mode is the one asked for, with or without an
	// old file, and whatever the umask is.
	for _, perm := range []os.FileMode{0o640, 0o600} {
		if err := WriteFileAtomic(path, []byte("x"), perm); err != nil {
			t.Fatalf("write with mode %o: %v", perm, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != perm {
			t.Errorf("mode = %o, want %o", got, perm)
		}
	}
}

func TestWriteFileAtomicNeedsTheFolder(t *testing.T) {
	dir := t.TempDir()
	err := WriteFileAtomic(filepath.Join(dir, "missing", "state.json"), []byte("x"), 0o600)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("error = %v, want one that is fs.ErrNotExist", err)
	}
	if names := fileNames(t, dir); len(names) != 0 {
		t.Errorf("the failed write left %q behind", names)
	}
}

func TestInterruptedWriteKeepsTheOldFile(t *testing.T) {
	const oldContent = "the old content, all of it"
	newContent := []byte("the new content that never arrives")

	tests := []struct {
		name string
		// fail replaces one step with a step that stops the write. It gets
		// a check to run at the moment of the failure.
		fail func(ops *fileOps, check func())
	}{
		{
			name: "the write stops half way",
			fail: func(ops *fileOps, check func()) {
				ops.write = func(f *os.File, data []byte) error {
					if _, err := f.Write(data[:len(data)/2]); err != nil {
						return err
					}
					check()
					return errBoom
				}
			},
		},
		{
			name: "the rename fails",
			fail: func(ops *fileOps, check func()) {
				ops.rename = func(oldpath, newpath string) error {
					check()
					return errBoom
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "state.json")
			if err := os.WriteFile(path, []byte(oldContent), 0o600); err != nil {
				t.Fatal(err)
			}

			checked := false
			ops := fakeOps(nil)
			tt.fail(&ops, func() {
				checked = true
				if got := readFile(t, path); got != oldContent {
					t.Errorf("content at the moment of the failure = %q, want the old content", got)
				}
			})

			err := writeFileAtomic(ops, path, newContent, 0o600)
			if !errors.Is(err, errBoom) {
				t.Fatalf("error = %v, want the injected failure", err)
			}
			if !strings.Contains(err.Error(), path) {
				t.Errorf("error %q does not name the file", err)
			}
			if !checked {
				t.Fatal("the failing step did not run")
			}
			if got := readFile(t, path); got != oldContent {
				t.Errorf("content after the failure = %q, want the old content", got)
			}
			wantOnlyFile(t, dir, "state.json")
		})
	}
}

func TestWriteFileAtomicWaitsForAHeldFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	var waits []time.Duration
	ops := fakeOps(&waits)
	attempts := 0
	ops.rename = func(oldpath, newpath string) error {
		attempts++
		if attempts <= 3 {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: errHeld}
		}
		return os.Rename(oldpath, newpath)
	}

	if err := writeFileAtomic(ops, path, []byte("new"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := readFile(t, path); got != "new" {
		t.Errorf("content = %q, want %q", got, "new")
	}
	if attempts != 4 || len(waits) != 3 {
		t.Errorf("attempts = %d and waits = %d, want 4 and 3", attempts, len(waits))
	}
	wantOnlyFile(t, dir, "state.json")
}

func TestRenameOverGivesUpAfterAboutOneSecond(t *testing.T) {
	var waits []time.Duration
	ops := fakeOps(&waits)
	attempts := 0
	ops.rename = func(oldpath, newpath string) error {
		attempts++
		return errHeld
	}

	err := renameOver(ops, "old", "new")
	if !errors.Is(err, errHeld) {
		t.Fatalf("error = %v, want the last rename error", err)
	}
	var total time.Duration
	for i, w := range waits {
		total += w
		if i > 0 && w < waits[i-1] {
			t.Errorf("wait %d is %v, shorter than the wait before it (%v)", i, w, waits[i-1])
		}
	}
	if total < heldWait || total > heldWait+heldWait/2 {
		t.Errorf("waited %v in total, want about %v", total, heldWait)
	}
	if attempts != len(waits)+1 {
		t.Errorf("attempts = %d, want one more than the %d waits", attempts, len(waits))
	}
	if attempts < 5 {
		t.Errorf("attempts = %d, want several within the wait", attempts)
	}
}

func TestRenameOverDoesNotRepeatOtherErrors(t *testing.T) {
	var waits []time.Duration
	ops := fakeOps(&waits)
	attempts := 0
	ops.rename = func(oldpath, newpath string) error {
		attempts++
		return errBoom
	}

	err := renameOver(ops, "old", "new")
	if !errors.Is(err, errBoom) {
		t.Fatalf("error = %v, want the rename error", err)
	}
	if attempts != 1 || len(waits) != 0 {
		t.Errorf("attempts = %d and waits = %d, want 1 and 0", attempts, len(waits))
	}
}

func TestIsTempName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"config.toml.spork-680439706.tmp", true},
		{"state.json.spork-0.tmp", true},
		{"a.spork-1.tmp", true},
		{"fleet.json.spork-4294967295.tmp", true},
		{"two.dots.spork-7.in.name.spork-42.tmp", true},
		{"", false},
		{".tmp", false},
		{"config.toml", false},
		{"config.toml.tmp", false},
		{"notes.tmp", false},
		// A similar name from another program has no mark.
		{"config.toml.680439706.tmp", false},
		{"config.toml.spork.tmp", false},
		{"config.toml.spork-.tmp", false},
		{"config.toml.spork-12a.tmp", false},
		{"config.toml.spork--12.tmp", false},
		{"config.toml.spork-1.2.tmp", false},
		// Eleven digits are more than a 32-bit number has.
		{"config.toml.spork-12345678901.tmp", false},
		// The mark needs a base name before it.
		{".spork-123.tmp", false},
		{"config.toml.SPORK-123.tmp", false},
		{"config.toml.spork-123.TMP", false},
		{"config.toml.spork-123.tmp.bak", false},
		{"config.toml.spork-123.tmp ", false},
		{"config.toml.spork-123", false},
	}
	for _, tt := range tests {
		if got := isTempName(tt.name); got != tt.want {
			t.Errorf("isTempName(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// makeOld sets the last change of a file or a folder to the given time.
func makeOld(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatalf("set the time of %s: %v", path, err)
	}
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("left behind"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveStaleTemp(t *testing.T) {
	dir := t.TempDir()
	longAgo := time.Now().Add(-3 * time.Hour)

	// Each entry but the fresh one is old. Only the first may go.
	stale := filepath.Join(dir, "state.json.spork-111.tmp")
	fresh := filepath.Join(dir, "config.toml.spork-222.tmp")
	otherName := filepath.Join(dir, "state.json")
	otherTemp := filepath.Join(dir, "notes.tmp")
	otherProgram := filepath.Join(dir, "state.json.333.tmp")
	folder := filepath.Join(dir, "fleet.json.spork-444.tmp")
	below := filepath.Join(dir, "below", "state.json.spork-555.tmp")

	for _, path := range []string{stale, fresh, otherName, otherTemp, otherProgram} {
		writeFile(t, path)
	}
	for _, path := range []string{folder, filepath.Dir(below)} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, below)
	for _, path := range []string{stale, otherName, otherTemp, otherProgram, below, folder, filepath.Dir(below)} {
		makeOld(t, path, longAgo)
	}

	removed, err := RemoveStaleTemp(dir, time.Hour)
	if err != nil {
		t.Fatalf("RemoveStaleTemp: %v", err)
	}
	if removed != 1 {
		t.Errorf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the old temporary file is still there (stat error: %v)", err)
	}
	kept := map[string]string{
		"a fresh temporary file":             fresh,
		"a file with another name":           otherName,
		"a file that only ends in .tmp":      otherTemp,
		"a temporary file without the mark":  otherProgram,
		"a folder with a matching name":      folder,
		"a temporary file in a folder below": below,
	}
	for what, path := range kept {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s is gone: %v", what, err)
		}
	}

	// A second call finds nothing to do.
	if removed, err := RemoveStaleTemp(dir, time.Hour); removed != 0 || err != nil {
		t.Errorf("second call: removed = %d and error = %v, want 0 and none", removed, err)
	}
}

func TestRemoveStaleTempLeavesALink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")
	writeFile(t, target)
	link := filepath.Join(dir, "state.json.spork-777.tmp")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("this system does not let the test make a link: %v", err)
	}

	// The test cannot set the time of the link itself on every system. With
	// the clock far ahead, the link and its target are both old, and only
	// the kind of the entry keeps the link.
	ops := fakeOps(nil)
	ops.now = func() time.Time { return time.Now().Add(100 * time.Hour) }
	removed, err := removeStaleTemp(ops, dir, time.Hour)
	if removed != 0 || err != nil {
		t.Errorf("removed = %d and error = %v, want 0 and none", removed, err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("the link is gone: %v", err)
	}
	if got := readFile(t, target); got != "left behind" {
		t.Errorf("the target of the link holds %q, want it as it was", got)
	}
}

// The age is measured from the last change of the file to now. A file must
// be older than the age, not as old.
func TestRemoveStaleTempMeasuresTheAge(t *testing.T) {
	const age = time.Hour
	// A whole second, because some file systems keep no smaller unit.
	changed := time.Date(2026, time.March, 4, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name string
		now  time.Time
		want int
	}{
		{"younger than the age", changed.Add(age - time.Second), 0},
		{"exactly as old as the age", changed.Add(age), 0},
		{"older than the age", changed.Add(age + time.Second), 1},
		{"changed after now", changed.Add(-time.Minute), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "state.json.spork-1.tmp")
			writeFile(t, path)
			makeOld(t, path, changed)

			ops := fakeOps(nil)
			ops.now = func() time.Time { return tt.now }
			removed, err := removeStaleTemp(ops, dir, age)
			if err != nil {
				t.Fatalf("removeStaleTemp: %v", err)
			}
			if removed != tt.want {
				t.Errorf("removed = %d, want %d", removed, tt.want)
			}
			if left := len(fileNames(t, dir)); left != 1-tt.want {
				t.Errorf("the folder holds %d files, want %d", left, 1-tt.want)
			}
		})
	}
}

func TestRemoveStaleTempPassesOverAFileItCannotRemove(t *testing.T) {
	dir := t.TempDir()
	longAgo := time.Now().Add(-3 * time.Hour)
	held := filepath.Join(dir, "state.json.spork-1.tmp")
	free := filepath.Join(dir, "state.json.spork-2.tmp")
	for _, path := range []string{held, free} {
		writeFile(t, path)
		makeOld(t, path, longAgo)
	}

	ops := fakeOps(nil)
	ops.remove = func(path string) error {
		if path == held {
			return &os.PathError{Op: "remove", Path: path, Err: errHeld}
		}
		return os.Remove(path)
	}
	removed, err := removeStaleTemp(ops, dir, time.Hour)
	if err != nil {
		t.Fatalf("removeStaleTemp: %v", err)
	}
	if removed != 1 {
		t.Errorf("removed = %d, want 1: the count holds only the files that are gone", removed)
	}
	wantOnlyFile(t, dir, filepath.Base(held))
}

func TestRemoveStaleTempNeedsTheFolder(t *testing.T) {
	removed, err := RemoveStaleTemp(filepath.Join(t.TempDir(), "missing"), time.Hour)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("error = %v, want one that is fs.ErrNotExist", err)
	}
	if removed != 0 {
		t.Errorf("removed = %d, want 0", removed)
	}
}

// RemoveStaleTemp must know the names that WriteFileAtomic gives. The test
// takes the name from a real write, so a change to one side that the other
// side does not follow fails here.
func TestRemoveStaleTempKnowsTheNamesOfWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	var tempName string
	ops := fakeOps(nil)
	ops.rename = func(oldpath, newpath string) error {
		tempName = filepath.Base(oldpath)
		return errBoom
	}
	if err := writeFileAtomic(ops, filepath.Join(dir, "state.json"), []byte("new"), 0o600); !errors.Is(err, errBoom) {
		t.Fatalf("error = %v, want the injected failure", err)
	}
	if !isTempName(tempName) {
		t.Fatalf("the temporary file was named %q, which isTempName does not accept", tempName)
	}

	// Put the file back as a crash would have left it.
	leftover := filepath.Join(dir, tempName)
	writeFile(t, leftover)
	makeOld(t, leftover, time.Now().Add(-3*time.Hour))
	removed, err := RemoveStaleTemp(dir, time.Hour)
	if removed != 1 || err != nil {
		t.Errorf("removed = %d and error = %v, want 1 and none", removed, err)
	}
	if names := fileNames(t, dir); len(names) != 0 {
		t.Errorf("the folder still holds %q", names)
	}
}

type record struct {
	Name  string   `json:"name"`
	Ports []int    `json:"ports"`
	Tags  []string `json:"tags,omitempty"`
}

func TestJSONRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record.json")
	want := record{Name: "pilot <light> & co", Ports: []int{7781, 7782}}

	if err := WriteJSON(path, want, 0o600); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	var got record
	if err := ReadJSON(path, &got); err != nil {
		t.Fatalf("ReadJSON: %v", err)
	}
	if got.Name != want.Name || len(got.Ports) != 2 || got.Ports[0] != 7781 || got.Ports[1] != 7782 || got.Tags != nil {
		t.Errorf("read back %+v, want %+v", got, want)
	}
}

func TestWriteJSONFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "record.json")
	if err := WriteJSON(path, record{Name: "a&b", Ports: []int{1}}, 0o600); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	want := "{\n  \"name\": \"a&b\",\n  \"ports\": [\n    1\n  ]\n}\n"
	if got := readFile(t, path); got != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
}

func TestWriteJSONRefusesAValueWithoutAJSONForm(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "record.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(path, map[string]any{"c": make(chan int)}, 0o600); err == nil {
		t.Fatal("WriteJSON accepted a channel")
	}
	if got := readFile(t, path); got != "old" {
		t.Errorf("content = %q, want the old content", got)
	}
	wantOnlyFile(t, dir, "record.json")
}

// heldReader returns a read function that fails with a held error for the
// first n calls, and then returns content.
func heldReader(n int, content []byte, calls *int) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		*calls++
		if *calls <= n {
			return nil, &fs.PathError{Op: "open", Path: path, Err: errHeld}
		}
		return content, nil
	}
}

func TestReadJSONWaitsForAHeldFile(t *testing.T) {
	var waits []time.Duration
	ops := fakeOps(&waits)
	calls := 0
	ops.readFile = heldReader(3, []byte(`{"name": "mirepoix"}`), &calls)

	var v record
	if err := readJSON(ops, "state.json", &v); err != nil {
		t.Fatalf("readJSON: %v", err)
	}
	if v.Name != "mirepoix" {
		t.Errorf("name = %q, want %q", v.Name, "mirepoix")
	}
	if calls != 4 || len(waits) != 3 {
		t.Errorf("attempts = %d and waits = %d, want 4 and 3", calls, len(waits))
	}
}

func TestReadJSONGivesUpOnAFileThatStaysHeld(t *testing.T) {
	var waits []time.Duration
	ops := fakeOps(&waits)
	calls := 0
	ops.readFile = heldReader(1<<30, nil, &calls)

	var v record
	err := readJSON(ops, "state.json", &v)
	if !errors.Is(err, errHeld) {
		t.Fatalf("error = %v, want the held error", err)
	}
	var decode *DecodeError
	if errors.As(err, &decode) {
		t.Errorf("error %v is a decode error; a file that is not read is not damaged", err)
	}
	var total time.Duration
	for _, w := range waits {
		total += w
	}
	if total < heldWait || total > heldWait+heldWait/2 {
		t.Errorf("waited %v in total, want between %v and %v", total, heldWait, heldWait+heldWait/2)
	}
	if calls != len(waits)+1 {
		t.Errorf("attempts = %d, want one more than the %d waits", calls, len(waits))
	}
}

func TestReadJSONDoesNotWaitForOtherErrors(t *testing.T) {
	tests := map[string]func(string) ([]byte, error){
		"missing": func(path string) ([]byte, error) {
			return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
		},
		"other error": func(path string) ([]byte, error) {
			return nil, &fs.PathError{Op: "open", Path: path, Err: errBoom}
		},
		"broken JSON": func(string) ([]byte, error) { return []byte(`{"name": `), nil },
	}
	for name, read := range tests {
		t.Run(name, func(t *testing.T) {
			var waits []time.Duration
			ops := fakeOps(&waits)
			calls := 0
			ops.readFile = func(path string) ([]byte, error) {
				calls++
				return read(path)
			}
			var v record
			err := readJSON(ops, "state.json", &v)
			if err == nil {
				t.Fatal("readJSON: no error")
			}
			if calls != 1 || len(waits) != 0 {
				t.Errorf("attempts = %d and waits = %d, want 1 and 0", calls, len(waits))
			}
			var decode *DecodeError
			if name == "broken JSON" {
				if !errors.As(err, &decode) {
					t.Errorf("error = %v, want a *DecodeError", err)
				}
			} else if errors.As(err, &decode) {
				t.Errorf("error = %v is a decode error; the file was not read", err)
			}
		})
	}
}

func TestReadFileContextEndsItsWaitsWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ops := fakeOps(nil)
	calls, waits := 0, 0
	ops.readFile = func(path string) ([]byte, error) {
		calls++
		return nil, &fs.PathError{Op: "open", Path: path, Err: errHeld}
	}
	ops.pause = func(ctx context.Context, d time.Duration) error {
		waits++
		if waits == 2 {
			cancel()
		}
		return ctx.Err()
	}

	_, err := readHeldContext(ctx, ops, "state.json")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want the context error", err)
	}
	if !errors.Is(err, errHeld) {
		t.Errorf("error = %v, want the held error as well", err)
	}
	if calls != 2 {
		t.Errorf("reads = %d, want 2", calls)
	}
}

func TestReadFileContextWithACanceledContextReadsOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ops := fakeOps(nil)
	calls := 0
	ops.readFile = func(path string) ([]byte, error) {
		calls++
		return nil, &fs.PathError{Op: "open", Path: path, Err: errHeld}
	}
	if _, err := readHeldContext(ctx, ops, "state.json"); !errors.Is(err, errHeld) {
		t.Errorf("held file: error = %v, want the held error", err)
	}
	if calls != 1 {
		t.Errorf("held file: reads = %d, want 1", calls)
	}

	calls = 0
	ops.readFile = func(string) ([]byte, error) {
		calls++
		return []byte("good"), nil
	}
	data, err := readHeldContext(ctx, ops, "state.json")
	if err != nil || string(data) != "good" {
		t.Errorf("readable file: data = %q, error = %v", data, err)
	}
	if calls != 1 {
		t.Errorf("readable file: reads = %d, want 1", calls)
	}
}

func TestReadFileContextReportsAMissingFileAtOnce(t *testing.T) {
	var waits []time.Duration
	ops := fakeOps(&waits)
	ops.readFile = func(path string) ([]byte, error) {
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	_, err := readHeldContext(context.Background(), ops, "missing.json")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error = %v, want fs.ErrNotExist", err)
	}
	if len(waits) != 0 {
		t.Errorf("waits = %v, want none", waits)
	}
}

func TestReadJSONOnceDoesNotWait(t *testing.T) {
	dir := t.TempDir()
	var v record

	held := filepath.Join(dir, "held.json")
	calls := 0
	ops := fakeOps(nil)
	ops.readFile = heldReader(1<<30, nil, &calls)
	if err := readJSONOnce(ops, held, &v); !errors.Is(err, errHeld) {
		t.Errorf("held file: error = %v, want the held error", err)
	}
	if calls != 1 {
		t.Errorf("held file: reads = %d, want 1", calls)
	}

	damaged := filepath.Join(dir, "damaged.json")
	if err := os.WriteFile(damaged, []byte(`{"name": `), 0o600); err != nil {
		t.Fatal(err)
	}
	var decode *DecodeError
	if err := ReadJSONOnce(damaged, &v); !errors.As(err, &decode) {
		t.Errorf("damaged file: error = %v, want a *DecodeError", err)
	}

	err := ReadJSONOnce(filepath.Join(dir, "missing.json"), &v)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: error = %v, want fs.ErrNotExist", err)
	}
}

func TestReadJSONMissingFile(t *testing.T) {
	var v record
	err := ReadJSON(filepath.Join(t.TempDir(), "missing.json"), &v)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("error = %v, want one that is fs.ErrNotExist", err)
	}
}

func TestReadJSONNamesTheBrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken.json")
	if err := os.WriteFile(path, []byte(`{"name": `), 0o600); err != nil {
		t.Fatal(err)
	}
	var v record
	err := ReadJSON(path, &v)
	if err == nil {
		t.Fatal("ReadJSON accepted a broken file")
	}
	if errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error %v says the file is missing", err)
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error %q does not name the file", err)
	}
}

func TestOwnerOnlyMode(t *testing.T) {
	tests := []struct {
		perm os.FileMode
		want bool
	}{
		{0o600, true},
		{0o400, true},
		{0o700, true},
		{0o644, false},
		{0o640, false},
		{0o604, false},
		{0o660, false},
		{0o666, false},
	}
	for _, tt := range tests {
		if got := ownerOnlyMode(tt.perm); got != tt.want {
			t.Errorf("ownerOnlyMode(%#o) = %v, want %v", tt.perm, got, tt.want)
		}
	}
}

// The write asks for an owner-only temporary file exactly when the mode
// admits no group and no others.
func TestWriteFileAtomicChoosesTheTemporaryFile(t *testing.T) {
	for _, tt := range []struct {
		perm os.FileMode
		want bool
	}{{0o600, true}, {0o644, false}} {
		dir := t.TempDir()
		ops := fakeOps(nil)
		var asked []bool
		ops.createTemp = func(d, base string, ownerOnly bool) (*os.File, error) {
			asked = append(asked, ownerOnly)
			if d != dir || base != "secret" {
				t.Errorf("createTemp(%q, %q), want the folder and the base name of the target", filepath.Base(d), base)
			}
			return os.CreateTemp(d, tempPattern(base))
		}
		if err := writeFileAtomic(ops, filepath.Join(dir, "secret"), []byte("x"), tt.perm); err != nil {
			t.Fatal(err)
		}
		if len(asked) != 1 || asked[0] != tt.want {
			t.Errorf("perm %#o: createTemp asked for ownerOnly = %v, want [%v]", tt.perm, asked, tt.want)
		}
		wantOnlyFile(t, dir, "secret")
	}
}

func TestWriteFileAtomicReportsATemporaryFileThatCannotBeCreated(t *testing.T) {
	dir := t.TempDir()
	ops := fakeOps(nil)
	ops.createTemp = func(string, string, bool) (*os.File, error) { return nil, errBoom }
	err := writeFileAtomic(ops, filepath.Join(dir, "secret"), []byte("x"), 0o600)
	if !errors.Is(err, errBoom) {
		t.Fatalf("error = %v, want one that wraps the cause", err)
	}
	if names := fileNames(t, dir); len(names) != 0 {
		t.Errorf("folder holds %q, want nothing", names)
	}
}

func TestCreateUnique(t *testing.T) {
	dir := t.TempDir()
	numbers := []uint32{7, 7, 4294967295}
	next := func() uint32 { n := numbers[0]; numbers = numbers[1:]; return n }
	taken := map[string]bool{}
	create := func(path string) (*os.File, error) {
		if taken[path] {
			return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrExist}
		}
		taken[path] = true
		return os.Create(path)
	}

	first, err := createUnique(dir, "state.json", next, create)
	if err != nil {
		t.Fatal(err)
	}
	first.Close()
	// The second call draws 7 again, finds the name taken, and draws again.
	second, err := createUnique(dir, "state.json", next, create)
	if err != nil {
		t.Fatal(err)
	}
	second.Close()

	names := fileNames(t, dir)
	want := []string{"state.json.spork-4294967295.tmp", "state.json.spork-7.tmp"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("folder holds %q, want %q", names, want)
	}
	for _, name := range names {
		if !isTempName(name) {
			t.Errorf("isTempName(%q) = false, want true", name)
		}
	}
}

func TestCreateUniqueStopsOnAnotherError(t *testing.T) {
	calls := 0
	_, err := createUnique(t.TempDir(), "a", func() uint32 { return 1 }, func(string) (*os.File, error) {
		calls++
		return nil, errBoom
	})
	if !errors.Is(err, errBoom) || calls != 1 {
		t.Errorf("error = %v after %d calls, want the cause after 1", err, calls)
	}
}

func TestCreateUniqueGivesUp(t *testing.T) {
	calls := 0
	_, err := createUnique(t.TempDir(), "a", func() uint32 { return 1 }, func(string) (*os.File, error) {
		calls++
		return nil, fs.ErrExist
	})
	if !errors.Is(err, fs.ErrExist) || calls != maxTempTries {
		t.Errorf("error = %v after %d calls, want fs.ErrExist after %d", err, calls, maxTempTries)
	}
}

// wantPrivateFile fails the test unless only the owner of path can open it.
// On Windows it reads the access list, and the test is skipped when the
// volume keeps none. On other systems it checks that the mode is 0o600.
func wantPrivateFile(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		keeps, err := winsys.KeepsAccessLists(filepath.Dir(path))
		if err != nil {
			t.Fatalf("KeepsAccessLists: %v", err)
		}
		if !keeps {
			t.Skip("the volume of the temporary folder keeps no access lists")
		}
		list, err := winsys.Access(path)
		if err != nil {
			t.Fatalf("Access: %v", err)
		}
		if !list.OwnerOnly() {
			t.Errorf("%s: another account can open it", filepath.Base(path))
		}
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != secretMode {
		t.Errorf("%s: mode = %o, want %o", filepath.Base(path), got, secretMode)
	}
}

// TestWriteSecretFileModeIs0600 checks a new secret file. The content is
// read back without printing it.
func TestWriteSecretFileModeIs0600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key.txt")
	const secret = "invented-secret-0001"
	if err := WriteSecretFile(path, []byte(secret)); err != nil {
		t.Fatalf("WriteSecretFile: %v", err)
	}
	wantPrivateFile(t, path)
	if readFile(t, path) != secret {
		t.Error("the content of the file differs from what was written")
	}
}

// TestWriteSecretFileReplaceKeepsItPrivate replaces a file that was not
// private. The new file is private, the content is the new one, and no
// temporary file is left.
func TestWriteSecretFileReplaceKeepsItPrivate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "key.txt")
	if err := WriteFileAtomic(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteSecretFile(path, []byte("invented-secret-0002")); err != nil {
		t.Fatalf("WriteSecretFile: %v", err)
	}
	wantPrivateFile(t, path)
	if readFile(t, path) != "invented-secret-0002" {
		t.Error("the content is not the new one")
	}
	wantOnlyFile(t, dir, "key.txt")
}

// TestWriteSecretTempFileIsPrivateFromItsStart checks the temporary file of
// the write as soon as it exists, before any content is written to it.
func TestWriteSecretTempFileIsPrivateFromItsStart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "key.txt")
	ops := fakeOps(nil)
	create := ops.createTemp
	ops.createTemp = func(dir, base string, ownerOnly bool) (*os.File, error) {
		if !ownerOnly {
			t.Error("the temporary file of a secret is not asked to be owner only")
		}
		f, err := create(dir, base, ownerOnly)
		if err == nil {
			wantPrivateFile(t, f.Name())
		}
		return f, err
	}
	if err := writeSecret(ops, path, []byte("invented-secret-0003")); err != nil {
		t.Fatalf("writeSecret: %v", err)
	}
	wantPrivateFile(t, path)
}

// TestWriteSecretFileFailedWriteKeepsTheOldFile fails each step after the
// temporary file exists. The old file stays, no temporary file is left, and
// the error does not hold the secret.
func TestWriteSecretFileFailedWriteKeepsTheOldFile(t *testing.T) {
	const secret = "invented-secret-0004"
	steps := map[string]func(ops *fileOps){
		"write":  func(ops *fileOps) { ops.write = func(*os.File, []byte) error { return errBoom } },
		"rename": func(ops *fileOps) { ops.rename = func(string, string) error { return errBoom } },
		"create": func(ops *fileOps) {
			ops.createTemp = func(string, string, bool) (*os.File, error) { return nil, errBoom }
		},
		"sync": func(ops *fileOps) { ops.sync = func(*os.File) error { return errBoom } },
	}
	for name, fail := range steps {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "key.txt")
			if err := WriteSecretFile(path, []byte("old")); err != nil {
				t.Fatal(err)
			}
			ops := fakeOps(nil)
			fail(&ops)
			err := writeSecret(ops, path, []byte(secret))
			if err == nil {
				t.Fatal("the write did not fail")
			}
			if strings.Contains(err.Error(), secret) {
				t.Error("the error holds the secret")
			}
			if readFile(t, path) != "old" {
				t.Error("the old content is not kept")
			}
			wantOnlyFile(t, dir, "key.txt")
		})
	}
}

func TestWriteSecretFileNeedsTheFolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "key.txt")
	if err := WriteSecretFile(path, []byte("invented-secret-0005")); err == nil {
		t.Fatal("WriteSecretFile in a folder that does not exist did not fail")
	}
}

type secretRecord struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
}

// TestWriteSecretJSONRoundTrip writes a record as a secret, reads it back,
// and checks that the text is the same as WriteJSON gives for it.
func TestWriteSecretJSONRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keys.json")
	plain := filepath.Join(dir, "plain.json")
	in := secretRecord{Name: "a & b", Hash: "invented-hash-0006"}
	if err := WriteSecretJSON(path, in); err != nil {
		t.Fatalf("WriteSecretJSON: %v", err)
	}
	wantPrivateFile(t, path)
	var out secretRecord
	if err := ReadJSON(path, &out); err != nil {
		t.Fatalf("ReadJSON: %v", err)
	}
	if out != in {
		t.Error("the record read back differs from the one written")
	}
	if err := WriteJSON(plain, in, 0o600); err != nil {
		t.Fatal(err)
	}
	if readFile(t, path) != readFile(t, plain) {
		t.Error("WriteSecretJSON writes other text than WriteJSON")
	}
}

// TestWriteSecretJSONRefusesAValueWithoutAJSONForm leaves no file behind.
func TestWriteSecretJSONRefusesAValueWithoutAJSONForm(t *testing.T) {
	dir := t.TempDir()
	if err := WriteSecretJSON(filepath.Join(dir, "x.json"), make(chan int)); err == nil {
		t.Fatal("a channel was written as JSON")
	}
	if n := len(fileNames(t, dir)); n != 0 {
		t.Errorf("the folder holds %d files after a refused write, want none", n)
	}
}

// TestWriteSecretFileNameTakenIsNotOverwritten draws a temporary name that
// already exists. The create fails for that name, which is not followed or
// overwritten, and the write uses the next name. The file that exists keeps
// its content.
func TestWriteSecretFileNameTakenIsNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "key.txt")
	taken := filepath.Join(dir, "key.txt"+tempMark+"5"+tempSuffix)
	if err := os.WriteFile(taken, []byte("other program's file"), 0o600); err != nil {
		t.Fatal(err)
	}
	// An exclusive create, as os.CreateTemp and winsys.CreateOwnerOnly make.
	excl := func(name string) (*os.File, error) {
		return os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, secretMode)
	}
	numbers := []uint32{5, 6}
	next := func() uint32 { n := numbers[0]; numbers = numbers[1:]; return n }
	ops := fakeOps(nil)
	var drawn []string
	ops.createTemp = func(dir, base string, _ bool) (*os.File, error) {
		f, err := createUnique(dir, base, next, func(name string) (*os.File, error) {
			drawn = append(drawn, filepath.Base(name))
			return excl(name)
		})
		return f, err
	}
	if err := writeSecret(ops, path, []byte("invented-secret-0007")); err != nil {
		t.Fatalf("writeSecret: %v", err)
	}
	if got := readFile(t, taken); got != "other program's file" {
		t.Error("the file that held the name was changed")
	}
	if len(drawn) != 2 || drawn[0] != filepath.Base(taken) {
		t.Errorf("names tried = %q, want the taken name first and then one more", drawn)
	}
	if readFile(t, path) != "invented-secret-0007" {
		t.Error("the target does not hold the new content")
	}
}
