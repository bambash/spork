//go:build windows

package hub

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// A side file that another program holds stops the download with hub_failed
// and keeps the part file. Retry goes on from the same byte once the file
// reads.
func TestAnUnreadSideFileStopsTheDownloadAndRetryGoesOn(t *testing.T) {
	const name = "heron-7b-Q4_K_M.gguf"
	content := bytes.Repeat([]byte("heron weights "), 4096)
	half := len(content) / 2
	srv := newDownloadServer(t, []repoFile{lfsFile(name, content)})
	srv.mu.Lock()
	srv.stall[name] = half
	srv.mu.Unlock()
	root, stateFile := t.TempDir(), filepath.Join(t.TempDir(), "downloads.json")

	first := newTestDownloads(t, srv, fixedDir(root), stateFile, nil)
	job := mustAdd(t, first, "gguf:"+name)
	stop := startRun(t, first)
	dest := filepath.Join(job.Folder, name)
	waitSize(t, dest+".part", int64(half))
	stop() // the daemon stops

	side := dest + ".part.json"
	wantSide, err := os.ReadFile(side)
	if err != nil {
		t.Fatalf("read the side file: %v", err)
	}
	wantPart, err := os.ReadFile(dest + ".part")
	if err != nil {
		t.Fatal(err)
	}

	// Share mode 0: no other handle may read, write or delete the side file.
	name16, err := syscall.UTF16PtrFromString(side)
	if err != nil {
		t.Fatal(err)
	}
	holder, err := syscall.CreateFile(name16, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("hold the side file: %v", err)
	}
	// The holder is closed once: by the test when the file must read, or by
	// the cleanup when the test ends first. A second close could hit another
	// handle that Windows reused.
	var closeOnce sync.Once
	var closeErr error
	closeHolder := func() error {
		closeOnce.Do(func() { closeErr = syscall.CloseHandle(holder) })
		return closeErr
	}
	t.Cleanup(func() { _ = closeHolder() })

	second := newTestDownloads(t, srv, fixedDir(root), stateFile, nil)
	startRun(t, second)
	got := waitJob(t, second, job.ID, apitypes.HubDownloadFailed)
	if got.Failure == nil || got.Failure.Code != apitypes.HubFailureHubFailed || got.Failure.Message != msgResumeUnknown {
		t.Errorf("failure = %+v, want %s with the text of an unread side file", got.Failure, apitypes.HubFailureHubFailed)
	}
	if n := len(srv.rangesOf(name)); n != 1 {
		t.Errorf("the server got %d requests for the file, want 1", n)
	}
	if b, err := os.ReadFile(dest + ".part"); err != nil || !bytes.Equal(b, wantPart) {
		t.Errorf("the part file changed (%v): %d bytes, want the %d bytes of before", err, len(b), len(wantPart))
	}

	// The holder lets go, and Retry goes on from the same byte.
	if err := closeHolder(); err != nil {
		t.Fatalf("close the holder: %v", err)
	}
	if b, err := os.ReadFile(side); err != nil || !bytes.Equal(b, wantSide) {
		t.Errorf("the side file changed (%v)", err)
	}
	if _, err := second.Retry(context.Background(), job.ID); err != nil {
		t.Fatal(err)
	}
	waitJob(t, second, job.ID, apitypes.HubDownloadDone)
	if b, err := os.ReadFile(dest); err != nil || !bytes.Equal(b, content) {
		t.Errorf("the file has %d bytes (%v), want the %d bytes of the server", len(b), err, len(content))
	}
	ranges := srv.rangesOf(name)
	if len(ranges) != 2 || ranges[1] != fmt.Sprintf("bytes=%d-", half) {
		t.Errorf("Range headers = %q, want none and then bytes=%d-", ranges, half)
	}
}
