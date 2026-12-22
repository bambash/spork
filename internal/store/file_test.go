package store

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// errFileHeld stands for the error of a file that another program holds.
var errFileHeld = errors.New("held by another program")

// testClock is the clock of a File under test. Tests move it, so that no
// test waits in real time.
type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time { return c.now }

// heldFile reads a file that a test can hold. While it is held, a read fails
// as a sharing violation does.
type heldFile struct {
	held  bool
	reads int
}

func (h *heldFile) read(path string) ([]byte, error) {
	h.reads++
	// A file that does not exist is not held: the system says so at once.
	if _, err := os.Stat(path); h.held && err == nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: errFileHeld}
	}
	return os.ReadFile(path)
}

// newTestFile returns a File for a file in a folder under t.TempDir(), with
// the clock and the reader of the test. The waits of a held file are counted
// and release the file on the first wait when release is true.
func newTestFile(t *testing.T, opts FileOptions, clock *testClock, h *heldFile) (*File, *int) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	opts.Now = clock.Now
	opts.ReadFile = h.read
	f := NewFile(filepath.Join(dir, "prep.json"), opts)
	waits := 0
	f.ops.sleep = func(time.Duration) { waits++ }
	f.ops.held = func(err error) bool { return errors.Is(err, errFileHeld) }
	return f, &waits
}

// writeTestFile writes content to the file of f.
func writeTestFile(t *testing.T, f *File, content string) {
	t.Helper()
	if err := os.WriteFile(f.Path(), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// decodeInto returns a decode function that accepts the text "good" and
// fails for any other content.
func decodeInto(got *string) func([]byte) error {
	return func(data []byte) error {
		if string(data) != "good" {
			return errors.New("not the good content")
		}
		*got = string(data)
		return nil
	}
}

func TestFileReadsTheThreeCases(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	tests := []struct {
		name     string
		damaged  DamagedRule
		maxBytes int64
		content  string // "" means the file does not exist
		held     bool
		want     string // "missing", "notread", "damaged", "damaged-kept", "good", "too-large"
	}{
		{"missing", MoveDamagedAside, 0, "", false, "missing"},
		{"not read", MoveDamagedAside, 0, "good", true, "notread"},
		{"damaged and moved aside", MoveDamagedAside, 0, "bad", false, "damaged"},
		{"damaged and kept", ReplaceDamaged, 0, "bad", false, "damaged-kept"},
		{"too large", MoveDamagedAside, 4, "good!!", false, "damaged"},
		{"good", MoveDamagedAside, 0, "good", false, "good"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &heldFile{held: tt.held}
			f, _ := newTestFile(t, FileOptions{Damaged: tt.damaged, MaxBytes: tt.maxBytes}, clock, h)
			if tt.content != "" {
				writeTestFile(t, f, tt.content)
			}
			var got string
			err := f.Read(decodeInto(&got))
			switch tt.want {
			case "missing":
				if !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("Read = %v, want fs.ErrNotExist itself", err)
				}
				if f.Unread() != nil {
					t.Errorf("a missing file is not settled: %v", f.Unread())
				}
			case "notread":
				var nr *NotReadError
				if !errors.As(err, &nr) {
					t.Fatalf("Read = %v, want a *NotReadError", err)
				}
				if f.Unread() == nil {
					t.Error("Unread is nil for a file that was not read")
				}
			case "damaged", "damaged-kept":
				var de *DamagedError
				if !errors.As(err, &de) {
					t.Fatalf("Read = %v, want a *DamagedError", err)
				}
				if (tt.want == "damaged") != (de.MovedTo != "") {
					t.Errorf("MovedTo = %q for %s", de.MovedTo, tt.want)
				}
				if tt.want == "damaged" {
					if _, err := os.Stat(f.Path()); !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("the damaged file is still in place: %v", err)
					}
					if _, err := os.Stat(filepath.Join(filepath.Dir(f.Path()), de.MovedTo)); err != nil {
						t.Errorf("the file moved aside is not there: %v", err)
					}
				}
			case "good":
				if err != nil {
					t.Fatalf("Read = %v", err)
				}
				if got != "good" {
					t.Errorf("decoded %q", got)
				}
			}
		})
	}
}

