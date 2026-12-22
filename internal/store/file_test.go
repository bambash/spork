package store

import (
	"errors"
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
