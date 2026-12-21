package prep

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bambash/spork/internal/fetch"
)

// errHeld stands for a file that a scanner or the indexer holds for a moment.
var errHeld = errors.New("the file is held")

// testPins returns the pins of the test converter.
func testPins() map[string]ConverterPin {
	return map[string]ConverterPin{"0.10.0": testPin()}
}

// client returns a fetch client that trusts the fake repository.
func (r *fakeRepo) client() *fetch.Client {
	return fetch.New(fetch.Options{
		HTTPClient: r.srv.Client(),
		Sleep:      func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
}

// convertersWith returns PinnedConverters for the fake repository, with the options
// that the test sets. The repository and the download are filled in.
func (r *fakeRepo) convertersWith(t *testing.T, opts PinnedOptions) *PinnedConverters {
	t.Helper()
	opts.BaseURL = r.srv.URL
	if opts.Download == nil {
		opts.Download = r.client().Download
	}
	if opts.Pins == nil {
		opts.Pins = testPins()
	}
	pc, err := NewPinnedConverters(opts)
	if err != nil {
		t.Fatalf("NewPinnedConverters: %v", err)
	}
	return pc
}

// dirtyVersion makes the version folder not ready: it adds a file that the pin does
// not name.
func dirtyVersion(t *testing.T, dir string) {
	t.Helper()
	extra := filepath.Join(dir, "0.10.0", "tools", "convert", "json.py")
	if err := os.WriteFile(extra, []byte("raise SystemExit(1)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureRetriesARemovalThatFailsTwice(t *testing.T) {
	dir := t.TempDir()
	repo := newFakeRepo(t)
	var removes, sleeps int
	pc := repo.convertersWith(t, PinnedOptions{
		Dir:   dir,
		Sleep: func(time.Duration) { sleeps++ },
		Remove: func(p string) error {
			removes++
			if removes <= 2 {
				return errHeld
			}
			return os.RemoveAll(p)
		},
	})
	if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
		t.Fatalf("first Ensure: %v", err)
	}
	dirtyVersion(t, dir)
	if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
		t.Fatalf("Ensure after a held file: %v", err)
	}
	if removes != 3 || sleeps != 2 {
		t.Errorf("removes = %d, sleeps = %d; want 3 and 2", removes, sleeps)
	}
	if _, err := os.Stat(filepath.Join(dir, "0.10.0", "tools", "convert", "json.py")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the extra file is still there: %v", err)
	}
}

func TestEnsureGivesUpWhenARemovalAlwaysFails(t *testing.T) {
	dir := t.TempDir()
	repo := newFakeRepo(t)
	var removes, sleeps int
	pc := repo.convertersWith(t, PinnedOptions{
		Dir:    dir,
		Sleep:  func(time.Duration) { sleeps++ },
		Remove: func(string) error { removes++; return errHeld },
	})
	if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
		t.Fatalf("first Ensure: %v", err)
	}
	dirtyVersion(t, dir)
	_, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil)
	wantCode(t, err, "converter_download_failed")
	if removes != removeTries || sleeps != removeTries-1 {
		t.Errorf("removes = %d, sleeps = %d; want %d and %d", removes, sleeps, removeTries, removeTries-1)
	}
	// The old folder is left as it was: the extra file is still in it.
	if _, err := os.Stat(filepath.Join(dir, "0.10.0", "tools", "convert", "json.py")); err != nil {
		t.Errorf("the old folder was changed: %v", err)
	}
	noStaging(t, dir)
}

func TestEnsureRetriesARenameThatFailsTwice(t *testing.T) {
	dir := t.TempDir()
	repo := newFakeRepo(t)
	var renames, sleeps int
	pc := repo.convertersWith(t, PinnedOptions{
		Dir:   dir,
		Sleep: func(time.Duration) { sleeps++ },
		Rename: func(oldpath, newpath string) error {
			renames++
			if renames <= 2 {
				return errHeld
			}
			return os.Rename(oldpath, newpath)
		},
	})
	if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if renames != 3 || sleeps != 2 {
		t.Errorf("renames = %d, sleeps = %d; want 3 and 2", renames, sleeps)
	}
	if state := pc.State("0.10.0", defaultEngine); state != "ready" {
		t.Errorf("State after the retried rename = %s, want ready", state)
	}
}