func TestFileSaveRefusesUntilARead(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h := &heldFile{}
	f, _ := newTestFile(t, FileOptions{}, clock, h)
	writeTestFile(t, f, "good")
	before, _ := os.ReadFile(f.Path())
	written := 0
	write := func(string) error { written++; return nil }

	if err := f.Save(write); err == nil {
		t.Fatal("Save before a read was accepted")
	}
	if written != 0 {
		t.Error("write was called before a read")
	}

	h.held = true
	var got string
	if err := f.Read(decodeInto(&got)); err == nil {
		t.Fatal("a held file was read")
	}
	var nr *NotReadError
	if err := f.Save(write); !errors.As(err, &nr) || written != 0 {
		t.Fatalf("Save of a file that was not read = %v, writes = %d", err, written)
	}
	if after, _ := os.ReadFile(f.Path()); string(after) != string(before) {
		t.Error("the bytes changed while the file was not read")
	}

	h.held = false
	clock.now = clock.now.Add(2 * time.Second)
	if settled, err := f.Retry(decodeInto(&got)); !settled || err != nil {
		t.Fatalf("Retry after the hold = %v, %v", settled, err)
	}
	if err := f.Save(write); err != nil || written != 1 {
		t.Errorf("Save after a good Retry = %v, writes = %d", err, written)
	}
}

func TestFileSaveAfterAMissingFile(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	f, _ := newTestFile(t, FileOptions{}, clock, &heldFile{})
	if err := f.Read(func([]byte) error { return nil }); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Read of a missing file = %v", err)
	}
	written := 0
	if err := f.Save(func(string) error { written++; return nil }); err != nil || written != 1 {
		t.Errorf("Save after a missing file = %v, writes = %d", err, written)
	}
}

func TestFileRetryDoesNotWait(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h := &heldFile{held: true}
	f, waits := newTestFile(t, FileOptions{}, clock, h)
	writeTestFile(t, f, "good")
	_ = f.Read(func([]byte) error { return nil })
	*waits = 0
	clock.now = clock.now.Add(2 * time.Second)
	settled, err := f.Retry(func([]byte) error { return nil })
	if settled || err == nil {
		t.Fatalf("Retry of a held file = %v, %v", settled, err)
	}
	if *waits != 0 {
		t.Errorf("Retry waited %d times", *waits)
	}
}

func TestFileRetryKeepsTheGap(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h := &heldFile{held: true}
	f, _ := newTestFile(t, FileOptions{}, clock, h)
	writeTestFile(t, f, "good")
	_ = f.Read(func([]byte) error { return nil })
	reads := h.reads

	// A try less than retryGap ago gives the kept error and reads nothing.
	clock.now = clock.now.Add(retryGap / 2)
	settled, err := f.Retry(func([]byte) error { return nil })
	if settled || err == nil {
		t.Fatalf("Retry inside the gap = %v, %v", settled, err)
	}
	if h.reads != reads {
		t.Error("Retry inside the gap read the file")
	}

	// A last try in the future counts as no try.
	clock.now = clock.now.Add(-time.Hour)
	h.held = false
	var got string
	if settled, err := f.Retry(decodeInto(&got)); !settled || err != nil {
		t.Errorf("Retry after the clock went back = %v, %v", settled, err)
	}
	if h.reads == reads {
		t.Error("a last try in the future blocked the read")
	}
}

func TestFileReadWaitsForAHeldFile(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h := &heldFile{held: true}
	f, waits := newTestFile(t, FileOptions{}, clock, h)
	writeTestFile(t, f, "good")
	f.ops.sleep = func(time.Duration) {
		*waits++
		h.held = false
	}
	var got string
	if err := f.Read(decodeInto(&got)); err != nil {
		t.Fatalf("Read of a file that was released = %v", err)
	}
	if *waits != 1 || got != "good" {
		t.Errorf("waits = %d, decoded %q", *waits, got)
	}
}

func TestFileOfAMissingFileDoesNotWait(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	f, waits := newTestFile(t, FileOptions{}, clock, &heldFile{held: true})
	_ = f.Read(func([]byte) error { return nil })
	if *waits != 0 {
		t.Errorf("a missing file waited %d times", *waits)
	}
}

