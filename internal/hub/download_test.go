package hub

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/models"
	"github.com/bambash/spork/internal/store"
)

const (
	dlRepo   = "mapleworks/heron-7b-gguf"
	dlCommit = "0123456789abcdef0123456789abcdef01234567"
)

// repoFile is one file of the test repo: the bytes that the server sends,
// and the SHA-256 that the Hub states for it. An empty stated SHA-256 is a
// small file outside large-file storage. The stated size is the size of the
// bytes.
type repoFile struct {
	path    string
	content []byte
	stated  string
}

// sumOf returns the SHA-256 of b as lower-case hexadecimal text.
func sumOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// lfsFile returns a file in large-file storage whose stated SHA-256 is the
// one of its bytes.
func lfsFile(path string, content []byte) repoFile {
	return repoFile{path: path, content: content, stated: sumOf(content)}
}

// downloadServer is a local Hub with one repo at dlCommit. It answers the
// repo route, and the file routes with ranges through http.ServeContent. It
// keeps the Range header of each request of a file and the Authorization
// header of each file request. Change its maps under mu.
type downloadServer struct {
	*httptest.Server
	mu sync.Mutex
	// files are the bytes that the server sends, by path in the repo.
	files map[string][]byte
	// ranges holds the Range header of each request, by path.
	ranges map[string][]string
	// auth holds the Authorization header of each file request.
	auth []string
	// stall makes the first answer for a path send this many bytes and then
	// wait until the client goes away.
	stall map[string]int
	// redirect sends the requests for a path to another address.
	redirect map[string]string
	// release ends every answer that waits, when the test ends.
	release chan struct{}
	// repoAsks counts the requests for the repo route. Change it under mu.
	repoAsks int
}

func newDownloadServer(t *testing.T, files []repoFile) *downloadServer {
	t.Helper()
	s := &downloadServer{
		files: map[string][]byte{}, ranges: map[string][]string{}, stall: map[string]int{},
		redirect: map[string]string{}, release: make(chan struct{}),
	}
	type lfs struct {
		SHA256 string `json:"sha256"`
		Size   int    `json:"size"`
	}
	type sibling struct {
		Path string `json:"rfilename"`
		Size int    `json:"size"`
		LFS  *lfs   `json:"lfs,omitempty"`
	}
	var siblings []sibling
	for _, f := range files {
		s.files[f.path] = f.content
		entry := sibling{Path: f.path, Size: len(f.content)}
		if f.stated != "" {
			entry.LFS = &lfs{SHA256: f.stated, Size: len(f.content)}
		}
		siblings = append(siblings, entry)
	}
	answer, err := json.Marshal(map[string]any{"id": dlRepo, "sha": dlCommit, "siblings": siblings})
	if err != nil {
		t.Fatal(err)
	}
	prefix := "/" + dlRepo + "/resolve/" + dlCommit + "/"
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/models/"+dlRepo+"/revision/main" {
			s.mu.Lock()
			s.repoAsks++
			s.mu.Unlock()
			_, _ = w.Write(answer)
			return
		}
		rel, ok := strings.CutPrefix(r.URL.Path, prefix)
		s.mu.Lock()
		content, known := s.files[rel]
		s.ranges[rel] = append(s.ranges[rel], r.Header.Get("Range"))
		s.auth = append(s.auth, r.Header.Get("Authorization"))
		stall, target := s.stall[rel], s.redirect[rel]
		first := len(s.ranges[rel]) == 1
		s.mu.Unlock()
		switch {
		case !ok || !known:
			http.NotFound(w, r)
		case target != "":
			http.Redirect(w, r, target, http.StatusFound)
		case stall > 0 && first:
			// The first answer sends a part of the file and then waits, as a
			// connection that a stop of the daemon cuts.
			w.Header().Set("ETag", `"`+sumOf(content)[:16]+`"`)
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(content[:stall])
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-s.release:
			}
		default:
			w.Header().Set("ETag", `"`+sumOf(content)[:16]+`"`)
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
		}
	}))
	// Cleanups run last first: the waiting answers end before Close waits
	// for them.
	t.Cleanup(s.Close)
	t.Cleanup(func() { close(s.release) })
	return s
}

// repoRequests returns how many requests of the repo route the server got.
func (s *downloadServer) repoRequests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.repoAsks
}

// rangesOf returns the Range headers of the requests of a file.
func (s *downloadServer) rangesOf(path string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.ranges[path])
}

// plenty is a free-space reader that always finds a terabyte.
func plenty(string) (uint64, error) { return 1 << 40, nil }

// fixedDir returns a models folder function that always gives dir.
func fixedDir(dir string) func() string { return func() string { return dir } }

// newTestDownloads returns a download manager of srv with the models folder
// of modelsDir and the list in stateFile. The token of the Hub is
// testToken. fetch does not sleep between tries.
func newTestDownloads(t *testing.T, srv *downloadServer, modelsDir func() string, stateFile string, pub events.Publisher) *Downloads {
	t.Helper()
	return newTestDownloadsWith(t, srv, modelsDir, stateFile, pub, nil)
}

// newTestDownloadsWith is newTestDownloads with change applied to the options
// before the manager is made. A nil change keeps them.
func newTestDownloadsWith(t *testing.T, srv *downloadServer, modelsDir func() string, stateFile string, pub events.Publisher, change func(*DownloadOptions)) *Downloads {
	t.Helper()
	f := fetch.New(fetch.Options{
		HTTPClient: srv.Client(),
		UserAgent:  testUserAgent,
		Sleep:      func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
		FreeSpace:  plenty,
	})
	c, err := New(Options{Fetch: f, BaseURL: srv.URL, Token: func() string { return testToken }})
	if err != nil {
		t.Fatal(err)
	}
	opts := DownloadOptions{
		Client: c, StateFile: stateFile, ModelsDir: modelsDir, Events: pub, FreeSpace: plenty,
	}
	if change != nil {
		change(&opts)
	}
	d, err := NewDownloads(opts)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// startRun runs d until the test ends or stop is called. stop waits until
// Run has returned.
func startRun(t *testing.T, d *Downloads) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.Run(ctx)
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
	t.Cleanup(stop)
	return stop
}

// mustAdd adds a download of the choice of dlRepo at main.
func mustAdd(t *testing.T, d *Downloads, choice string) apitypes.HubDownload {
	t.Helper()
	job, err := d.Add(context.Background(), apitypes.HubDownloadRequest{Repo: dlRepo, Choice: choice})
	if err != nil {
		t.Fatalf("Add(%s): %v", choice, err)
	}
	return job
}

// jobOf returns the download with the ID from the list.
func jobOf(t *testing.T, d *Downloads, id string) apitypes.HubDownload {
	t.Helper()
	list, err := d.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range list.Downloads {
		if job.ID == id {
			return job
		}
	}
	t.Fatalf("the list has no download %s", id)
	return apitypes.HubDownload{}
}

