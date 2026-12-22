//go:build windows

package doctor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/store"
)

// TestStoresReadableCheckNamesDayFilesThatAProgramHolds proves on Windows that
// the check finishes when 200 day files are held without sharing. Each held file
// would take its own wait, so the run would end at its time limit with no file
// named. The shared budget ends the waits, and the result names 20 files.
func TestStoresReadableCheckNamesDayFilesThatAProgramHolds(t *testing.T) {
	layout := config.Layout{Home: t.TempDir()}
	if err := layout.Ensure(); err != nil {
		t.Fatal(err)
	}
	const n = 200
	writeDayFiles(t, layout, n)

	day := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range n {
		file := filepath.Join(layout.HistoryDir(), "usage-"+day.AddDate(0, 0, i).Format("2006-01-02")+".jsonl")
		name, err := syscall.UTF16PtrFromString(file)
		if err != nil {
			t.Fatal(err)
		}
		// Share mode 0: no other handle may read or write or delete the file.
		holder, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatalf("hold %s: %v", filepath.Base(file), err)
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
	}

	ctx, cancel := context.WithTimeout(context.Background(), DefaultTimeout)
	defer cancel()
	got := storesReadableWith(layout, os.ReadDir, store.ReadFileContext, 100*time.Millisecond).Run(ctx)
	if ctx.Err() != nil {
		t.Fatalf("the run ended at its time limit: %v", ctx.Err())
	}
	if got.Status != apitypes.DoctorWarn || got.Summary != "Spork cannot read 200 of its files." {
		t.Fatalf("result = %s %q, want a warning for 200 files", got.Status, got.Summary)
	}

	var named int
	var more string
	for _, e := range got.Evidence {
		if strings.Contains(e.Value, layout.Home) {
			t.Errorf("the evidence %s holds the home folder: %q", e.Label, e.Value)
		}
		switch e.Label {
		case "file":
			named++
		case "error":
			if strings.Contains(e.Value, "context deadline") {
				t.Errorf("the cause of a file is the end of the run: %q", e.Value)
			}
		case "more":
			more = e.Value
		}
	}
	if named != maxNamedFiles {
		t.Errorf("named %d files, want %d", named, maxNamedFiles)
	}
	if want := "and 180 more"; more != want {
		t.Errorf("the count line = %q, want %q", more, want)
	}
}