func TestFileKeepsADamagedFileItCannotMove(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h := &heldFile{}
	f, _ := newTestFile(t, FileOptions{}, clock, h)
	writeTestFile(t, f, "bad")
	before, _ := os.ReadFile(f.Path())
	f.ops.rename = func(oldpath, newpath string) error {
		return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: errFileHeld}
	}
	var got string
	err := f.Read(decodeInto(&got))
	var nr *NotReadError
	if !errors.As(err, &nr) {
		t.Fatalf("Read of a damaged file that cannot move = %v, want a *NotReadError", err)
	}
	written := 0
	if err := f.Save(func(string) error { written++; return nil }); err == nil || written != 0 {
		t.Errorf("Save after the failed move = %v, writes = %d", err, written)
	}
	if after, _ := os.ReadFile(f.Path()); string(after) != string(before) {
		t.Error("the damaged file changed")
	}
	if text := err.Error(); strings.Contains(text, filepath.Dir(f.Path())) {
		t.Errorf("the error of the failed move holds the folder: %q", text)
	}
}

// TestCauseHoldsNoPath: Cause gives the operation and the cause of a file
// error, without the path, and errors.Is still finds the cause.
func TestCauseHoldsNoPath(t *testing.T) {
	const p = `C:\Users\someone\state\prep.json`
	inner := errors.New("access is denied")
	tests := []struct {
		name string
		err  error
		want string // "" means nil
	}{
		{"nil", nil, ""},
		{"a path error wrapped twice", fmt.Errorf("a: %w", fmt.Errorf("b: %w", &fs.PathError{Op: "open", Path: p, Err: inner})), "open: access is denied"},
		{"a link error", &os.LinkError{Op: "rename", Old: p + ".tmp", New: p, Err: inner}, "rename: access is denied"},
		{"joined errors with a path error", errors.Join(errors.New("other"), &fs.PathError{Op: "read", Path: p, Err: inner}), "read: access is denied"},
		{"a plain wrapped error", fmt.Errorf("outer: %w", inner), "access is denied"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Cause(tt.err)
			if tt.want == "" {
				if got != nil {
					t.Fatalf("Cause(nil) = %v", got)
				}
				return
			}
			if got == nil {
				t.Fatal("Cause = nil")
			}
			if got.Error() != tt.want {
				t.Errorf("Cause = %q, want %q", got.Error(), tt.want)
			}
			if strings.Contains(got.Error(), p) || strings.Contains(got.Error(), filepath.Dir(p)) {
				t.Errorf("Cause holds the path: %q", got.Error())
			}
			if !errors.Is(got, inner) {
				t.Errorf("errors.Is does not find the cause: %v", got)
			}
		})
	}
}

// TestReadNowReadsWithinTheGap: a read that failed and a try that follows at
// once. ReadNow makes one read and settles the file, where Retry would not read.
func TestReadNowReadsWithinTheGap(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h := &heldFile{held: true}
	f, _ := newTestFile(t, FileOptions{}, clock, h)
	writeTestFile(t, f, "good")
	if err := f.Read(func([]byte) error { return nil }); err == nil {
		t.Fatal("a held file was read")
	}
	h.held = false
	reads := h.reads
	var got string
	if err := f.ReadNow(decodeInto(&got)); err != nil {
		t.Fatalf("ReadNow = %v", err)
	}
	if h.reads-reads != 1 {
		t.Errorf("ReadNow read %d times, want 1", h.reads-reads)
	}
	if got != "good" || f.Unread() != nil {
		t.Errorf("decoded %q, unread = %v", got, f.Unread())
	}
}

// TestReadNowDoesNotWait: a held file gives a *NotReadError at once, with one
// read and no wait.
func TestReadNowDoesNotWait(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h := &heldFile{}
	f, _ := newTestFile(t, FileOptions{}, clock, h)
	writeTestFile(t, f, "good")
	f.ops.sleep = func(time.Duration) { t.Error("ReadNow waited for a held file") }
	h.held = true
	reads := h.reads
	var nr *NotReadError
	if err := f.ReadNow(func([]byte) error { return nil }); !errors.As(err, &nr) {
		t.Fatalf("ReadNow = %v, want a *NotReadError", err)
	}
	if h.reads-reads != 1 {
		t.Errorf("ReadNow read %d times, want 1", h.reads-reads)
	}
}