// waitJob waits until the download with the ID is in the state.
func waitJob(t *testing.T, d *Downloads, id string, state apitypes.HubDownloadState) apitypes.HubDownload {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		job := jobOf(t, d, id)
		if job.State == state {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("download %s is %s, want %s: %+v", id, job.State, state, job)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitSize waits until the file at path has at least size bytes.
func waitSize(t *testing.T, path string, size int64) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if info, err := os.Stat(path); err == nil && info.Size() >= size {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not reach %d bytes", path, size)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// codeOf returns the code of a coded error, or "".
func codeOf(err error) string {
	var coded *Error
	if errors.As(err, &coded) {
		return coded.Code
	}
	return ""
}

func TestDownloadInterruptedByADaemonRestartResumesFromTheSameByte(t *testing.T) {
	content := bytes.Repeat([]byte("heron weights "), 4096)
	half := len(content) / 2
	srv := newDownloadServer(t, []repoFile{lfsFile("heron-7b-Q4_K_M.gguf", content)})
	srv.mu.Lock()
	srv.stall["heron-7b-Q4_K_M.gguf"] = half
	srv.mu.Unlock()
	root, stateFile := t.TempDir(), filepath.Join(t.TempDir(), "downloads.json")

	first := newTestDownloads(t, srv, fixedDir(root), stateFile, nil)
	job := mustAdd(t, first, "gguf:heron-7b-Q4_K_M.gguf")
	stop := startRun(t, first)
	dest := filepath.Join(job.Folder, "heron-7b-Q4_K_M.gguf")
	waitSize(t, dest+".part", int64(half))
	stop() // the daemon stops

	second := newTestDownloads(t, srv, fixedDir(root), stateFile, nil)
	if got := jobOf(t, second, job.ID); got.State != apitypes.HubDownloadQueued {
		t.Fatalf("after the restart the download is %s, want queued", got.State)
	}
	startRun(t, second)
	got := waitJob(t, second, job.ID, apitypes.HubDownloadDone)

	if ranges := srv.rangesOf("heron-7b-Q4_K_M.gguf"); len(ranges) != 2 || ranges[0] != "" || ranges[1] != fmt.Sprintf("bytes=%d-", half) {
		t.Errorf("Range headers = %q, want none and then bytes=%d-", ranges, half)
	}
	if b, err := os.ReadFile(dest); err != nil || !bytes.Equal(b, content) {
		t.Errorf("the file has %d bytes (%v), want the %d bytes of the server", len(b), err, len(content))
	}
	if got.DoneBytes != int64(len(content)) || got.Files[0].State != apitypes.HubDownloadFileDone {
		t.Errorf("download = %+v, want every byte done", got)
	}
}

// An unread side file answers hub_failed with its own text, and no other
// code. The end-to-end run is in download_windows_test.go, because a file
// that cannot be read needs a holder that other systems do not offer here.
func TestFailureOfAnUnreadSideFileIsHubFailed(t *testing.T) {
	got := failureOf(fmt.Errorf("download the file: %w", fetch.ErrResumeUnknown))
	if got.Code != apitypes.HubFailureHubFailed || got.Message != msgResumeUnknown {
		t.Errorf("failure = %+v, want %s with the text of an unread side file", got, apitypes.HubFailureHubFailed)
	}
}

func TestDownloadHashMismatchFailsTheFileAndKeepsTheOthers(t *testing.T) {
	config := []byte(`{"model_type":"heron"}`)
	shard := bytes.Repeat([]byte("a"), 3000)
	want := bytes.Repeat([]byte("c"), 3000)
	files := []repoFile{
		{path: "config.json", content: config},
		lfsFile("model-00001-of-00002.safetensors", shard),
		// The server sends other bytes than the Hub states.
		{path: "model-00002-of-00002.safetensors", content: bytes.Repeat([]byte("b"), 3000), stated: sumOf(want)},
		{path: "tokenizer.json", content: []byte(`{}`)},
	}
	srv := newDownloadServer(t, files)
	bus := events.NewHub()
	t.Cleanup(bus.Close)
	finished := bus.Subscribe([]string{apitypes.TopicHubDownloadFinished}, 4)
	d := newTestDownloads(t, srv, fixedDir(t.TempDir()), filepath.Join(t.TempDir(), "downloads.json"), bus)
	job := mustAdd(t, d, "checkpoint")
	startRun(t, d)
	got := waitJob(t, d, job.ID, apitypes.HubDownloadFailed)

	if got.Failure == nil || got.Failure.Code != apitypes.HubFailureHashMismatch {
		t.Errorf("failure = %+v, want %s", got.Failure, apitypes.HubFailureHashMismatch)
	}
	wantStates := []apitypes.HubDownloadFileState{
		apitypes.HubDownloadFileDone, apitypes.HubDownloadFileDone, apitypes.HubDownloadFileFailed, apitypes.HubDownloadFileDone,
	}
	for i, f := range got.Files {
		if f.State != wantStates[i] {
			t.Errorf("%s is %s, want %s", f.Path, f.State, wantStates[i])
		}
	}
	for _, f := range []repoFile{files[0], files[1], files[3]} {
		if b, err := os.ReadFile(filepath.Join(got.Folder, f.path)); err != nil || !bytes.Equal(b, f.content) {
			t.Errorf("%s: %v, want the bytes of the server", f.path, err)
		}
	}
	bad := filepath.Join(got.Folder, "model-00002-of-00002.safetensors")
	for _, path := range []string{bad, bad + ".part"} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is there after a failed check: %v", path, err)
		}
	}
	var rec sourceRecord
	if err := store.ReadJSON(filepath.Join(got.Folder, recordName), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Job != job.ID || rec.Complete || rec.Files[0].Check != apitypes.HubCheckSize || rec.Files[1].Check != apitypes.HubCheckSHA256 {
		t.Errorf("source record = %+v, want the download, not complete, config.json checked by size and a shard by SHA-256", rec)
	}

	// Retry gets only the file that failed, once the server sends the bytes
	// that the Hub states.
	srv.mu.Lock()
	srv.files["model-00002-of-00002.safetensors"] = want
	srv.mu.Unlock()
	if _, err := d.Retry(context.Background(), job.ID); err != nil {
		t.Fatal(err)
	}
	waitJob(t, d, job.ID, apitypes.HubDownloadDone)
	if n := len(srv.rangesOf("model-00001-of-00002.safetensors")); n != 1 {
		t.Errorf("the good shard was asked for %d times, want 1", n)
	}
	if n := len(srv.rangesOf("model-00002-of-00002.safetensors")); n != 2 {
		t.Errorf("the failed shard was asked for %d times, want 2", n)
	}
	select {
	case ev := <-finished.Events():
		if done, ok := ev.Data.(apitypes.HubDownload); !ok || done.ID != job.ID || done.State != apitypes.HubDownloadDone {
			t.Errorf("finished event = %+v, want the download done", ev.Data)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no event says that the download finished")
	}
}

func TestDownloadIntoAFolderSporkDoesNotOwnIsRefused(t *testing.T) {
	content := bytes.Repeat([]byte("q"), 2048)
	files := []repoFile{lfsFile("heron-7b-Q4_K_M.gguf", content)}
	const choice = "gguf:heron-7b-Q4_K_M.gguf"
	const folder = "mapleworks--heron-7b-gguf--Q4_K_M"
	stateFile := func(t *testing.T) string { return filepath.Join(t.TempDir(), "downloads.json") }

	t.Run("no models folder", func(t *testing.T) {
		srv := newDownloadServer(t, files)
		d := newTestDownloads(t, srv, fixedDir(""), stateFile(t), nil)
		_, err := d.Add(context.Background(), apitypes.HubDownloadRequest{Repo: dlRepo, Choice: choice})
		if codeOf(err) != apitypes.CodeHubNoModelsFolder {
			t.Errorf("Add: %v, want the code %s", err, apitypes.CodeHubNoModelsFolder)
		}
	})

	t.Run("a folder that exists", func(t *testing.T) {
		srv := newDownloadServer(t, files)
		root := t.TempDir()
		mine := filepath.Join(root, folder, "notes.txt")
		if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mine, []byte("mine"), 0o644); err != nil {
			t.Fatal(err)
		}
		d := newTestDownloads(t, srv, fixedDir(root), stateFile(t), nil)
		_, err := d.Add(context.Background(), apitypes.HubDownloadRequest{Repo: dlRepo, Choice: choice})
		if codeOf(err) != apitypes.CodeHubFolderRefused {
			t.Errorf("Add: %v, want the code %s", err, apitypes.CodeHubFolderRefused)
		}
		if entries, _ := os.ReadDir(filepath.Join(root, folder)); len(entries) != 1 || entries[0].Name() != "notes.txt" {
			t.Errorf("the folder of the user holds %v, want only notes.txt", entries)
		}
		if list, _ := d.List(context.Background()); len(list.Downloads) != 0 {
			t.Errorf("the list holds %d downloads, want none", len(list.Downloads))
		}
	})

	t.Run("a folder whose record names another download", func(t *testing.T) {
		srv := newDownloadServer(t, files)
		d := newTestDownloads(t, srv, fixedDir(t.TempDir()), stateFile(t), nil)
		job := mustAdd(t, d, choice)
		if err := os.WriteFile(filepath.Join(job.Folder, recordName), []byte(`{"job":"d-00000000"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		startRun(t, d)
		got := waitJob(t, d, job.ID, apitypes.HubDownloadFailed)
		if got.Failure == nil || got.Failure.Code != apitypes.HubFailureFolderRefused {
			t.Errorf("failure = %+v, want %s", got.Failure, apitypes.HubFailureFolderRefused)
		}
		if n := len(srv.rangesOf("heron-7b-Q4_K_M.gguf")); n != 0 {
			t.Errorf("the server got %d requests for the file, want none", n)
		}
	})

	t.Run("a models folder that changed", func(t *testing.T) {
		srv := newDownloadServer(t, files)
		var mu sync.Mutex
		root := t.TempDir()
		dir := func() string {
			mu.Lock()
			defer mu.Unlock()
			return root
		}
		d := newTestDownloads(t, srv, dir, stateFile(t), nil)
		job := mustAdd(t, d, choice)
		mu.Lock()
		root = t.TempDir()
		mu.Unlock()
		startRun(t, d)
		got := waitJob(t, d, job.ID, apitypes.HubDownloadFailed)
		if got.Failure == nil || got.Failure.Code != apitypes.HubFailureFolderRefused {
			t.Errorf("failure = %+v, want %s", got.Failure, apitypes.HubFailureFolderRefused)
		}
		if n := len(srv.rangesOf("heron-7b-Q4_K_M.gguf")); n != 0 {
			t.Errorf("the server got %d requests for the file, want none", n)
		}
	})

	t.Run("a link on the way", func(t *testing.T) {
		srv := newDownloadServer(t, []repoFile{lfsFile("Q8_0/heron-7b-Q8_0.gguf", content)})
		d := newTestDownloads(t, srv, fixedDir(t.TempDir()), stateFile(t), nil)
		job := mustAdd(t, d, "gguf:Q8_0/heron-7b-Q8_0.gguf")
		elsewhere := t.TempDir()
		if err := os.Symlink(elsewhere, filepath.Join(job.Folder, "Q8_0")); err != nil {
			t.Skipf("this system makes no link for a test: %v", err)
		}
		startRun(t, d)
		got := waitJob(t, d, job.ID, apitypes.HubDownloadFailed)
		if got.Failure == nil || got.Failure.Code != apitypes.HubFailureFolderRefused {
			t.Errorf("failure = %+v, want %s", got.Failure, apitypes.HubFailureFolderRefused)
		}
		if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
			t.Errorf("the target of the link holds %v, want nothing", entries)
		}
	})
}

func TestDownloadSendsTheTokenToTheHubOnly(t *testing.T) {
	content := bytes.Repeat([]byte("t"), 4096)
	var mu sync.Mutex
	var storageAuth []string
	storage := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		storageAuth = append(storageAuth, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("ETag", `"blob"`)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
	}))
	t.Cleanup(storage.Close)
	srv := newDownloadServer(t, []repoFile{lfsFile("heron-7b-Q4_K_M.gguf", content)})
	srv.mu.Lock()
	srv.redirect["heron-7b-Q4_K_M.gguf"] = storage.URL + "/blobs/heron"
	srv.mu.Unlock()
	stateFile := filepath.Join(t.TempDir(), "downloads.json")
	d := newTestDownloads(t, srv, fixedDir(t.TempDir()), stateFile, nil)
	job := mustAdd(t, d, "gguf:heron-7b-Q4_K_M.gguf")
	startRun(t, d)
	got := waitJob(t, d, job.ID, apitypes.HubDownloadDone)

	srv.mu.Lock()
	hubAuth := slices.Clone(srv.auth)
	srv.mu.Unlock()
	if len(hubAuth) != 1 || hubAuth[0] != "Bearer "+testToken {
		t.Errorf("the Hub got the Authorization headers %d times, want the token once", len(hubAuth))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(storageAuth) != 1 || storageAuth[0] != "" {
		t.Errorf("the storage host got %d requests, want one without Authorization", len(storageAuth))
	}
	for _, path := range []string{stateFile, filepath.Join(got.Folder, recordName)} {
		if b, err := os.ReadFile(path); err != nil || bytes.Contains(b, []byte(testToken)) {
			t.Errorf("%s holds the token, or cannot be read: %v", path, err)
		}
	}
	if b, _ := json.Marshal(got); bytes.Contains(b, []byte(testToken)) {
		t.Error("the download holds the token")
	}
}

func TestDownloadRunsOneJobAtATimeAndPauses(t *testing.T) {
	small := bytes.Repeat([]byte("s"), 4096)
	large := bytes.Repeat([]byte("l"), 8192)
	srv := newDownloadServer(t, []repoFile{lfsFile("heron-7b-Q4_K_M.gguf", small), lfsFile("heron-7b-Q8_0.gguf", large)})
	srv.mu.Lock()
	srv.stall["heron-7b-Q8_0.gguf"] = 1024
	srv.mu.Unlock()
	d := newTestDownloads(t, srv, fixedDir(t.TempDir()), filepath.Join(t.TempDir(), "downloads.json"), nil)
	first := mustAdd(t, d, "gguf:heron-7b-Q8_0.gguf")
	second := mustAdd(t, d, "gguf:heron-7b-Q4_K_M.gguf")
	startRun(t, d)
	waitSize(t, filepath.Join(first.Folder, "heron-7b-Q8_0.gguf.part"), 1024)
	if job := jobOf(t, d, second.ID); job.State != apitypes.HubDownloadQueued {
		t.Errorf("the second download is %s while the first runs, want queued", job.State)
	}

	if _, err := d.Pause(context.Background(), first.ID); err != nil {
		t.Fatal(err)
	}
	waitJob(t, d, second.ID, apitypes.HubDownloadDone)
	if job := jobOf(t, d, first.ID); job.State != apitypes.HubDownloadPaused {
		t.Errorf("the paused download is %s, want paused", job.State)
	}
	if _, err := d.Resume(context.Background(), first.ID); err != nil {
		t.Fatal(err)
	}
	got := waitJob(t, d, first.ID, apitypes.HubDownloadDone)
	if b, err := os.ReadFile(filepath.Join(got.Folder, "heron-7b-Q8_0.gguf")); err != nil || !bytes.Equal(b, large) {
		t.Errorf("the resumed file: %v, want the bytes of the server", err)
	}
	if ranges := srv.rangesOf("heron-7b-Q8_0.gguf"); len(ranges) != 2 || ranges[1] != "bytes=1024-" {
		t.Errorf("Range headers = %q, want a resume from byte 1024", ranges)
	}
}

func TestDownloadCancel(t *testing.T) {
	content := bytes.Repeat([]byte("c"), 8192)
	for _, remove := range []bool{false, true} {
		t.Run(fmt.Sprintf("remove files %v", remove), func(t *testing.T) {
			srv := newDownloadServer(t, []repoFile{lfsFile("heron-7b-Q4_K_M.gguf", content)})
			srv.mu.Lock()
			srv.stall["heron-7b-Q4_K_M.gguf"] = 2048
			srv.mu.Unlock()
			d := newTestDownloads(t, srv, fixedDir(t.TempDir()), filepath.Join(t.TempDir(), "downloads.json"), nil)
			job := mustAdd(t, d, "gguf:heron-7b-Q4_K_M.gguf")
			startRun(t, d)
			part := filepath.Join(job.Folder, "heron-7b-Q4_K_M.gguf.part")
			waitSize(t, part, 2048)

			got, err := d.Cancel(context.Background(), job.ID, remove)
			if err != nil || got.State != apitypes.HubDownloadCancelled {
				t.Fatalf("Cancel = %+v, %v, want the download cancelled", got, err)
			}
			_, folderErr := os.Lstat(job.Folder)
			if remove && !errors.Is(folderErr, fs.ErrNotExist) {
				t.Errorf("the folder stays after a cancel that removes the files: %v", folderErr)
			}
			if _, err := os.Lstat(part); !remove && err != nil {
				t.Errorf("the part file is gone after a cancel that keeps the files: %v", err)
			}
		})
	}
}

func TestDownloadAddRefusesWhatItCannotDownload(t *testing.T) {
	content := bytes.Repeat([]byte("r"), 2048)
	files := []repoFile{
		lfsFile("heron-7b-Q4_K_M.gguf", content),
		// The second part of this split set is missing.
		lfsFile("heron-7b-Q8_0-00001-of-00002.gguf", content),
	}
	tests := []struct {
		name, choice string
		free         uint64
		twice        bool
		code         string
	}{
		{"no choice", "", 1 << 40, false, apitypes.CodeInvalidRequest},
		{"an unknown choice", "gguf:nothing.gguf", 1 << 40, false, apitypes.CodeHubChoiceNotFound},
		{"a choice that misses a part", "gguf:heron-7b-Q8_0-00001-of-00002.gguf", 1 << 40, false, apitypes.CodeHubChoiceIncomplete},
		{"too little free space", "gguf:heron-7b-Q4_K_M.gguf", 1 << 30, false, apitypes.CodeHubNoSpace},
		{"a choice in the list", "gguf:heron-7b-Q4_K_M.gguf", 1 << 40, true, apitypes.CodeHubDownloadExists},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newDownloadServer(t, files)
			root := t.TempDir()
			d := newTestDownloads(t, srv, fixedDir(root), filepath.Join(t.TempDir(), "downloads.json"), nil)
			d.freeSpace = func(string) (uint64, error) { return tt.free, nil }
			if tt.twice {
				mustAdd(t, d, tt.choice)
			}
			_, err := d.Add(context.Background(), apitypes.HubDownloadRequest{Repo: dlRepo, Choice: tt.choice})
			if codeOf(err) != tt.code {
				t.Errorf("Add: %v, want the code %s", err, tt.code)
			}
			if entries, _ := os.ReadDir(root); !tt.twice && len(entries) != 0 {
				t.Errorf("Add made %d entries in the models folder, want none", len(entries))
			}
		})
	}
}

func TestDownloadRestartKeepsAPausedDownloadPaused(t *testing.T) {
	srv := newDownloadServer(t, []repoFile{lfsFile("heron-7b-Q4_K_M.gguf", bytes.Repeat([]byte("p"), 2048))})
	root, stateFile := t.TempDir(), filepath.Join(t.TempDir(), "downloads.json")
	d := newTestDownloads(t, srv, fixedDir(root), stateFile, nil)
	job := mustAdd(t, d, "gguf:heron-7b-Q4_K_M.gguf")
	if _, err := d.Pause(context.Background(), job.ID); err != nil {
		t.Fatal(err)
	}

	again := newTestDownloads(t, srv, fixedDir(root), stateFile, nil)
	if got := jobOf(t, again, job.ID); got.State != apitypes.HubDownloadPaused {
		t.Errorf("after the restart the download is %s, want paused", got.State)
	}
	if _, _, ok := again.next(context.Background()); ok {
		t.Error("a paused download started after a restart")
	}
}

func TestFolderName(t *testing.T) {
	tests := []struct {
		choice apitypes.HubChoice
		want   string
	}{
		{apitypes.HubChoice{Kind: apitypes.HubChoiceGGUF, Label: "Q4_K_M"}, "mapleworks--heron-7b-gguf--Q4_K_M"},
		{apitypes.HubChoice{Kind: apitypes.HubChoiceCheckpoint}, "mapleworks--heron-7b-gguf--checkpoint"},
		{apitypes.HubChoice{Kind: apitypes.HubChoicePack, Label: "heron 7b/fast"}, "mapleworks--heron-7b-gguf--heron-7b-fast"},
		{apitypes.HubChoice{Kind: apitypes.HubChoicePack, Label: "..."}, "mapleworks--heron-7b-gguf--model"},
	}
	for _, tt := range tests {
		if got := folderName(dlRepo, tt.choice); got != tt.want {
			t.Errorf("folderName(%+v) = %q, want %q", tt.choice, got, tt.want)
		}
	}
}

func TestFileDestRefusesAPathThatLeavesTheFolder(t *testing.T) {
	folder := t.TempDir()
	for _, rel := range []string{"../escape.gguf", "a/../../escape.gguf", "/abs.gguf", recordName, `a\b.gguf`} {
		if _, err := fileDest(folder, rel); !errors.Is(err, errFolderRefused) {
			t.Errorf("fileDest(%q): %v, want a refusal", rel, err)
		}
	}
	dest, err := fileDest(folder, "Q8_0/heron.gguf")
	if err != nil || dest != filepath.Join(folder, "Q8_0", "heron.gguf") {
		t.Errorf("fileDest = %q, %v, want the file below the folder", dest, err)
	}
}

// A state file that names a folder outside the models folder must not lose
// that folder when the download is cancelled with its files.
func TestCancelWithRemovalRefusesAFolderOutsideTheModelsFolder(t *testing.T) {
	const id = "d-0a0b0c0d"
	outside := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(outside, "model.gguf")
	if err := os.WriteFile(payload, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, recordName), []byte(`{"job":"`+id+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	job := apitypes.HubDownload{
		ID: id, Repo: dlRepo, Revision: "main", Commit: dlCommit, Choice: "gguf:model.gguf",
		Kind: apitypes.HubChoiceGGUF, Folder: outside, State: apitypes.HubDownloadQueued,
		TotalBytes: 4, CreatedAt: time.Now().UTC(),
		Files: []apitypes.HubDownloadFile{{Path: "model.gguf", SizeBytes: 4, Check: apitypes.HubCheckSize, State: apitypes.HubDownloadFileWaiting}},
	}
	stateFile := filepath.Join(t.TempDir(), "downloads.json")
	data, err := json.Marshal(downloadState{Jobs: []apitypes.HubDownload{job}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile, data, 0o600); err != nil {
		t.Fatal(err)
	}
	srv := newDownloadServer(t, nil)
	d := newTestDownloads(t, srv, fixedDir(t.TempDir()), stateFile, nil)

	_, err = d.Cancel(context.Background(), id, true)
	if codeOf(err) != apitypes.CodeHubFolderRefused {
		t.Errorf("Cancel: %v, want the code %s", err, apitypes.CodeHubFolderRefused)
	}
	if b, err := os.ReadFile(payload); err != nil || string(b) != "keep" {
		t.Errorf("the file outside the models folder: %q, %v, want it kept", b, err)
	}
	if _, err := os.Lstat(filepath.Join(outside, recordName)); err != nil {
		t.Errorf("the record outside the models folder is gone: %v", err)
	}
}

// Retry is refused while the folder of a cancelled download is removed, and
// no run starts for the download in that time.
func TestRetryIsRefusedWhileTheFolderIsRemoved(t *testing.T) {
	srv := newDownloadServer(t, []repoFile{lfsFile("heron-7b-Q4_K_M.gguf", bytes.Repeat([]byte("x"), 2048))})
	d := newTestDownloads(t, srv, fixedDir(t.TempDir()), filepath.Join(t.TempDir(), "downloads.json"), nil)
	job := mustAdd(t, d, "gguf:heron-7b-Q4_K_M.gguf")
	if _, err := d.Cancel(context.Background(), job.ID, false); err != nil {
		t.Fatal(err)
	}

	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	d.beforeRemove = func() {
		close(entered)
		<-release
	}
	cancelDone := make(chan error, 1)
	go func() {
		_, err := d.Cancel(context.Background(), job.ID, true)
		cancelDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the removal did not start")
	}

	if _, err := d.Retry(context.Background(), job.ID); codeOf(err) != apitypes.CodeHubDownloadState {
		t.Errorf("Retry during the removal: %v, want the code %s", err, apitypes.CodeHubDownloadState)
	}
	if _, _, ok := d.next(context.Background()); ok {
		t.Error("a download started while its folder is removed")
	}
	if got := jobOf(t, d, job.ID); got.State != apitypes.HubDownloadCancelled {
		t.Errorf("the download is %s during the removal, want cancelled", got.State)
	}
	if n := len(srv.rangesOf("heron-7b-Q4_K_M.gguf")); n != 0 {
		t.Errorf("the server got %d requests for the file, want none", n)
	}

	unblock()
	if err := <-cancelDone; err != nil {
		t.Fatalf("Cancel with removal: %v", err)
	}
	if _, err := os.Lstat(job.Folder); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the folder stays after the removal: %v", err)
	}
}

// A Hub answer without a commit refuses the download. Spork never uses the
// branch name as a commit.
func TestAddRefusesAnAnswerWithoutACommit(t *testing.T) {
	hubServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/models/"+dlRepo+"/revision/main" {
			_, _ = w.Write([]byte(`{"id":"` + dlRepo + `","siblings":[{"rfilename":"heron-7b-Q4_K_M.gguf","size":2048}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(hubServer.Close)
	f := fetch.New(fetch.Options{HTTPClient: hubServer.Client(), UserAgent: testUserAgent, FreeSpace: plenty})
	c, err := New(Options{Fetch: f, BaseURL: hubServer.URL})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	d, err := NewDownloads(DownloadOptions{
		Client: c, StateFile: filepath.Join(t.TempDir(), "downloads.json"), ModelsDir: fixedDir(root), FreeSpace: plenty,
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = d.Add(context.Background(), apitypes.HubDownloadRequest{Repo: dlRepo, Choice: "gguf:heron-7b-Q4_K_M.gguf"})
	if codeOf(err) != apitypes.CodeHubBadAnswer {
		t.Errorf("Add: %v, want the code %s", err, apitypes.CodeHubBadAnswer)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Errorf("Add made %d entries in the models folder, want none", len(entries))
	}
	if list, _ := d.List(context.Background()); len(list.Downloads) != 0 {
		t.Errorf("the list holds %d downloads, want none", len(list.Downloads))
	}
}

// A state file that does not parse is moved aside under a new name, and the
// manager starts with an empty list.
func TestAStateFileThatDoesNotParseIsMovedAside(t *testing.T) {
	dir := t.TempDir()
	stateFile := filepath.Join(dir, "downloads.json")
	if err := os.WriteFile(stateFile, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := newDownloadServer(t, []repoFile{lfsFile("heron-7b-Q4_K_M.gguf", bytes.Repeat([]byte("n"), 2048))})
	root := t.TempDir()
	d := newTestDownloads(t, srv, fixedDir(root), stateFile, nil)

	if list, _ := d.List(context.Background()); len(list.Downloads) != 0 {
		t.Errorf("the list holds %d downloads, want none", len(list.Downloads))
	}
	if _, err := os.Lstat(stateFile); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the state file is still at its name: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var moved []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "downloads.unreadable-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		if len(name) != len("downloads.unreadable-")+len("20060102T150405Z")+len(".json") {
			continue
		}
		moved = append(moved, name)
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("the moved file has mode %v, want 0600", info.Mode().Perm())
		}
	}
	if len(moved) != 1 {
		t.Errorf("found %d moved files, want one: %v", len(moved), moved)
	}
	job := mustAdd(t, d, "gguf:heron-7b-Q4_K_M.gguf")
	if job.State != apitypes.HubDownloadQueued {
		t.Errorf("the new download is %s, want queued", job.State)
	}
}

// testStart is the time of the clock of the tests that move the list.
var testStart = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

// stepClock is a clock that a test moves by hand.
type stepClock struct {
	mu  sync.Mutex
	now time.Time
}

// Now returns the time of the clock.
func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the clock on by d.
func (c *stepClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// errListHeld is the read failure that the tests give the list. It names no
// path.
var errListHeld = errors.New("the file is held by another program")

// listReader returns a reader of the list that fails while fail is set.
func listReader(fail *atomic.Bool) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		if fail.Load() {
			return nil, errListHeld
		}
		return os.ReadFile(path)
	}
}

// stateFileIn returns the path of a download list in a folder named state,
// as Spork keeps it in its home folder.
func stateFileIn(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "downloads.json")
}

// writeList writes a download list with the jobs to path, as Spork writes it.
func writeList(t *testing.T, path string, jobs ...apitypes.HubDownload) {
	t.Helper()
	if err := store.WriteJSON(path, downloadState{Jobs: jobs}, 0o600); err != nil {
		t.Fatal(err)
	}
}

// listJob returns a download of the test repo in the state, in a folder of
// root. Its choice is not one that the tests add, so Add does not refuse it as
// a duplicate.
func listJob(root, id string, state apitypes.HubDownloadState) apitypes.HubDownload {
	return apitypes.HubDownload{
		ID: id, Repo: dlRepo, Revision: "main", Commit: dlCommit,
		Choice: "gguf:heron-7b-Q8_0.gguf", Folder: filepath.Join(root, "heron-"+id),
		State: state, TotalBytes: 5, CreatedAt: testStart,
		Files: []apitypes.HubDownloadFile{{
			Path: "heron-7b-Q8_0.gguf", SizeBytes: 5, Check: apitypes.HubCheckSize,
			State: apitypes.HubDownloadFileWaiting,
		}},
	}
}

// isUnread reports whether err is the error of a list that cannot be read.
func isUnread(err error) bool {
	var unread *store.NotReadError
	return errors.As(err, &unread)
}

// listEvents records the events of the download topic. Publish never waits.
type listEvents struct{ seen chan apitypes.HubDownload }

func newListEvents() *listEvents {
	return &listEvents{seen: make(chan apitypes.HubDownload, 64)}
}

// Publish records a download event of the topic. A full record drops it.
func (e *listEvents) Publish(topic string, data any) {
	job, ok := data.(apitypes.HubDownload)
	if !ok || topic != apitypes.TopicHubDownload {
		return
	}
	select {
	case e.seen <- job:
	default:
	}
}

// An unread download list is kept. Every route answers with the read error, no
// request reaches the Hub, and the file keeps its bytes.
func TestAnUnreadDownloadListIsKept(t *testing.T) {
	ctx := context.Background()
	srv := newDownloadServer(t, []repoFile{lfsFile("heron-7b-Q4_K_M.gguf", []byte("heron"))})
	root := t.TempDir()
	stateFile := stateFileIn(t)
	const id = "d-00000001"
	job := listJob(root, id, apitypes.HubDownloadPaused)
	writeList(t, stateFile, job)
	before, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	var fail atomic.Bool
	fail.Store(true)
	d := newTestDownloadsWith(t, srv, fixedDir(root), stateFile, nil, func(o *DownloadOptions) {
		o.ReadFile = listReader(&fail)
	})
	calls := map[string]func() error{
		"List": func() error { _, err := d.List(ctx); return err },
		"Add": func() error {
			_, err := d.Add(ctx, apitypes.HubDownloadRequest{Repo: dlRepo, Choice: "gguf:heron-7b-Q4_K_M.gguf"})
			return err
		},
		"Pause":  func() error { _, err := d.Pause(ctx, id); return err },
		"Resume": func() error { _, err := d.Resume(ctx, id); return err },
		"Retry":  func() error { _, err := d.Retry(ctx, id); return err },
		"Cancel": func() error { _, err := d.Cancel(ctx, id, true); return err },
		"Forget": func() error { return d.Forget(ctx, job.Folder) },
	}
	wantFile := filepath.Join("state", "downloads.json")
	for name, call := range calls {
		err := call()
		if !isUnread(err) {
			t.Errorf("%s = %v, want a *store.NotReadError", name, err)
			continue
		}
		var unread *store.NotReadError
		errors.As(err, &unread)
		if unread.File != wantFile {
			t.Errorf("%s names %q, want %q", name, unread.File, wantFile)
		}
		if msg := err.Error(); strings.Contains(msg, root) || strings.Contains(msg, filepath.Dir(stateFile)) {
			t.Errorf("%s holds a path: %v", name, err)
		}
	}
	if n := srv.repoRequests(); n != 0 {
		t.Errorf("the Hub got %d repo requests, want none", n)
	}
	after, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("the download list changed while it cannot be read")
	}
}

// The list joins when it reads again. Each download is there once, a running
// one waits again, one event is sent for a download that has not failed, and
// a new download is saved with the others.
func TestTheDownloadListJoinsWhenItReads(t *testing.T) {
	ctx := context.Background()
	srv := newDownloadServer(t, []repoFile{lfsFile("heron-7b-Q4_K_M.gguf", []byte("heron"))})
	root := t.TempDir()
	stateFile := stateFileIn(t)
	paused := listJob(root, "d-00000001", apitypes.HubDownloadPaused)
	running := listJob(root, "d-00000002", apitypes.HubDownloadRunning)
	failed := listJob(root, "d-00000003", apitypes.HubDownloadFailed)
	writeList(t, stateFile, paused, running, failed)
	var fail atomic.Bool
	fail.Store(true)
	clock := &stepClock{now: testStart}
	pub := newListEvents()
	d := newTestDownloadsWith(t, srv, fixedDir(root), stateFile, pub, func(o *DownloadOptions) {
		o.ReadFile = listReader(&fail)
		o.Now = clock.Now
	})
	if _, err := d.List(ctx); !isUnread(err) {
		t.Fatalf("List before the read = %v, want an unread list", err)
	}
	fail.Store(false)
	clock.Advance(2 * time.Second)
	list, err := d.List(ctx)
	if err != nil {
		t.Fatalf("List after the read: %v", err)
	}
	if len(list.Downloads) != 3 {
		t.Fatalf("the list holds %d downloads, want 3", len(list.Downloads))
	}
	got := map[string]apitypes.HubDownload{}
	for _, job := range list.Downloads {
		if _, dup := got[job.ID]; dup {
			t.Errorf("%s is in the list twice", job.ID)
		}
		got[job.ID] = job
	}
	if s := got[paused.ID].State; s != apitypes.HubDownloadPaused {
		t.Errorf("the paused download is %s, want paused", s)
	}
	if s := got[running.ID].State; s != apitypes.HubDownloadQueued {
		t.Errorf("the running download is %s, want queued", s)
	}
	if s := got[failed.ID].State; s != apitypes.HubDownloadFailed {
		t.Errorf("the failed download is %s, want failed", s)
	}
	if n := len(pub.seen); n != 1 {
		t.Fatalf("the join sent %d events, want one", n)
	}
	if ev := <-pub.seen; ev.ID != paused.ID {
		t.Errorf("the event is for %s, want %s: the first download that has not failed", ev.ID, paused.ID)
	}

	added := mustAdd(t, d, "gguf:heron-7b-Q4_K_M.gguf")
	raw, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	var saved downloadState
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, job := range saved.Jobs {
		ids[job.ID] = true
	}
	for _, want := range []string{paused.ID, running.ID, failed.ID, added.ID} {
		if !ids[want] {
			t.Errorf("the saved list lacks %s", want)
		}
	}
}

// The list joins inside the read: the jobs are set and the list is not ready
// yet, so no request can see a half-joined list.
func TestTheListJoinsInsideTheRead(t *testing.T) {
	ctx := context.Background()
	srv := newDownloadServer(t, nil)
	root := t.TempDir()
	stateFile := stateFileIn(t)
	writeList(t, stateFile, listJob(root, "d-00000001", apitypes.HubDownloadPaused),
		listJob(root, "d-00000002", apitypes.HubDownloadQueued))
	var fail atomic.Bool
	fail.Store(true)
	clock := &stepClock{now: testStart}
	d := newTestDownloadsWith(t, srv, fixedDir(root), stateFile, nil, func(o *DownloadOptions) {
		o.ReadFile = listReader(&fail)
		o.Now = clock.Now
	})
	var jobsInRead int
	var readyInRead bool
	d.joinedHook = func() {
		jobsInRead = len(d.jobs)
		readyInRead = d.ready.Load()
	}
	fail.Store(false)
	clock.Advance(2 * time.Second)
	if _, err := d.List(ctx); err != nil {
		t.Fatalf("List: %v", err)
	}
	if jobsInRead != 2 {
		t.Errorf("the jobs inside the read = %d, want 2", jobsInRead)
	}
	if readyInRead {
		t.Error("the list is ready before the read has ended")
	}
	if !d.ready.Load() {
		t.Error("the list is not ready after the read")
	}
}

// queuedFixture is a manager whose list cannot be read at first, with one
// queued download of the test repo. Its Run waits on the channels of the
// fixture, not on real time.
type queuedFixture struct {
	srv    *downloadServer
	d      *Downloads
	job    apitypes.HubDownload
	fail   atomic.Bool
	clock  *stepClock
	called chan struct{}
	tick   chan time.Time
}

// newQueuedFixture adds a download with a manager that reads the list, then
// makes the manager of the fixture, whose first read fails.
func newQueuedFixture(t *testing.T) *queuedFixture {
	t.Helper()
	f := &queuedFixture{
		srv:    newDownloadServer(t, []repoFile{lfsFile("heron-7b-Q4_K_M.gguf", []byte("heron"))}),
		clock:  &stepClock{now: testStart},
		called: make(chan struct{}, 1),
		tick:   make(chan time.Time),
	}
	root := t.TempDir()
	stateFile := stateFileIn(t)
	writer := newTestDownloadsWith(t, f.srv, fixedDir(root), stateFile, nil, func(o *DownloadOptions) {
		o.Now = f.clock.Now
	})
	f.job = mustAdd(t, writer, "gguf:heron-7b-Q4_K_M.gguf")
	f.fail.Store(true)
	f.d = newTestDownloadsWith(t, f.srv, fixedDir(root), stateFile, nil, func(o *DownloadOptions) {
		o.ReadFile = listReader(&f.fail)
		o.Now = f.clock.Now
	})
	f.d.after = func(time.Duration) <-chan time.Time {
		select {
		case f.called <- struct{}{}:
		default:
		}
		return f.tick
	}
	return f
}

// Run goes on when the list reads again, without a request of a person.
func TestRunGoesOnWhenTheListReads(t *testing.T) {
	f := newQueuedFixture(t)
	startRun(t, f.d)
	<-f.called
	f.fail.Store(false)
	f.clock.Advance(2 * time.Second)
	f.tick <- time.Time{}
	waitJob(t, f.d, f.job.ID, apitypes.HubDownloadDone)
}

// A request that reads the list again wakes Run, even when the timer does not
// fire.
func TestARequestThatReadsTheListWakesRun(t *testing.T) {
	f := newQueuedFixture(t)
	startRun(t, f.d)
	<-f.called
	f.fail.Store(false)
	f.clock.Advance(2 * time.Second)
	if _, err := f.d.List(context.Background()); err != nil {
		t.Fatalf("List: %v", err)
	}
	waitJob(t, f.d, f.job.ID, apitypes.HubDownloadDone)
}

// Run returns when its context ends while the list cannot be read. The bound
// of the wait is a failure limit only.
func TestRunReturnsWhenItsContextEndsWhileTheListIsUnread(t *testing.T) {
	f := newQueuedFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		f.d.Run(ctx)
		close(done)
	}()
	<-f.called
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after its context ended")
	}
}

// lockedLog is a log sink that the test reads while Run writes to it.
type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// awaitCall waits for a call of the timer of Run. The bound is a failure limit
// only: the call comes when Run waits for a try of the list.
func awaitCall(t *testing.T, calls <-chan struct{}) {
	t.Helper()
	select {
	case <-calls:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not wait for a try of the list")
	}
}

// sendTick gives Run a tick of its timer. The bound is a failure limit only.
func sendTick(t *testing.T, tick chan<- time.Time) {
	t.Helper()
	select {
	case tick <- time.Time{}:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not take the tick of the timer")
	}
}

// TestAFailedSaveOfTheListIsTriedAgain proves that a save of the list that fails
// is tried again by Run. One warning comes for the first failure, and no more
// while the save keeps failing. Once the folder can be written, the list reaches
// the file. Each call of after marks one pass of the wait of Run, and the tick
// channel is the timer.
func TestAFailedSaveOfTheListIsTriedAgain(t *testing.T) {
	srv := newDownloadServer(t, []repoFile{lfsFile("heron-7b-Q4_K_M.gguf", []byte("heron"))})
	root := t.TempDir()
	stateFile := stateFileIn(t)
	stateDir := filepath.Dir(stateFile)
	var logs lockedLog
	calls := make(chan struct{}, 100)
	tick := make(chan time.Time)
	d := newTestDownloadsWith(t, srv, fixedDir(root), stateFile, nil, func(o *DownloadOptions) {
		o.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	})
	d.after = func(time.Duration) <-chan time.Time {
		calls <- struct{}{}
		return tick
	}
	startRun(t, d)

	// A folder that is a file cannot hold the list, so the save of Add fails.
	if err := os.RemoveAll(stateDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateDir, []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	job := mustAdd(t, d, "gguf:heron-7b-Q4_K_M.gguf")
	awaitCall(t, calls) // The download ran and failed to save, and Run waits for a try.
	const warning = "could not be saved; Spork tries again"
	if got := strings.Count(logs.String(), warning); got != 1 {
		t.Fatalf("after the first failure: %d warnings, want 1; log: %s", got, logs.String())
	}

	for range 2 {
		sendTick(t, tick)
		awaitCall(t, calls)
	}
	if got := strings.Count(logs.String(), warning); got != 1 {
		t.Errorf("after two failed tries: %d warnings, want 1 in all", got)
	}

	if err := os.Remove(stateDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// A tick goes to Run only while Run waits for a try, so the tick is sent
	// again until the log shows the save. The bound is a failure limit only.
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(logs.String(), "the download list is saved again") {
		if time.Now().After(deadline) {
			t.Fatalf("the list was not saved again; log: %s", logs.String())
		}
		select {
		case tick <- time.Time{}:
		case <-time.After(20 * time.Millisecond):
		}
	}
	data, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatalf("read the saved list: %v", err)
	}
	var state downloadState
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Jobs) != 1 || state.Jobs[0].ID != job.ID || state.Jobs[0].State != apitypes.HubDownloadDone {
		t.Errorf("the saved list = %+v, want the download %s done", state.Jobs, job.ID)
	}
}

// A list that cannot be read is not a failed save: the save does not raise the
// flag that Run uses to try again.
func TestAHeldListIsNotAFailedSave(t *testing.T) {
	f := newQueuedFixture(t)
	f.d.save()
	f.d.mu.Lock()
	unsaved := f.d.unsaved
	f.d.mu.Unlock()
	if unsaved {
		t.Error("a save of an unread list set the flag of a failed save")
	}
}

// A damaged list that cannot be moved aside is kept. No name of a file moved
// aside is written over, and the list stays unread.
func TestADamagedListThatCannotBeMovedIsKept(t *testing.T) {
	ctx := context.Background()
	srv := newDownloadServer(t, nil)
	root := t.TempDir()
	stateFile := stateFileIn(t)
	dir := filepath.Dir(stateFile)
	if err := os.WriteFile(stateFile, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Every name that a file moved aside in the second of the clock can take.
	stamp := testStart.Format("20060102T150405Z")
	for i := 1; i <= 99; i++ {
		name := "downloads.unreadable-" + stamp + ".json"
		if i > 1 {
			name = fmt.Sprintf("downloads.unreadable-%s-%d.json", stamp, i)
		}
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	entries := func() int {
		list, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	before := entries()
	clock := &stepClock{now: testStart}
	d := newTestDownloadsWith(t, srv, fixedDir(root), stateFile, nil, func(o *DownloadOptions) {
		o.Now = clock.Now
	})
	// The clock stays in the second of the names. A later second would have
	// a free name, and the list would move.
	if _, err := d.List(ctx); !isUnread(err) {
		t.Fatalf("List = %v, want an unread list", err)
	}
	if got, err := os.ReadFile(stateFile); err != nil || string(got) != "{not json" {
		t.Errorf("the list changed: %q, %v", got, err)
	}
	if n := entries(); n != before {
		t.Errorf("the folder has %d entries, want %d: a file was moved or made", n, before)
	}
}

// A write of the list does not hold the lock of the list: a request goes on
// while the write waits for its turn.
func TestASaveDoesNotHoldTheList(t *testing.T) {
	ctx := context.Background()
	srv := newDownloadServer(t, nil)
	root := t.TempDir()
	stateFile := stateFileIn(t)
	job := listJob(root, "d-00000001", apitypes.HubDownloadQueued)
	writeList(t, stateFile, job)
	pub := newListEvents()
	d := newTestDownloads(t, srv, fixedDir(root), stateFile, pub)

	d.saveMu.Lock()
	paused := make(chan error, 1)
	go func() {
		_, err := d.Pause(ctx, job.ID)
		paused <- err
	}()
	select {
	case <-pub.seen:
		// Pause has changed the list and sent its event. Its write waits.
	case <-time.After(10 * time.Second):
		d.saveMu.Unlock()
		t.Fatal("Pause sent no event")
	}
	listed := make(chan error, 1)
	go func() {
		_, err := d.List(ctx)
		listed <- err
	}()
	select {
	case err := <-listed:
		if err != nil {
			t.Errorf("List: %v", err)
		}
	case <-time.After(10 * time.Second):
		d.saveMu.Unlock()
		t.Fatal("List waits for the write of the list")
	}
	d.saveMu.Unlock()
	if err := <-paused; err != nil {
		t.Fatalf("Pause: %v", err)
	}
}

// finishedFolder makes the folder of a finished download of a GGUF choice
// with a projector directly in root, with the manager's own writer of the
// record, and returns the folder.
func finishedFolder(t *testing.T, root string) string {
	t.Helper()
	choice := apitypes.HubChoice{ID: "gguf:heron-7b-Q4_K_M.gguf", Kind: apitypes.HubChoiceGGUF, Label: "Q4_K_M"}
	job := apitypes.HubDownload{
		ID: "d-0a1b2c3d", Repo: dlRepo, Revision: "main", Commit: dlCommit, Choice: choice.ID, Kind: choice.Kind,
		Label: choice.Label, Folder: filepath.Join(root, folderName(dlRepo, choice)),
		Files: []apitypes.HubDownloadFile{
			{Path: "heron-7b-Q4_K_M.gguf", SizeBytes: 7, Check: apitypes.HubCheckSize},
			{Path: "mmproj-heron-7b-F16.gguf", SizeBytes: 9, Check: apitypes.HubCheckSize},
		},
	}
	if err := os.Mkdir(job.Folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeRecord(job, true); err != nil {
		t.Fatal(err)
	}
	return job.Folder
}

// editRecord changes the source record in folder.
func editRecord(t *testing.T, folder string, edit func(*sourceRecord)) {
	t.Helper()
	path := filepath.Join(folder, recordName)
	var rec sourceRecord
	if err := store.ReadJSON(path, &rec); err != nil {
		t.Fatal(err)
	}
	edit(&rec)
	if err := store.WriteJSON(path, rec, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadFolderRecordReadsTheRecordOfItsFolder(t *testing.T) {
	root := t.TempDir()
	folder := finishedFolder(t, root)
	rec, err := ReadFolderRecord(root, folder)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"heron-7b-Q4_K_M.gguf", "heron-7b-Q4_K_M.gguf.part", "heron-7b-Q4_K_M.gguf.part.json", "heron-7b-Q4_K_M.gguf.part.lock",
		"mmproj-heron-7b-F16.gguf", "mmproj-heron-7b-F16.gguf.part", "mmproj-heron-7b-F16.gguf.part.json", "mmproj-heron-7b-F16.gguf.part.lock",
		recordName,
	}
	if rec.Repo != dlRepo || rec.Label != "Q4_K_M" || !slices.Equal(rec.Owned, want) {
		t.Errorf("record = %+v, want the repo, the label Q4_K_M and the owned names %q", rec, want)
	}
}

// A lock file that a crash left in a finished download must not keep the
// folder: the delete of the model removes it with the rest of the download.
func TestALeftoverLockFileDoesNotKeepTheDownloadFolder(t *testing.T) {
	root := t.TempDir()
	folder := finishedFolder(t, root)
	writes := map[string]string{
		"heron-7b-Q4_K_M.gguf":           "1234567",
		"mmproj-heron-7b-F16.gguf":       "123456789",
		"heron-7b-Q4_K_M.gguf.part.lock": "",
	}
	for name, body := range writes {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rec, err := ReadFolderRecord(root, folder)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := models.PlanDelete(root, models.Unit{
		Files:    []string{filepath.Join(folder, "heron-7b-Q4_K_M.gguf")},
		Download: &models.Download{Dir: folder, Owned: rec.Owned},
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Download != folder || plan.StayCount != 0 || len(plan.Entries) != 5 {
		t.Fatalf("plan: download %q, %d stays, %d entries; want the whole folder with 5 entries", plan.Download, plan.StayCount, len(plan.Entries))
	}
	if _, err := models.Delete(t.Context(), plan, models.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(folder); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the download folder after the delete: %v, want it gone", err)
	}
}

// A link at the name of a lock file must not reach the download: the lock of
// package fetch would follow it, and its unlock would remove the target.
func TestFileDestRefusesALinkAtTheLockName(t *testing.T) {
	folder := t.TempDir()
	outside := filepath.Join(t.TempDir(), "keep.txt")
	if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(folder, "heron.gguf.part.lock")
	if err := os.Symlink(outside, lock); err != nil {
		t.Skipf("no symbolic link on this system: %v", err)
	}
	if _, err := fileDest(folder, "heron.gguf"); !errors.Is(err, errFolderRefused) {
		t.Errorf("fileDest with a link at the lock name: %v, want a refusal", err)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fileDest(folder, "heron.gguf"); err != nil {
		t.Errorf("fileDest with a plain leftover lock file: %v, want no error", err)
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "keep" {
		t.Errorf("the target of the link = %q, %v; want it unchanged", data, err)
	}
}

func TestReadFolderRecordRefusesARecordThatDoesNotCount(t *testing.T) {
	addFile := func(path string) func(t *testing.T, root, folder string) string {
		return func(t *testing.T, _, folder string) string {
			editRecord(t, folder, func(r *sourceRecord) { r.Files = append(r.Files, recordFile{Path: path}) })
			return folder
		}
	}
	edit := func(change func(*sourceRecord)) func(t *testing.T, root, folder string) string {
		return func(t *testing.T, _, folder string) string {
			editRecord(t, folder, change)
			return folder
		}
	}
	writeRaw := func(b []byte) func(t *testing.T, root, folder string) string {
		return func(t *testing.T, _, folder string) string {
			if err := os.WriteFile(filepath.Join(folder, recordName), b, 0o644); err != nil {
				t.Fatal(err)
			}
			return folder
		}
	}
	tests := []struct {
		name   string
		change func(t *testing.T, root, folder string) string
	}{
		{"a path that leaves the folder", addFile("../keep.gguf")},
		{"a path through a parent", addFile("a/../../keep.gguf")},
		{"an absolute path", addFile("/keep.gguf")},
		{"a path with a backslash", addFile(`..\keep.gguf`)},
		{"the record itself", addFile(recordName)},
		{"another choice", edit(func(r *sourceRecord) { r.Choice = "gguf:heron-7b-Q8_0.gguf" })},
		{"another repo", edit(func(r *sourceRecord) { r.Repo = "mapleworks/plover-3b-gguf" })},
		{"another kind", edit(func(r *sourceRecord) { r.Kind = apitypes.HubChoicePack })},
		{"a repo that is not valid", edit(func(r *sourceRecord) { r.Repo = "../escape" })},
		{"a job that is not valid", edit(func(r *sourceRecord) { r.Job = "job" })},
		{"no files", edit(func(r *sourceRecord) { r.Files = nil })},
		{"a record that does not parse", writeRaw([]byte("{"))},
		{"a record that is too large", writeRaw(bytes.Repeat([]byte(" "), maxRecordBytes+1))},
		{"no record", func(t *testing.T, _, folder string) string {
			if err := os.Remove(filepath.Join(folder, recordName)); err != nil {
				t.Fatal(err)
			}
			return folder
		}},
		{"a record that is a folder", func(t *testing.T, _, folder string) string {
			path := filepath.Join(folder, recordName)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatal(err)
			}
			return folder
		}},
		{"a record copied into another folder", func(t *testing.T, root, folder string) string {
			other := filepath.Join(root, "mapleworks--heron-7b-gguf--Q8_0")
			if err := os.Rename(folder, other); err != nil {
				t.Fatal(err)
			}
			return other
		}},
		{"a folder below another folder", func(t *testing.T, root, folder string) string {
			inner := filepath.Join(root, "inner")
			if err := os.Mkdir(inner, 0o755); err != nil {
				t.Fatal(err)
			}
			moved := filepath.Join(inner, filepath.Base(folder))
			if err := os.Rename(folder, moved); err != nil {
				t.Fatal(err)
			}
			return moved
		}},
		{"a link in place of the folder", func(t *testing.T, _, folder string) string {
			away := filepath.Join(t.TempDir(), filepath.Base(folder))
			if err := os.Rename(folder, away); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(away, folder); err != nil {
				t.Skipf("symbolic links are not available: %v", err)
			}
			return folder
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			dir := tt.change(t, root, finishedFolder(t, root))
			if rec, err := ReadFolderRecord(root, dir); err == nil {
				t.Errorf("ReadFolderRecord = %+v, want a refusal", rec)
			}
		})
	}
}

func TestForgetTakesAnEndedDownloadOutOfTheList(t *testing.T) {
	ctx := context.Background()
	srv := newDownloadServer(t, []repoFile{lfsFile("heron-7b-Q4_K_M.gguf", []byte("heron"))})
	stateFile := filepath.Join(t.TempDir(), "downloads.json")
	root := t.TempDir()
	bus := events.NewHub()
	t.Cleanup(bus.Close)
	d := newTestDownloads(t, srv, fixedDir(root), stateFile, bus)
	job := mustAdd(t, d, "gguf:heron-7b-Q4_K_M.gguf")

	if err := d.Forget(ctx, job.Folder); codeOf(err) != apitypes.CodeHubDownloadState {
		t.Fatalf("Forget of a queued download = %v, want %s", err, apitypes.CodeHubDownloadState)
	}
	jobOf(t, d, job.ID)
	if _, err := d.Cancel(ctx, job.ID, false); err != nil {
		t.Fatal(err)
	}
	sub := bus.Subscribe([]string{apitypes.TopicHubDownload}, 4)
	if err := d.Forget(ctx, job.Folder); err != nil {
		t.Fatal(err)
	}
	if list, err := d.List(ctx); err != nil || len(list.Downloads) != 0 {
		t.Errorf("list = %+v, %v, want no download", list, err)
	}
	select {
	case ev := <-sub.Events():
		if got, ok := ev.Data.(apitypes.HubDownload); !ok || got.ID != job.ID {
			t.Errorf("event = %+v, want the download that left", ev.Data)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no event says that the list changed")
	}
	again := newTestDownloads(t, srv, fixedDir(root), stateFile, nil)
	if list, err := again.List(ctx); err != nil || len(list.Downloads) != 0 {
		t.Errorf("list after a restart = %+v, %v, want no download", list, err)
	}
	if err := d.Forget(ctx, job.Folder); err != nil {
		t.Errorf("Forget of a folder that no download has = %v, want nil", err)
	}
}

// The whole path of the issue: a downloaded GGUF model with a projector is
// deleted with its record and its folder, and the same choice downloads
// again.
func TestTheSameChoiceDownloadsAgainAfterTheWholeDownloadWasDeleted(t *testing.T) {
	ctx := context.Background()
	srv := newDownloadServer(t, []repoFile{
		lfsFile("heron-7b-Q4_K_M.gguf", bytes.Repeat([]byte("w"), 4096)),
		lfsFile("mmproj-heron-7b-F16.gguf", bytes.Repeat([]byte("p"), 1024)),
	})
	root := t.TempDir()
	d := newTestDownloads(t, srv, fixedDir(root), filepath.Join(t.TempDir(), "downloads.json"), nil)
	startRun(t, d)
	job := mustAdd(t, d, "gguf:heron-7b-Q4_K_M.gguf")
	waitJob(t, d, job.ID, apitypes.HubDownloadDone)

	rec, err := ReadFolderRecord(root, job.Folder)
	if err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(job.Folder, "heron-7b-Q4_K_M.gguf")
	plan, err := models.PlanDelete(root, models.Unit{
		Files: []string{model}, Download: &models.Download{Dir: job.Folder, Owned: rec.Owned},
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Download != job.Folder || plan.StayCount != 0 || len(plan.Entries) != 4 {
		t.Fatalf("plan = %+v, want the folder, the model, the projector and the record", plan)
	}
	if _, err := models.Delete(ctx, plan, models.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(job.Folder); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the folder is still there: %v", err)
	}
	if err := d.Forget(ctx, job.Folder); err != nil {
		t.Fatal(err)
	}
	again := mustAdd(t, d, "gguf:heron-7b-Q4_K_M.gguf")
	waitJob(t, d, again.ID, apitypes.HubDownloadDone)
}
