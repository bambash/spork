//go:build windows

package usage_test

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestClearKeepsADayThatAProgramHolds proves on Windows that a clear does not
// remove a day file that another program holds without delete sharing. The clear
// answers an error, and the file is the same after the holder lets go.
func TestClearKeepsADayThatAProgramHolds(t *testing.T) {
	dir := t.TempDir()
	c := &clock{now: base}
	first := newRecorder(t, dir, true, 0, c)
	first.Add(oneRequest(base, "tern-9b"))
	if err := first.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "usage-2031-03-04.jsonl")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	name, err := syscall.UTF16PtrFromString(file)
	if err != nil {
		t.Fatal(err)
	}
	holder, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("hold the file: %v", err)
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			if err := syscall.CloseHandle(holder); err != nil {
				t.Error(err)
			}
		})
	}
	t.Cleanup(release)

	rec := newRecorder(t, dir, true, 0, c)
	if err := rec.Clear(); err == nil {
		t.Error("Clear of a day that a program holds returned nil, want an error")
	}
	release()
	if got, _ := os.ReadFile(file); !bytes.Equal(got, before) {
		t.Error("the day file changed while another program held it")
	}
}

// TestAHeldDayFileIsKept proves on Windows that a day file which another program
// holds without sharing is kept, and that the requests of the run join it when
// the program lets go. The handle has no sharing, so the system refuses the read
// and the write, as it does for a program that holds the file.
func TestAHeldDayFileIsKept(t *testing.T) {
	dir := t.TempDir()
	c := &clock{now: base}
	first := newRecorder(t, dir, true, 0, c)
	first.Add(oneRequest(base, "tern-9b"))
	if err := first.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "usage-2031-03-04.jsonl")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	name, err := syscall.UTF16PtrFromString(file)
	if err != nil {
		t.Fatal(err)
	}
	holder, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("hold the file: %v", err)
	}
	second := newRecorderReading(t, dir, c, nil)
	second.Add(oneRequest(base.Add(time.Minute), "tern-9b"))
	c.now = c.now.Add(2 * time.Second)
	if err := second.Close(t.Context()); err != nil {
		t.Fatalf("Close while the file is held: %v", err)
	}
	if err := syscall.CloseHandle(holder); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); !bytes.Equal(got, before) {
		t.Error("the day file changed while another program held it")
	}

	c.now = c.now.Add(2 * time.Second)
	if err := second.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := requestsOf(t, newRecorder(t, dir, true, 0, c), "tern-9b"); got != 2 {
		t.Errorf("the file holds %d requests after the hold, want 2", got)
	}
}