// TestReadNowOfASettledFileReadsNothing: a settled file is not read again.
func TestReadNowOfASettledFileReadsNothing(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h := &heldFile{}
	f, _ := newTestFile(t, FileOptions{}, clock, h)
	writeTestFile(t, f, "good")
	if err := f.Read(func([]byte) error { return nil }); err != nil {
		t.Fatalf("Read = %v", err)
	}
	reads := h.reads
	if err := f.ReadNow(func([]byte) error { return nil }); err != nil {
		t.Fatalf("ReadNow of a settled file = %v", err)
	}
	if h.reads != reads {
		t.Errorf("ReadNow of a settled file read %d times", h.reads-reads)
	}
}

// TestAReadIsBounded: readUpTo reads one byte more than the limit, so a file
// that grew past the limit after its size check shows as too large.
func TestAReadIsBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.json")
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := readUpTo(16)(path)
	if err != nil {
		t.Fatalf("readUpTo = %v", err)
	}
	if len(data) != 17 {
		t.Errorf("read %d bytes, want 17", len(data))
	}
}

// TestNewFileBoundsItsSystemRead: a File with a size limit and no reader of its
// own reads at most limit+1 bytes, so a file that is too large is never read
// whole. A file of exactly the limit is read and settled, and a file one byte
// over is damaged.
func TestNewFileBoundsItsSystemRead(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	const limit = 16
	dir := t.TempDir()
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, bytes.Repeat([]byte("x"), 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	f := NewFile(big, FileOptions{MaxBytes: limit, Now: clock.Now})
	data, err := f.ops.readFile(big)
	if err != nil {
		t.Fatalf("the system read = %v", err)
	}
	if len(data) != limit+1 {
		t.Errorf("the system read gave %d bytes, want %d", len(data), limit+1)
	}

	exact := filepath.Join(t.TempDir(), "prep.json")
	if err := os.WriteFile(exact, bytes.Repeat([]byte("g"), limit), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []byte
	fe := NewFile(exact, FileOptions{MaxBytes: limit, Now: clock.Now})
	if err := fe.Read(func(d []byte) error { got = append([]byte(nil), d...); return nil }); err != nil {
		t.Fatalf("Read of a file of exactly the limit = %v", err)
	}
	if len(got) != limit {
		t.Errorf("Read gave %d bytes of a file of %d", len(got), limit)
	}

	over := filepath.Join(t.TempDir(), "prep.json")
	if err := os.WriteFile(over, bytes.Repeat([]byte("o"), limit+1), 0o600); err != nil {
		t.Fatal(err)
	}
	var de *DamagedError
	fo := NewFile(over, FileOptions{MaxBytes: limit, Now: clock.Now})
	if err := fo.Read(func([]byte) error { return nil }); !errors.As(err, &de) {
		t.Fatalf("Read of a file of limit+1 bytes = %v, want a *DamagedError", err)
	}
}

// TestAFileThatGrewIsDamaged: a file that grows between its size check and its
// read is damaged, and the file moved aside keeps every byte.
func TestAFileThatGrewIsDamaged(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const limit = 16
	path := filepath.Join(dir, "prep.json")
	if err := os.WriteFile(path, []byte("good"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := NewFile(path, FileOptions{Damaged: MoveDamagedAside, MaxBytes: limit, Now: clock.Now})
	bounded := readUpTo(limit)
	grow := strings.Repeat("+", 40)
	f.ops.readFile = func(p string) ([]byte, error) {
		file, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return nil, err
		}
		if _, err := file.WriteString(grow); err != nil {
			file.Close()
			return nil, err
		}
		if err := file.Close(); err != nil {
			return nil, err
		}
		return bounded(p)
	}
	var de *DamagedError
	if err := f.Read(func([]byte) error { return nil }); !errors.As(err, &de) {
		t.Fatalf("Read of a file that grew = %v, want a *DamagedError", err)
	}
	if de.MovedTo == "" {
		t.Fatal("the file that grew was not moved aside")
	}
	data, err := os.ReadFile(filepath.Join(dir, de.MovedTo))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "good"+grow {
		t.Errorf("the file moved aside holds %d bytes, want every byte (%d)", len(data), len("good"+grow))
	}
}

// TestASecondDamagedFileOfTheSameSecondKeepsBoth: two damaged files in one
// second get two names. The second name ends in the counter, and each file
// keeps its own bytes.
func TestASecondDamagedFileOfTheSameSecondKeepsBoth(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h := &heldFile{}
	f, _ := newTestFile(t, FileOptions{}, clock, h)
	stamp := clock.now.UTC().Format(unreadableStamp)
	bad := func(decode func([]byte) error) *DamagedError {
		t.Helper()
		var de *DamagedError
		if err := f.Read(decode); !errors.As(err, &de) {
			t.Fatalf("Read = %v, want a *DamagedError", err)
		}
		return de
	}
	reject := func([]byte) error { return errors.New("bad") }

	writeTestFile(t, f, "first")
	first := bad(reject)
	writeTestFile(t, f, "second")
	second := bad(reject)

	if want := "prep.unreadable-" + stamp + ".json"; first.MovedTo != want {
		t.Errorf("first MovedTo = %q, want %q", first.MovedTo, want)
	}
	if want := "prep.unreadable-" + stamp + "-2.json"; second.MovedTo != want {
		t.Errorf("second MovedTo = %q, want %q", second.MovedTo, want)
	}
	for name, want := range map[string]string{first.MovedTo: "first", second.MovedTo: "second"} {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(f.Path()), name))
		if err != nil {
			t.Fatalf("the file moved aside %s is missing: %v", name, err)
		}
		if string(data) != want {
			t.Errorf("%s holds %q, want %q", name, data, want)
		}
	}
}

// TestFileTooLargeIsDamagedWithoutARead: with the system reader, a file one byte
// over the limit is moved aside by its size, and its content is never read.
func TestFileTooLargeIsDamagedWithoutARead(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const limit = 16
	path := filepath.Join(dir, "prep.json")
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), limit+1), 0o600); err != nil {
		t.Fatal(err)
	}
	f := NewFile(path, FileOptions{Damaged: MoveDamagedAside, MaxBytes: limit, Now: clock.Now})
	reads := 0
	f.ops.readFile = func(string) ([]byte, error) {
		reads++
		return nil, errors.New("the reader must not run for a file over the limit")
	}
	var de *DamagedError
	if err := f.Read(func([]byte) error { return nil }); !errors.As(err, &de) {
		t.Fatalf("Read of a file over the limit = %v, want a *DamagedError", err)
	}
	if reads != 0 {
		t.Errorf("the file was read %d times, want none", reads)
	}
	if de.MovedTo == "" {
		t.Error("the file over the limit was not moved aside")
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the file is still in place: %v", err)
	}
}