func TestEnsureGivesUpWhenARenameAlwaysFails(t *testing.T) {
	dir := t.TempDir()
	repo := newFakeRepo(t)
	var renames, sleeps int
	pc := repo.convertersWith(t, PinnedOptions{
		Dir:    dir,
		Sleep:  func(time.Duration) { sleeps++ },
		Rename: func(string, string) error { renames++; return errHeld },
	})
	_, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil)
	wantCode(t, err, "converter_download_failed")
	if renames != removeTries || sleeps != removeTries-1 {
		t.Errorf("renames = %d, sleeps = %d; want %d and %d", renames, sleeps, removeTries, removeTries-1)
	}
	noStaging(t, dir)
}

func TestEnsureRefusesALinkAtTheVersionFolderBeforeAnyRequest(t *testing.T) {
	dir := t.TempDir()
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(dir, "0.10.0")); err != nil {
		t.Skipf("the system does not make links here: %v", err)
	}
	repo := newFakeRepo(t)
	pc := repo.convertersWith(t, PinnedOptions{Dir: dir})
	_, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil)
	wantCode(t, err, "converter_download_failed")
	if got := repo.requests.Load(); got != 0 {
		t.Errorf("requests with a link at the version folder = %d, want 0", got)
	}
	noStaging(t, dir)
}

func TestEnsureDoesNotSwapAStagingFolderWithAStrayFile(t *testing.T) {
	dir := t.TempDir()
	repo := newFakeRepo(t)
	client := repo.client()
	download := func(ctx context.Context, req fetch.DownloadRequest) (fetch.DownloadResult, error) {
		res, err := client.Download(ctx, req)
		if err == nil {
			// A file that a download leaves beside the pinned files of the staging folder.
			_ = os.WriteFile(filepath.Join(filepath.Dir(req.Dest), "stray.txt"), []byte("x"), 0o600)
		}
		return res, err
	}
	pc := repo.convertersWith(t, PinnedOptions{Dir: dir, Download: download})
	_, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil)
	wantCode(t, err, "converter_verify_failed")
	if _, statErr := os.Stat(filepath.Join(dir, "0.10.0")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the version folder exists after a staging folder with a stray file: %v", statErr)
	}
	noStaging(t, dir)
}

func TestEnsureStopsWhenTheContextEndsDuringADownload(t *testing.T) {
	dir := t.TempDir()
	started := make(chan struct{}, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	client := fetch.New(fetch.Options{HTTPClient: srv.Client()})
	pc, err := NewPinnedConverters(PinnedOptions{
		Dir: dir, Pins: testPins(), BaseURL: srv.URL, Download: client.Download,
	})
	if err != nil {
		t.Fatalf("NewPinnedConverters: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() {
		_, err := pc.Ensure(ctx, "0.10.0", defaultEngine, nil)
		errc <- err
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the download sent no request")
	}
	cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Ensure did not stop after the cancel")
	}
	noStaging(t, dir)
	if _, statErr := os.Stat(filepath.Join(dir, "0.10.0")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the version folder exists after a cancel: %v", statErr)
	}
}

func TestEnsureLeavesAStagingNamedFileAndLinkAlone(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, stagingPrefix+"file")
	if err := os.WriteFile(file, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, stagingPrefix+"link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Skipf("the system does not make links here: %v", err)
	}
	repo := newFakeRepo(t)
	pc := repo.convertersWith(t, PinnedOptions{Dir: dir})
	if _, err := pc.Ensure(context.Background(), "0.10.0", defaultEngine, nil); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if _, err := os.Lstat(file); err != nil {
		t.Errorf("the staging-named file was removed: %v", err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("the staging-named link was removed: %v", err)
	}
}
