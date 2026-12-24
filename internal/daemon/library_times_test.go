package daemon

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/models/basaltpack"
)

// scanLines returns the lines of the log that tell the times of a scan.
func scanLines(buf *syncBuffer) []string {
	var out []string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "the model folders were scanned") {
			out = append(out, line)
		}
	}
	return out
}

func TestScanLogsWhereTheTimeWent(t *testing.T) {
	root := t.TempDir()
	writeTestPack(t, filepath.Join(root, "tern.basalt"), testMeta("Tern 9B", "tern", 4096))
	buf := &syncBuffer{}
	l := newModelLibrary([]string{root}, testLogger(buf))
	// The clock moves only when the reader runs, so every time is exact.
	clock := time.Now().Add(time.Hour)
	l.now = func() time.Time { return clock }
	l.readPack = func(ctx context.Context, p string) (*basaltpack.Info, error) {
		clock = clock.Add(3 * time.Second)
		return basaltpack.Read(ctx, p)
	}

	got, err := l.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("List = %+v, want one model", got)
	}
	lines := scanLines(buf)
	if len(lines) != 1 {
		t.Fatalf("scan lines = %d, want 1:\n%s", len(lines), buf.String())
	}
	line := lines[0]
	for _, want := range []string{
		"level=INFO",
		"complete=true",
		"read=3s",
		"reads=1",
		"models=1",
		"slowest_format=" + string(got[0].Ref.Format),
		"slowest_model=" + got[0].Ref.ID,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("scan line lacks %q:\n%s", want, line)
		}
	}
	if strings.Contains(line, root) {
		t.Errorf("scan line holds the model folder:\n%s", line)
	}
}

func TestAScanThatEndedEarlyIsLogged(t *testing.T) {
	root := t.TempDir()
	writeTestPack(t, filepath.Join(root, "tern.basalt"), testMeta("Tern 9B", "tern", 4096))
	buf := &syncBuffer{}
	l := newModelLibrary([]string{root}, testLogger(buf))
	clock := time.Now().Add(time.Hour)
	l.now = func() time.Time { return clock }
	// The library closes during the read, so the scan ends with no list. A client
	// that leaves does not end a scan (D1678-2), so the library is the one that does.
	l.readPack = func(ctx context.Context, _ string) (*basaltpack.Info, error) {
		clock = clock.Add(3 * time.Second)
		l.end()
		return nil, ctx.Err()
	}

	if _, err := l.List(context.Background()); err == nil {
		t.Fatal("List after the library closed = no error, want one")
	}
	lines := scanLines(buf)
	if len(lines) != 1 {
		t.Fatalf("scan lines = %d, want 1:\n%s", len(lines), buf.String())
	}
	if !strings.Contains(lines[0], "complete=false") {
		t.Errorf("scan line lacks complete=false:\n%s", lines[0])
	}
}

func TestAFastScanIsLoggedAtDebug(t *testing.T) {
	root := t.TempDir()
	writeTestPack(t, filepath.Join(root, "tern.basalt"), testMeta("Tern 9B", "tern", 4096))
	buf := &syncBuffer{}
	l := newModelLibrary([]string{root}, testLogger(buf))
	// The clock does not move, so the scan takes no time at all.
	clock := time.Now().Add(time.Hour)
	l.now = func() time.Time { return clock }

	if _, err := l.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	lines := scanLines(buf)
	if len(lines) != 1 {
		t.Fatalf("scan lines = %d, want 1:\n%s", len(lines), buf.String())
	}
	if !strings.Contains(lines[0], "level=DEBUG") {
		t.Errorf("a fast scan is not logged at debug level:\n%s", lines[0])
	}
}