// TestAFileIsKeptWhenEveryAsideNameIsTaken: when the names of one second are all
// taken, a damaged file is not moved over one of them. It counts as not read.
func TestAFileIsKeptWhenEveryAsideNameIsTaken(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h := &heldFile{}
	f, _ := newTestFile(t, FileOptions{}, clock, h)
	stamp := clock.now.UTC().Format(unreadableStamp)
	taken := []string{"prep.unreadable-" + stamp + ".json"}
	for i := 2; i <= asideNames; i++ {
		taken = append(taken, fmt.Sprintf("prep.unreadable-%s-%d.json", stamp, i))
	}
	for _, name := range taken {
		writeTestFile(t, &File{path: filepath.Join(filepath.Dir(f.Path()), name)}, "earlier")
	}
	writeTestFile(t, f, "bad")
	before, _ := os.ReadFile(f.Path())

	var nr *NotReadError
	if err := f.Read(func([]byte) error { return errors.New("bad") }); !errors.As(err, &nr) {
		t.Fatalf("Read with every aside name taken = %v, want a *NotReadError", err)
	}
	if after, _ := os.ReadFile(f.Path()); string(after) != string(before) {
		t.Error("the damaged file changed")
	}
	for _, name := range taken {
		if data, _ := os.ReadFile(filepath.Join(filepath.Dir(f.Path()), name)); string(data) != "earlier" {
			t.Errorf("the file moved aside before, %s, was written over", name)
		}
	}
}

