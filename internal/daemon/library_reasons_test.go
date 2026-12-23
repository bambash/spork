package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"
	"time"
)

// TestStillWrittenFailsOpen checks that the rule holds a model only when the
// writer question gives "yes" twice. An error, or a "no" at either ask, lists
// the model.
func TestStillWrittenFailsOpen(t *testing.T) {
	type answer struct {
		held bool
		err  error
	}
	errNo := errors.New("no answer")
	tests := []struct {
		name    string
		answers []answer
		want    bool
	}{
		{"error at the first ask", []answer{{false, errNo}}, false},
		{"yes, then an error", []answer{{true, nil}, {false, errNo}}, false},
		{"no at the first ask", []answer{{false, nil}}, false},
		{"yes, then no", []answer{{true, nil}, {false, nil}}, false},
		{"yes twice", []answer{{true, nil}, {true, nil}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newModelLibrary(nil, slog.New(slog.DiscardHandler))
			n := 0
			l.held = func(string) (bool, error) {
				a := tt.answers[min(n, len(tt.answers)-1)]
				n++
				return a.held, a.err
			}
			wait := maxWriterWait
			if got := l.stillWritten(context.Background(), "model.basalt", &wait); got != tt.want {
				t.Errorf("stillWritten = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestFreshIsQuietTime checks the window of the fallback rule: a file with a
// problem is "still being written" for quietTime after its time, and for the
// same time before it.
func TestFreshIsQuietTime(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	l := newModelLibrary(nil, slog.New(slog.DiscardHandler))
	l.now = func() time.Time { return now }
	tests := []struct {
		age  time.Duration
		want bool
	}{
		{10 * time.Second, true},
		{29 * time.Second, true},
		{31 * time.Second, false},
		{-10 * time.Second, true},
		{-40 * time.Second, false},
	}
	for _, tt := range tests {
		if got := l.fresh(now.Add(-tt.age)); got != tt.want {
			t.Errorf("fresh at an age of %v = %v, want %v", tt.age, got, tt.want)
		}
	}
}

// TestStillWrittenWaitIsCapped checks that a "yes" is not rechecked once the
// wait of the scan is used up: the first answer stands, with one ask.
func TestStillWrittenWaitIsCapped(t *testing.T) {
	l := newModelLibrary(nil, slog.New(slog.DiscardHandler))
	calls := 0
	l.held = func(string) (bool, error) { calls++; return true, nil }
	wait := time.Duration(0)
	if !l.stillWritten(context.Background(), "model.basalt", &wait) {
		t.Error("stillWritten with no wait left = false, want the first answer true")
	}
	if calls != 1 {
		t.Errorf("held was asked %d times with no wait left, want 1", calls)
	}
}

// TestStillWrittenStopsWithTheContext checks that the recheck does not run
// after the context is done: the first answer stands, with one ask.
func TestStillWrittenStopsWithTheContext(t *testing.T) {
	l := newModelLibrary(nil, slog.New(slog.DiscardHandler))
	calls := 0
	l.held = func(string) (bool, error) { calls++; return true, nil }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	wait := maxWriterWait
	if !l.stillWritten(ctx, "model.basalt", &wait) {
		t.Error("stillWritten with a done context = false, want the first answer true")
	}
	if calls != 1 {
		t.Errorf("held was asked %d times with a done context, want 1", calls)
	}
}

// TestScanCapsTheRechecksOfHeldFiles checks that one scan asks at most
// maxWriterWait/writerRecheck rechecks in all, however many files a program
// holds. A folder with no held file costs one ask per file and no recheck.
func TestScanCapsTheRechecksOfHeldFiles(t *testing.T) {
	const files = 40
	root := t.TempDir()
	for i := range files {
		writeTestPack(t, filepath.Join(root, fmt.Sprintf("tern-%02d.basalt", i)), testMeta("Tern", "tern", 4096))
	}
	l := newModelLibrary([]string{root}, testLogger(&syncBuffer{}))
	calls := 0
	l.held = func(string) (bool, error) { calls++; return true, nil }
	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("held files listed: %d, want 0", len(got))
	}
	if limit := files + int(maxWriterWait/writerRecheck); calls > limit {
		t.Errorf("held was asked %d times for %d held files, want at most %d", calls, files, limit)
	}

	calls = 0
	l.held = func(string) (bool, error) { calls++; return false, nil }
	l.files = make(map[string]record)
	if _, err := l.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != files {
		t.Errorf("held was asked %d times for %d files at rest, want one each", calls, files)
	}
}