func TestFileReplaceIgnoresTheState(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h := &heldFile{held: true}
	f, _ := newTestFile(t, FileOptions{}, clock, h)
	writeTestFile(t, f, "good")
	_ = f.Read(func([]byte) error { return nil })
	if f.Unread() == nil {
		t.Fatal("the file is settled before the test")
	}
	if err := f.Replace(func(string) error { return nil }); err != nil {
		t.Fatalf("Replace = %v", err)
	}
	if f.Unread() != nil {
		t.Error("Replace did not settle the file")
	}

	h2 := &heldFile{held: true}
	f2, _ := newTestFile(t, FileOptions{}, clock, h2)
	writeTestFile(t, f2, "good")
	_ = f2.Read(func([]byte) error { return nil })
	wantErr := errors.New("disk full")
	if err := f2.Replace(func(string) error { return wantErr }); !errors.Is(err, wantErr) {
		t.Errorf("Replace with a failed write = %v", err)
	}
	if f2.Unread() == nil {
		t.Error("a failed Replace settled the file")
	}
}

func TestFileErrorsNameNoFolder(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h := &heldFile{held: true}
	f, _ := newTestFile(t, FileOptions{}, clock, h)
	writeTestFile(t, f, "good")
	h.held = true
	err := f.Read(func([]byte) error { return nil })
	if err == nil {
		t.Fatal("a held file was read")
	}
	dir := filepath.Dir(f.Path())
	for _, text := range []string{err.Error(), f.Unread().Error()} {
		if strings.Contains(text, dir) || strings.Contains(text, filepath.Dir(dir)) {
			t.Errorf("the error names the folder: %q", text)
		}
		if !strings.Contains(text, "prep.json") {
			t.Errorf("the error does not name the file: %q", text)
		}
	}
	if f.Name() != "state"+string(filepath.Separator)+"prep.json" {
		t.Errorf("Name = %q", f.Name())
	}

	// A damaged file names where it went, and not the folder.
	clock.now = clock.now.Add(2 * time.Second)
	h.held = false
	writeTestFile(t, f, "bad")
	err = f.Read(func([]byte) error { return errors.New("bad") })
	if strings.Contains(err.Error(), dir) {
		t.Errorf("the damaged error names the folder: %q", err.Error())
	}
	var de *DamagedError
	if !errors.As(err, &de) {
		t.Errorf("Read = %T, want *DamagedError", err)
	}
}

// TestAFailedSaveNamesTheFileWithoutItsPath checks the error of a failed write
// of Save and Replace. The text names the file in the home folder, and it holds
// neither the full path nor the folder. errors.Is still finds the cause.
func TestAFailedSaveNamesTheFileWithoutItsPath(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	h := &heldFile{}
	f, _ := newTestFile(t, FileOptions{}, clock, h)
	writeTestFile(t, f, "good")
	var got string
	if err := f.Read(decodeInto(&got)); err != nil {
		t.Fatalf("Read = %v", err)
	}
	cause := errors.New("access is denied")
	write := func(path string) error {
		return fmt.Errorf("replace %s: %w", path, &fs.PathError{Op: "rename", Path: path, Err: cause})
	}
	for _, tt := range []struct {
		name string
		call func(func(string) error) error
	}{
		{"Save", f.Save},
		{"Replace", f.Replace},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(write)
			if err == nil {
				t.Fatal("the failed write gave no error")
			}
			text := err.Error()
			if !strings.Contains(text, f.Name()) {
				t.Errorf("the error does not name the file: %q", text)
			}
			if strings.Contains(text, f.Path()) || strings.Contains(text, filepath.Dir(f.Path())) {
				t.Errorf("the error holds the path: %q", text)
			}
			if !errors.Is(err, cause) {
				t.Errorf("errors.Is does not find the cause: %v", err)
			}
		})
	}
}
