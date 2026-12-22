package fetch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

// interrupt runs a download that the test stops after cut bytes, as a user
// does who closes the program.
func interrupt(t *testing.T, req DownloadRequest, cut int64) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env := newTestEnv(t)
	env.transport.onAnswer(func(_ int, resp *http.Response) { cutAfter(resp, cut, cancel) })
	_, err := env.client.Download(ctx, req)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("the interrupted download returned %v, want context.Canceled", err)
	}
}

// readSide reads the side file of a destination.
func readSide(t *testing.T, dest string) partState {
	t.Helper()
	data, err := os.ReadFile(dest + sideSuffix)
	if err != nil {
		t.Fatalf("read the side file: %v", err)
	}
	var state partState
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("the side file is not JSON: %v", err)
	}
	return state
}

func TestDownloadFresh(t *testing.T) {
	data := testData(300_000, 1)
	srv := newFileServer(t, data, `"v1"`)
	env := newTestEnv(t)
	dest := filepath.Join(t.TempDir(), "pear-engine.zip")

	var reports [][2]int64
	res, err := env.client.Download(context.Background(), DownloadRequest{
		URL:      srv.URL + "/files/pear-engine.zip",
		Dest:     dest,
		SHA256:   strings.ToUpper(sumOf(data)),
		Size:     int64(len(data)),
		Progress: func(done, total int64) { reports = append(reports, [2]int64{done, total}) },
	})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	want := DownloadResult{Path: dest, Size: int64(len(data)), SHA256: sumOf(data)}
	if res != want {
		t.Errorf("result = %+v, want %+v", res, want)
	}
	mustHold(t, dest, data)
	mustNotExist(t, dest+partSuffix)
	mustNotExist(t, dest+sideSuffix)

	reqs := srv.seen()
	if len(reqs) != 1 {
		t.Fatalf("the server saw %d requests, want 1", len(reqs))
	}
	// The request holds nothing about the machine or the user.
	wantHeader := http.Header{"User-Agent": {testUserAgent}, "Accept-Encoding": {"identity"}}
	if !reflect.DeepEqual(reqs[0].Header, wantHeader) {
		t.Errorf("request headers = %v, want %v", reqs[0].Header, wantHeader)
	}
	if reqs[0].Path != "/files/pear-engine.zip" {
		t.Errorf("request path = %q", reqs[0].Path)
	}

	// The clock of the test stands still, so only the two reports that do
	// not depend on the time are made.
	size := int64(len(data))
	if want := [][2]int64{{0, size}, {size, size}}; !reflect.DeepEqual(reports, want) {
		t.Errorf("progress reports = %v, want %v", reports, want)
	}
}

func TestDownloadReplacesAnOlderFile(t *testing.T) {
	data := testData(50_000, 2)
	srv := newFileServer(t, data, `"v2"`)
	env := newTestEnv(t)
	dest := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(dest, []byte("the older catalog"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/catalog.json", Dest: dest, MaxSize: testMaxSize, Unverified: true}); err != nil {
		t.Fatalf("Download: %v", err)
	}
	mustHold(t, dest, data)
}

func TestDownloadResumesFromTheSameByteAfterAnInterruption(t *testing.T) {
	data := testData(300_000, 3)
	srv := newFileServer(t, data, `"v1"`)
	dest := filepath.Join(t.TempDir(), "pear-engine.zip")
	req := DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}
	const cut = 123_457

	interrupt(t, req, cut)
	mustNotExist(t, dest)
	mustHold(t, dest+partSuffix, data[:cut])
	state := readSide(t, dest)
	if state.Synced != cut || state.Size != int64(len(data)) || state.ETag != `"v1"` {
		t.Errorf("side file = %+v, want %d bytes of %d and the entity tag", state, cut, len(data))
	}

	// A new Client, as after a restart of the program.
	env := newTestEnv(t)
	res, err := env.client.Download(context.Background(), req)
	if err != nil {
		t.Fatalf("the second Download: %v", err)
	}
	want := DownloadResult{Path: dest, Size: int64(len(data)), SHA256: sumOf(data), Resumed: cut}
	if res != want {
		t.Errorf("result = %+v, want %+v", res, want)
	}
	mustHold(t, dest, data)
	mustNotExist(t, dest+partSuffix)
	mustNotExist(t, dest+sideSuffix)

	reqs := srv.seen()
	if len(reqs) != 2 {
		t.Fatalf("the server saw %d requests, want 2", len(reqs))
	}
	if got, want := reqs[1].Header.Get("Range"), "bytes="+strconv.Itoa(cut)+"-"; got != want {
		t.Errorf("Range of the second request = %q, want %q", got, want)
	}
	if got := reqs[1].Header.Get("If-Range"); got != `"v1"` {
		t.Errorf("If-Range of the second request = %q, want the entity tag", got)
	}
}

func TestDownloadGoesOnAfterACutConnection(t *testing.T) {
	data := testData(300_000, 4)
	srv := newFileServer(t, data, `"v1"`)
	env := newTestEnv(t)
	const cut = 200_001
	env.transport.onAnswer(func(n int, resp *http.Response) {
		if n == 1 {
			cutAfter(resp, cut, nil)
		}
	})
	dest := filepath.Join(t.TempDir(), "pear-engine.zip")

	res, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	// Nothing came from an earlier call.
	if res.Resumed != 0 || res.Size != int64(len(data)) {
		t.Errorf("result = %+v", res)
	}
	mustHold(t, dest, data)

	reqs := srv.seen()
	if len(reqs) != 2 {
		t.Fatalf("the server saw %d requests, want 2", len(reqs))
	}
	if got, want := reqs[1].Header.Get("Range"), "bytes="+strconv.Itoa(cut)+"-"; got != want {
		t.Errorf("Range of the second request = %q, want %q", got, want)
	}
	if got, want := env.clock.Slept(), []time.Duration{250 * time.Millisecond}; !reflect.DeepEqual(got, want) {
		t.Errorf("waits = %v, want %v", got, want)
	}
}

// The server ends the connection in the middle of the body, as a network
// does. The count of bytes that arrived is not fixed, so the test checks
// that the second request asks for the rest and nothing else.
func TestDownloadGoesOnAfterTheServerEndsTheConnection(t *testing.T) {
	data := testData(400_000, 5)
	srv := newFileServer(t, data, `"v1"`)
	srv.setBefore(func(w http.ResponseWriter, _ *http.Request, n int) bool {
		if n != 1 {
			return false
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		_, _ = w.Write(data[:150_000])
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})
	env := newTestEnv(t)
	dest := filepath.Join(t.TempDir(), "pear-engine.zip")

	if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}); err != nil {
		t.Fatalf("Download: %v", err)
	}
	mustHold(t, dest, data)
	reqs := srv.seen()
	if len(reqs) != 2 {
		t.Fatalf("the server saw %d requests, want 2", len(reqs))
	}
	var offset int
	if _, err := fmt.Sscanf(reqs[1].Header.Get("Range"), "bytes=%d-", &offset); err != nil || offset <= 0 || offset > 150_000 {
		t.Errorf("Range of the second request = %q, want the rest after at most 150000 bytes", reqs[1].Header.Get("Range"))
	}
}

func TestDownloadRestartsWhenTheFileChanged(t *testing.T) {
	old := testData(300_000, 6)
	srv := newFileServer(t, old, `"v1"`)
	dest := filepath.Join(t.TempDir(), "pear-engine.zip")
	// No hash: the two versions must not be joined even when nothing can
	// find the join later.
	req := DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, MaxSize: testMaxSize, Unverified: true}
	interrupt(t, req, 100_000)

	next := testData(280_000, 7)
	srv.set(next, `"v2"`)
	env := newTestEnv(t)
	res, err := env.client.Download(context.Background(), req)
	if err != nil {
		t.Fatalf("the second Download: %v", err)
	}
	if res.Resumed != 0 || res.SHA256 != sumOf(next) {
		t.Errorf("result = %+v, want the new file and no bytes of the earlier call", res)
	}
	mustHold(t, dest, next)

	reqs := srv.seen()
	if len(reqs) != 2 {
		t.Fatalf("the server saw %d requests, want 2", len(reqs))
	}
	if reqs[1].Header.Get("If-Range") != `"v1"` || reqs[1].Header.Get("Range") != "bytes=100000-" {
		t.Errorf("the second request did not ask for the rest of the first version: %v", reqs[1].Header)
	}
}

// requestKinds are the two kinds of request that a resume has rules for:
// one that nothing checks, and one with the hash of the file.
var requestKinds = []struct {
	name    string
	checked bool
}{
	{"no check", false},
	{"a hash", true},
}

// mustStartFromZero checks the log of a download that dropped the bytes of
// an earlier call. unproven is true when the download took bytes that the
// server did not prove and that then failed the check. Otherwise the
// download must have dropped the old bytes before it took new ones.
func mustStartFromZero(t *testing.T, env *testEnv, unproven bool) {
	t.Helper()
	logs := env.logs.String()
	if got := strings.Contains(logs, "start once from zero"); got != unproven {
		t.Errorf("a new download after a failed check: %v, want %v:\n%s", got, unproven, logs)
	}
}

// Each server here answers a request for the rest of the first version in
// a way that must not be trusted. The download must start again and end
// with the second version alone.
func TestDownloadNeverJoinsTwoVersions(t *testing.T) {
	old := testData(300_000, 8)
	next := testData(300_000, 9)
	const cut = 100_000

	partial := func(w http.ResponseWriter, etag string, first, total int) {
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, total-1, total))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(next[first:total])
	}
	tests := []struct {
		name string
		// answer writes the answer to the request for the rest.
		answer func(w http.ResponseWriter)
		// noValidator is true when the answer says nothing about the
		// version of the file. A request with a hash takes such bytes,
		// and its check then refuses them.
		noValidator bool
	}{
		{"the rest of another version under a new entity tag", func(w http.ResponseWriter) {
			partial(w, `"v2"`, cut, len(next))
		}, false},
		{"the rest of another version under a weak form of the old entity tag", func(w http.ResponseWriter) {
			w.Header().Set("Last-Modified", "Tue, 04 Mar 2031 05:06:07 GMT")
			partial(w, `W/"v1"`, cut, len(next))
		}, false},
		{"the rest under a date in place of the entity tag", func(w http.ResponseWriter) {
			w.Header().Set("Last-Modified", "Tue, 04 Mar 2031 05:06:07 GMT")
			partial(w, "", cut, len(next))
		}, false},
		{"the rest without an entity tag", func(w http.ResponseWriter) {
			partial(w, "", cut, len(next))
		}, true},
		{"the rest under a weak entity tag", func(w http.ResponseWriter) {
			partial(w, `W/"v1"`, cut, len(next))
		}, true},
		{"another range than the one asked for", func(w http.ResponseWriter) {
			partial(w, `"v1"`, cut-1, len(next))
		}, false},
		{"a file of another size under the old entity tag", func(w http.ResponseWriter) {
			partial(w, `"v1"`, cut, len(next)-10)
		}, false},
		{"a range without a Content-Range header", func(w http.ResponseWriter) {
			w.Header().Set("ETag", `"v1"`)
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(next[cut:])
		}, false},
		{"range not satisfiable", func(w http.ResponseWriter) {
			w.Header().Set("Content-Range", "bytes */50000")
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		}, false},
	}
	for _, kind := range requestKinds {
		for _, tt := range tests {
			t.Run(kind.name+"/"+tt.name, func(t *testing.T) {
				srv := newFileServer(t, old, `"v1"`)
				dest := filepath.Join(t.TempDir(), "pear-engine.zip")
				req := DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, MaxSize: testMaxSize, Unverified: !kind.checked}
				if kind.checked {
					req.SHA256 = sumOf(next)
				}
				interrupt(t, req, cut)

				srv.set(next, `"v2"`)
				srv.setBefore(func(w http.ResponseWriter, r *http.Request, _ int) bool {
					if r.Header.Get("Range") == "" {
						return false
					}
					tt.answer(w)
					return true
				})

				env := newTestEnv(t)
				res, err := env.client.Download(context.Background(), req)
				if err != nil {
					t.Fatalf("the second Download: %v", err)
				}
				if res.Resumed != 0 {
					t.Errorf("Resumed = %d, want 0", res.Resumed)
				}
				mustHold(t, dest, next)
				reqs := srv.seen()
				if len(reqs) != 3 || reqs[2].Header.Get("Range") != "" {
					t.Errorf("want a third request for the whole file, got %d requests", len(reqs))
				}
				mustStartFromZero(t, env, kind.checked && tt.noValidator)
			})
		}
	}
}

// The same for a server whose only validator is the date of the last
// change. It takes no notice of If-Range and sends the rest of the second
// version.
func TestDownloadNeverJoinsTwoVersionsUnderADate(t *testing.T) {
	old := testData(300_000, 37)
	next := testData(300_000, 38)
	const cut = 100_000
	first := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	second := first.Add(time.Hour)
	tests := []struct {
		name string
		// lastModified is the Last-Modified header of the answer to the
		// request for the rest, or empty for none.
		lastModified string
	}{
		{"the rest of another version under a new date", second.UTC().Format(http.TimeFormat)},
		{"the rest without a date", ""},
	}
	for _, kind := range requestKinds {
		for _, tt := range tests {
			t.Run(kind.name+"/"+tt.name, func(t *testing.T) {
				srv := newFileServer(t, old, "")
				srv.change(func(s *fileServer) { s.modTime = first })
				dest := filepath.Join(t.TempDir(), "pear-engine.zip")
				req := DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, MaxSize: testMaxSize, Unverified: !kind.checked}
				if kind.checked {
					req.SHA256 = sumOf(next)
				}
				interrupt(t, req, cut)
				wantDate := first.UTC().Format(http.TimeFormat)
				if state := readSide(t, dest); state.LastModified != wantDate || state.ETag != "" || state.Synced != cut {
					t.Fatalf("side file = %+v, want %d bytes under the date %s", state, cut, wantDate)
				}

				srv.change(func(s *fileServer) { s.data, s.modTime = next, second })
				srv.setBefore(func(w http.ResponseWriter, r *http.Request, _ int) bool {
					if r.Header.Get("Range") == "" {
						return false
					}
					if tt.lastModified != "" {
						w.Header().Set("Last-Modified", tt.lastModified)
					}
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", cut, len(next)-1, len(next)))
					w.WriteHeader(http.StatusPartialContent)
					_, _ = w.Write(next[cut:])
					return true
				})

				env := newTestEnv(t)
				res, err := env.client.Download(context.Background(), req)
				if err != nil {
					t.Fatalf("the second Download: %v", err)
				}
				if res.Resumed != 0 {
					t.Errorf("Resumed = %d, want 0", res.Resumed)
				}
				mustHold(t, dest, next)
				reqs := srv.seen()
				if len(reqs) != 3 {
					t.Fatalf("the server saw %d requests, want 3", len(reqs))
				}
				if got := reqs[1].Header.Get("If-Range"); got != wantDate {
					t.Errorf("the request for the rest has If-Range = %q, want %q", got, wantDate)
				}
				if got := reqs[2].Header.Get("Range"); got != "" {
					t.Errorf("the third request has Range = %q, want a request for the whole file", got)
				}
				mustStartFromZero(t, env, kind.checked && tt.lastModified == "")
			})
		}
	}
}

// A part file is worth keeping only when a later call can prove that the
// server still has the same file. Without that proof the next call starts
// from zero in any case, so the bytes only take up space.
func TestDownloadDeletesAPartFileThatNoCallCanGoOnFrom(t *testing.T) {
	data := testData(200_000, 39)
	tests := []struct {
		name    string
		etag    string
		modTime time.Time
	}{
		{"no validator", "", time.Time{}},
		{"a weak entity tag", `W/"v1"`, time.Time{}},
		{"a date of the last change that is not older than the answer", "", time.Now().Add(time.Hour)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFileServer(t, data, tt.etag)
			srv.change(func(s *fileServer) { s.modTime = tt.modTime })
			dest := filepath.Join(t.TempDir(), "pear.gguf")
			req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}
			interrupt(t, req, 80_000)
			mustNotExist(t, dest)
			mustNotExist(t, dest+partSuffix)
			mustNotExist(t, dest+sideSuffix)

			// The next call asks for the whole file.
			env := newTestEnv(t)
			res, err := env.client.Download(context.Background(), req)
			if err != nil {
				t.Fatalf("the second Download: %v", err)
			}
			if res.Resumed != 0 {
				t.Errorf("Resumed = %d, want 0", res.Resumed)
			}
			mustHold(t, dest, data)
			if reqs := srv.seen(); len(reqs) != 2 || reqs[1].Header.Get("Range") != "" {
				t.Errorf("want a second request for the whole file, got %d requests", len(reqs))
			}
		})
	}

	// The contrast: a strong entity tag is such a proof.
	t.Run("a strong entity tag keeps the part file", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		interrupt(t, DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}, 80_000)
		if info, err := os.Stat(dest + partSuffix); err != nil || info.Size() != 80_000 {
			t.Errorf("the part file: %v, want 80000 bytes", err)
		}
		if state := readSide(t, dest); state.ETag != `"v1"` || state.Synced != 80_000 {
			t.Errorf("side file = %+v", state)
		}
	})
}

func TestDownloadWrongHashLeavesNoFile(t *testing.T) {
	data := testData(120_000, 10)
	wrong := sumOf([]byte("another file"))

	t.Run("no file was there", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "pear-engine.zip")
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, SHA256: wrong, MaxSize: testMaxSize})
		var mismatch *HashMismatchError
		if !errors.As(err, &mismatch) {
			t.Fatalf("Download returned %v, want a *HashMismatchError", err)
		}
		if mismatch.Want != wrong || mismatch.Got != sumOf(data) {
			t.Errorf("error = %+v", mismatch)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
		mustNotExist(t, dest+sideSuffix)
		if n := len(srv.seen()); n != 1 {
			t.Errorf("the server saw %d requests, want 1: a wrong hash is not tried again", n)
		}
	})

	t.Run("the older file stays as it was", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "pear-engine.zip")
		if err := os.WriteFile(dest, []byte("the version in use"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, SHA256: wrong, MaxSize: testMaxSize})
		var mismatch *HashMismatchError
		if !errors.As(err, &mismatch) {
			t.Fatalf("Download returned %v, want a *HashMismatchError", err)
		}
		mustHold(t, dest, []byte("the version in use"))
		mustNotExist(t, dest+partSuffix)
	})

	t.Run("after a resume", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		dest := filepath.Join(t.TempDir(), "pear-engine.zip")
		req := DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, SHA256: wrong, MaxSize: testMaxSize}
		interrupt(t, req, 50_000)
		env := newTestEnv(t)
		_, err := env.client.Download(context.Background(), req)
		var mismatch *HashMismatchError
		if !errors.As(err, &mismatch) {
			t.Fatalf("Download returned %v, want a *HashMismatchError", err)
		}
		// The hash covers the bytes of the first call too.
		if mismatch.Got != sumOf(data) {
			t.Errorf("the hash of the resumed file = %s, want the hash of the whole file", mismatch.Got)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
		mustNotExist(t, dest+sideSuffix)
	})
}

func TestDownloadShortBody(t *testing.T) {
	data := testData(100_000, 11)

	t.Run("the connection ends early every time", func(t *testing.T) {
		srv := newFileServer(t, data, "")
		srv.setBefore(func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data[:60_000])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		})
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "pear-engine.zip")
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, MaxSize: testMaxSize, Unverified: true})
		if err == nil || !strings.Contains(err.Error(), "failures in a row") {
			t.Fatalf("Download returned %v, want an error after the last try", err)
		}
		mustNotExist(t, dest)
		// The server gave no validator, so no later call can use the bytes.
		mustNotExist(t, dest+partSuffix)
		mustNotExist(t, dest+sideSuffix)
		if n := len(srv.seen()); n != maxRetries+1 {
			t.Errorf("the server saw %d requests, want %d", n, maxRetries+1)
		}
	})

	t.Run("the server states a smaller size than expected", func(t *testing.T) {
		srv := newFileServer(t, data[:60_000], `"v1"`)
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "pear-engine.zip")
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, Size: 100_000, Unverified: true})
		var mismatch *SizeMismatchError
		if !errors.As(err, &mismatch) {
			t.Fatalf("Download returned %v, want a *SizeMismatchError", err)
		}
		if mismatch.Want != 100_000 || mismatch.Got != 60_000 {
			t.Errorf("error = %+v", mismatch)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
		if n := len(srv.seen()); n != 1 {
			t.Errorf("the server saw %d requests, want 1", n)
		}
	})

	t.Run("a body without a stated size ends early", func(t *testing.T) {
		srv := newFileServer(t, data, "")
		srv.setBefore(func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			// A flush before the end makes the server send the body in
			// chunks, without a Content-Length header.
			_, _ = w.Write(data[:30_000])
			w.(http.Flusher).Flush()
			_, _ = w.Write(data[30_000:60_000])
			return true
		})
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "pear-engine.zip")
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, Size: 100_000, Unverified: true})
		var mismatch *SizeMismatchError
		if !errors.As(err, &mismatch) {
			t.Fatalf("Download returned %v, want a *SizeMismatchError", err)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
	})
}

func TestDownloadFromAServerWithoutRanges(t *testing.T) {
	data := testData(300_000, 12)
	srv := newFileServer(t, data, `"v1"`)
	srv.change(func(s *fileServer) { s.noRanges = true })
	env := newTestEnv(t)
	env.transport.onAnswer(func(n int, resp *http.Response) {
		if n == 1 {
			cutAfter(resp, 100_000, nil)
		}
	})
	dest := filepath.Join(t.TempDir(), "pear-engine.zip")

	res, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if res.Size != int64(len(data)) {
		t.Errorf("Size = %d, want %d", res.Size, len(data))
	}
	mustHold(t, dest, data)
	reqs := srv.seen()
	if len(reqs) != 2 || reqs[1].Header.Get("Range") == "" {
		t.Fatalf("want a second request that asks for the rest, got %d requests", len(reqs))
	}
	if !strings.Contains(env.logs.String(), "the server sent the whole file") {
		t.Errorf("the log does not say that the download started from zero:\n%s", env.logs.String())
	}
}

func TestDownloadHonoursRetryAfter(t *testing.T) {
	data := testData(20_000, 13)
	tooMany := func(value string) func(http.ResponseWriter, *http.Request, int) bool {
		return func(w http.ResponseWriter, _ *http.Request, n int) bool {
			if n != 1 {
				return false
			}
			w.Header().Set("Retry-After", value)
			w.WriteHeader(http.StatusTooManyRequests)
			return true
		}
	}

	t.Run("seconds", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		srv.setBefore(tooMany("7"))
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}); err != nil {
			t.Fatalf("Download: %v", err)
		}
		mustHold(t, dest, data)
		if got, want := env.clock.Slept(), []time.Duration{7 * time.Second}; !reflect.DeepEqual(got, want) {
			t.Errorf("waits = %v, want %v", got, want)
		}
	})

	t.Run("a date", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t)
		srv.setBefore(tooMany(env.clock.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)))
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}); err != nil {
			t.Fatalf("Download: %v", err)
		}
		if got, want := env.clock.Slept(), []time.Duration{30 * time.Second}; !reflect.DeepEqual(got, want) {
			t.Errorf("waits = %v, want %v", got, want)
		}
	})

	t.Run("a shorter time than the back-off", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		srv.setBefore(tooMany("0"))
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}); err != nil {
			t.Fatalf("Download: %v", err)
		}
		if got, want := env.clock.Slept(), []time.Duration{250 * time.Millisecond}; !reflect.DeepEqual(got, want) {
			t.Errorf("waits = %v, want %v", got, want)
		}
	})

	t.Run("too long to wait for", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		srv.setBefore(tooMany("3600"))
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		start := env.clock.Now()
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
		var limited *RateLimitError
		if !errors.As(err, &limited) {
			t.Fatalf("Download returned %v, want a *RateLimitError", err)
		}
		if want := start.Add(time.Hour); !limited.RetryAt.Equal(want) {
			t.Errorf("RetryAt = %v, want %v", limited.RetryAt, want)
		}
		if !strings.Contains(err.Error(), "2031-03-04T06:06:07Z") {
			t.Errorf("the error %q does not name the time to try again", err)
		}
		if slept := env.clock.Slept(); len(slept) != 0 {
			t.Errorf("waits = %v, want none", slept)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
	})
}

func TestDownloadRetries(t *testing.T) {
	data := testData(20_000, 14)
	fail := func(status, times int) func(http.ResponseWriter, *http.Request, int) bool {
		return func(w http.ResponseWriter, _ *http.Request, n int) bool {
			if n > times {
				return false
			}
			w.WriteHeader(status)
			return true
		}
	}
	tests := []struct {
		name       string
		status     int
		times      int
		wantStatus int // 0 when the download succeeds
		wantCalls  int
		wantWaits  []time.Duration
	}{
		{"503 twice", http.StatusServiceUnavailable, 2, 0, 3,
			[]time.Duration{250 * time.Millisecond, 500 * time.Millisecond}},
		{"408 once", http.StatusRequestTimeout, 1, 0, 2,
			[]time.Duration{250 * time.Millisecond}},
		{"429 without a time", http.StatusTooManyRequests, 1, 0, 2,
			[]time.Duration{250 * time.Millisecond}},
		{"500 every time", http.StatusInternalServerError, math.MaxInt, http.StatusInternalServerError, 6,
			[]time.Duration{250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second}},
		{"404 is not tried again", http.StatusNotFound, math.MaxInt, http.StatusNotFound, 1, nil},
		{"403 is not tried again", http.StatusForbidden, math.MaxInt, http.StatusForbidden, 1, nil},
		{"401 is not tried again", http.StatusUnauthorized, math.MaxInt, http.StatusUnauthorized, 1, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFileServer(t, data, `"v1"`)
			srv.setBefore(fail(tt.status, tt.times))
			env := newTestEnv(t)
			dest := filepath.Join(t.TempDir(), "pear.gguf")
			_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
			if tt.wantStatus == 0 {
				if err != nil {
					t.Fatalf("Download: %v", err)
				}
				mustHold(t, dest, data)
			} else {
				var status *HTTPError
				if !errors.As(err, &status) || status.StatusCode != tt.wantStatus {
					t.Fatalf("Download returned %v, want an *HTTPError with %d", err, tt.wantStatus)
				}
				if want := srv.URL + "/pear.gguf"; status.URL != want {
					t.Errorf("the error names %q, want %q", status.URL, want)
				}
				mustNotExist(t, dest)
				mustNotExist(t, dest+partSuffix)
				mustNotExist(t, dest+sideSuffix)
			}
			if n := len(srv.seen()); n != tt.wantCalls {
				t.Errorf("the server saw %d requests, want %d", n, tt.wantCalls)
			}
			if got := env.clock.Slept(); !reflect.DeepEqual(got, tt.wantWaits) {
				t.Errorf("waits = %v, want %v", got, tt.wantWaits)
			}
		})
	}
}

// A failure after progress starts the count of failures again, so a long
// download over a bad line ends. A server that gives no validator sends
// the file from zero each time. There, only an attempt that gets further
// than every attempt before it is progress, or the download would go round
// without an end.
func TestDownloadCountsFailuresByProgress(t *testing.T) {
	data := testData(200_000, 40)
	const ms = time.Millisecond

	t.Run("each answer adds bytes", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t)
		env.transport.onAnswer(func(_ int, resp *http.Response) { cutAfter(resp, 30_000, nil) })
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}); err != nil {
			t.Fatalf("Download: %v", err)
		}
		mustHold(t, dest, data)
		if n := len(srv.seen()); n != 7 {
			t.Errorf("the server saw %d requests, want 7", n)
		}
		// More failures than the limit, and each wait is the first wait.
		want := []time.Duration{250 * ms, 250 * ms, 250 * ms, 250 * ms, 250 * ms, 250 * ms}
		if got := env.clock.Slept(); !reflect.DeepEqual(got, want) {
			t.Errorf("waits = %v, want %v", got, want)
		}
	})

	t.Run("no validator and cuts at two points in turn", func(t *testing.T) {
		srv := newFileServer(t, data, "")
		env := newTestEnv(t)
		env.transport.onAnswer(func(n int, resp *http.Response) {
			switch {
			case n > 40:
				// The end of the test for a client that never gives up.
			case n%2 == 1:
				cutAfter(resp, 30_000, nil)
			default:
				cutAfter(resp, 60_000, nil)
			}
		})
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
		if err == nil || !strings.Contains(err.Error(), "failures in a row") || !errors.Is(err, errCut) {
			t.Fatalf("Download returned %v, want the end of the tries", err)
		}
		// The second answer got further than the first. No later one got
		// further than the second.
		reqs := srv.seen()
		if len(reqs) != 7 {
			t.Errorf("the server saw %d requests, want 7", len(reqs))
		}
		for i, r := range reqs {
			if got := r.Header.Get("Range"); got != "" {
				t.Errorf("request %d has Range = %q: nothing proves that the file is the same", i+1, got)
			}
		}
		want := []time.Duration{250 * ms, 250 * ms, 500 * ms, time.Second, 2 * time.Second, 4 * time.Second}
		if got := env.clock.Slept(); !reflect.DeepEqual(got, want) {
			t.Errorf("waits = %v, want %v", got, want)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
		mustNotExist(t, dest+sideSuffix)
	})
}

// The same end for a server that has a validator and no ranges: it sends
// the file from zero each time too.
func TestDownloadFromAServerWithoutRangesThatCutsEveryAnswer(t *testing.T) {
	data := testData(200_000, 41)
	srv := newFileServer(t, data, `"v1"`)
	srv.change(func(s *fileServer) { s.noRanges = true })
	env := newTestEnv(t)
	env.transport.onAnswer(func(n int, resp *http.Response) {
		// The limit is the end of the test for a client that never gives up.
		if n <= 40 {
			cutAfter(resp, 30_000, nil)
		}
	})
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
	if err == nil || !strings.Contains(err.Error(), "failures in a row") {
		t.Fatalf("Download returned %v, want the end of the tries", err)
	}
	if n := len(srv.seen()); n != 6 {
		t.Errorf("the server saw %d requests, want 6", n)
	}
	mustNotExist(t, dest)
}

// A connection can fail after the last byte of the file and before its
// end is seen. The file is complete, and a request for the rest of it
// would be refused.
func TestDownloadIsCompleteWhenTheConnectionFailsAfterTheLastByte(t *testing.T) {
	data := testData(90_000, 45)

	t.Run("a whole file", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t)
		env.transport.onAnswer(func(_ int, resp *http.Response) { cutAfter(resp, int64(len(data)), nil) })
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}); err != nil {
			t.Fatalf("Download: %v", err)
		}
		mustHold(t, dest, data)
		if n := len(srv.seen()); n != 1 {
			t.Errorf("the server saw %d requests, want 1", n)
		}
	})

	t.Run("the rest of a file", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}
		interrupt(t, req, 30_000)
		env := newTestEnv(t)
		env.transport.onAnswer(func(_ int, resp *http.Response) { cutAfter(resp, 60_000, nil) })
		if _, err := env.client.Download(context.Background(), req); err != nil {
			t.Fatalf("the second Download: %v", err)
		}
		mustHold(t, dest, data)
		if n := len(srv.seen()); n != 2 {
			t.Errorf("the server saw %d requests, want 2", n)
		}
	})
}

// After the file on the server changed, the bytes of the new file are
// progress from the first one, whatever the part file held before.
func TestDownloadCountsProgressAnewAfterTheFileChanged(t *testing.T) {
	old := testData(300_000, 42)
	next := testData(300_000, 43)
	srv := newFileServer(t, old, `"v1"`)
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}
	interrupt(t, req, 150_000)

	srv.set(next, `"v2"`)
	env := newTestEnv(t)
	env.transport.onAnswer(func(_ int, resp *http.Response) { cutAfter(resp, 20_000, nil) })
	res, err := env.client.Download(context.Background(), req)
	if err != nil {
		t.Fatalf("the second Download: %v", err)
	}
	if res.Resumed != 0 {
		t.Errorf("Resumed = %d, want 0", res.Resumed)
	}
	mustHold(t, dest, next)
	// Fifteen answers of 20,000 bytes, and a first wait after each cut.
	if got := env.clock.Slept(); len(got) != 14 || slices.Max(got) != 250*time.Millisecond {
		t.Errorf("waits = %v, want fourteen first waits", got)
	}
}

// A file that changes with every request never arrives. The download must
// end, and not go round with the server.
func TestDownloadStopsWhenTheFileKeepsChanging(t *testing.T) {
	data := testData(200_000, 44)
	srv := newFileServer(t, data, "")
	srv.setBefore(func(w http.ResponseWriter, r *http.Request, n int) bool {
		w.Header().Set("ETag", fmt.Sprintf(`"v%d"`, n))
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
		return true
	})
	env := newTestEnv(t)
	env.transport.onAnswer(func(n int, resp *http.Response) {
		// The limit is the end of the test for a client that never gives up.
		if n <= 40 {
			cutAfter(resp, 30_000, nil)
		}
	})
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
	if err == nil || !strings.Contains(err.Error(), "started from zero") {
		t.Fatalf("Download returned %v, want an error that says how often the download started again", err)
	}
	// The first request, and one for each start from zero and the one too many.
	if n := len(srv.seen()); n != maxRestarts+2 {
		t.Errorf("the server saw %d requests, want %d", n, maxRestarts+2)
	}
	mustNotExist(t, dest)
}

// endlessBody is the handler of a server that sends far more than any file
// of a test and then stops. A download that does not stop must fail its
// test, not fill the disk.
func endlessBody(chunk []byte) func(http.ResponseWriter, *http.Request, int) bool {
	return func(w http.ResponseWriter, r *http.Request, _ int) bool {
		for sent := 0; sent < 4<<20 && r.Context().Err() == nil; sent += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				break
			}
			w.(http.Flusher).Flush()
		}
		return true
	}
}

// A caller that forgets the size of a file must not fill the disk. So a
// request without a bound is refused before anything is sent.
func TestDownloadRefusesARequestWithoutASizeBound(t *testing.T) {
	chunk := testData(64<<10, 60)
	srv := newFileServer(t, nil, "")
	srv.setBefore(endlessBody(chunk))
	env := newTestEnv(t)
	dest := filepath.Join(t.TempDir(), "catalog.json")
	address := srv.URL + "/catalog.json"

	requests := map[string]DownloadRequest{
		"no check either":          {URL: address, Dest: dest},
		"a hash":                   {URL: address, Dest: dest, SHA256: sumOf(chunk)},
		"a check of the caller":    {URL: address, Dest: dest, Verify: func(context.Context, string) error { return nil }},
		"unverified on purpose":    {URL: address, Dest: dest, Unverified: true},
		"with headers of a caller": {URL: address, Dest: dest, Unverified: true, Header: callerHeaders()},
	}
	for name, req := range requests {
		t.Run(name, func(t *testing.T) {
			_, err := env.client.Download(context.Background(), req)
			if !errors.Is(err, ErrNoSizeBound) {
				t.Fatalf("Download returned %v, want ErrNoSizeBound", err)
			}
			for _, field := range []string{"Size", "MaxSize"} {
				if !strings.Contains(err.Error(), field) {
					t.Errorf("the error %q does not name the field %s", err, field)
				}
			}
		})
	}
	if n := len(srv.seen()); n != 0 {
		t.Errorf("the server saw %d requests, want none", n)
	}
	mustNotExist(t, dest)
	mustNotExist(t, dest+partSuffix)
	mustNotExist(t, dest+sideSuffix)

	// With a bound the request is sent, and the bound holds.
	t.Run("a limit", func(t *testing.T) {
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: address, Dest: dest, MaxSize: 1 << 20, Unverified: true})
		var tooLarge *TooLargeError
		if !errors.As(err, &tooLarge) || tooLarge.Max != 1<<20 {
			t.Fatalf("Download returned %v, want a *TooLargeError", err)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
	})
	t.Run("an exact size", func(t *testing.T) {
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: address, Dest: dest, Size: 100_000, Unverified: true})
		var mismatch *SizeMismatchError
		if !errors.As(err, &mismatch) || mismatch.Want != 100_000 {
			t.Fatalf("Download returned %v, want a *SizeMismatchError", err)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
	})
	if n := len(srv.seen()); n != 2 {
		t.Errorf("the server saw %d requests, want one for each request with a bound", n)
	}
}

// Every download is verified before use. A request that names no check is
// an oversight until the caller says that it is a choice.
func TestDownloadRefusesARequestThatNamesNoCheck(t *testing.T) {
	data := testData(40_000, 61)
	srv := newFileServer(t, data, `"v1"`)
	env := newTestEnv(t)
	dir := t.TempDir()
	base := DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: filepath.Join(dir, "refused.zip"), Size: int64(len(data))}
	passes := func(context.Context, string) error { return nil }

	_, err := env.client.Download(context.Background(), base)
	if !errors.Is(err, ErrNoCheck) {
		t.Fatalf("Download returned %v, want ErrNoCheck", err)
	}
	for _, field := range []string{"SHA256", "Verify", "Unverified"} {
		if !strings.Contains(err.Error(), field) {
			t.Errorf("the error %q does not name the field %s", err, field)
		}
	}

	// A request that says "no check" and names a check says two things.
	for name, change := range map[string]func(*DownloadRequest){
		"unverified with a hash":  func(r *DownloadRequest) { r.Unverified, r.SHA256 = true, sumOf(data) },
		"unverified with a check": func(r *DownloadRequest) { r.Unverified, r.Verify = true, passes },
	} {
		t.Run(name, func(t *testing.T) {
			req := base
			change(&req)
			_, err := env.client.Download(context.Background(), req)
			if err == nil || !strings.Contains(err.Error(), "Unverified") {
				t.Fatalf("Download returned %v, want an error about Unverified", err)
			}
		})
	}
	if n := len(srv.seen()); n != 0 {
		t.Errorf("the server saw %d requests, want none", n)
	}
	mustNotExist(t, base.Dest)
	mustNotExist(t, base.Dest+partSuffix)

	for name, change := range map[string]func(*DownloadRequest){
		"a hash":                func(r *DownloadRequest) { r.SHA256 = sumOf(data) },
		"a check of the caller": func(r *DownloadRequest) { r.Verify = passes },
		"a hash and a check":    func(r *DownloadRequest) { r.SHA256, r.Verify = sumOf(data), passes },
		"unverified on purpose": func(r *DownloadRequest) { r.Unverified = true },
	} {
		t.Run(name, func(t *testing.T) {
			req := base
			req.Dest = filepath.Join(t.TempDir(), "pear-engine.zip")
			change(&req)
			if _, err := env.client.Download(context.Background(), req); err != nil {
				t.Fatalf("Download: %v", err)
			}
			mustHold(t, req.Dest, data)
		})
	}
}

// completePart leaves a part file that holds the whole file: the call gets
// every byte and is stopped before the rename.
func completePart(t *testing.T, req DownloadRequest) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req.Unverified = false
	req.Verify = func(ctx context.Context, _ string) error {
		cancel()
		return ctx.Err()
	}
	if _, err := newTestEnv(t).client.Download(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("the first Download returned %v, want context.Canceled", err)
	}
}

// A part file that is already complete needs no request. The size limit of
// the call must hold for it all the same.
func TestDownloadChecksTheSizeLimitOfACompletePartFile(t *testing.T) {
	data := testData(70_000, 62)
	srv := newFileServer(t, data, `"v1"`)
	dest := filepath.Join(t.TempDir(), "catalog.json")
	address := srv.URL + "/catalog.json"
	completePart(t, DownloadRequest{URL: address, Dest: dest, MaxSize: testMaxSize})
	mustHold(t, dest+partSuffix, data)

	_, err := newTestEnv(t).client.Download(context.Background(), DownloadRequest{URL: address, Dest: dest, MaxSize: 50_000, Unverified: true})
	var tooLarge *TooLargeError
	if !errors.As(err, &tooLarge) || tooLarge.Max != 50_000 {
		t.Fatalf("Download returned %v, want a *TooLargeError", err)
	}
	mustNotExist(t, dest)
	mustNotExist(t, dest+partSuffix)
	mustNotExist(t, dest+sideSuffix)
	// The server is asked again, because its file can be another one now.
	reqs := srv.seen()
	if len(reqs) != 2 || reqs[1].Header.Get("Range") != "" {
		t.Errorf("want a second request for the whole file, got %d requests", len(reqs))
	}

	// A limit that the part file is within needs no request.
	completePart(t, DownloadRequest{URL: address, Dest: dest, MaxSize: testMaxSize})
	res, err := newTestEnv(t).client.Download(context.Background(), DownloadRequest{URL: address, Dest: dest, MaxSize: 70_000, Unverified: true})
	if err != nil || res.Resumed != 70_000 {
		t.Fatalf("Download = %+v, %v, want the part file of the earlier call", res, err)
	}
	mustHold(t, dest, data)
	if n := len(srv.seen()); n != 3 {
		t.Errorf("the server saw %d requests, want 3: the last call needs none", n)
	}
}

// rangeWithoutValidator answers a request for a range as a host does that
// leaves the entity tag and the date out of such an answer. It leaves a
// request for the whole file to the server.
func rangeWithoutValidator(data []byte) func(http.ResponseWriter, *http.Request, int) bool {
	return func(w http.ResponseWriter, r *http.Request, _ int) bool {
		spec := r.Header.Get("Range")
		if spec == "" {
			return false
		}
		var first int
		if _, err := fmt.Sscanf(spec, "bytes=%d-", &first); err != nil || first >= len(data) {
			http.Error(w, "no such range", http.StatusRequestedRangeNotSatisfiable)
			return true
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, len(data)-1, len(data)))
		w.Header().Set("Content-Length", strconv.Itoa(len(data)-first))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(data[first:])
		return true
	}
}

// datedFileServer serves a file with a date of its last change and no
// entity tag, and its ranges without any validator. It returns the date as
// a request names it.
func datedFileServer(t *testing.T, data []byte) (srv *fileServer, date string) {
	t.Helper()
	// A date is a validator only when it is older than the answer.
	changed := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	srv = newFileServer(t, data, "")
	srv.change(func(s *fileServer) {
		s.modTime = changed
		s.before = rangeWithoutValidator(data)
	})
	return srv, changed.UTC().Format(http.TimeFormat)
}

// A host can leave the validator out of an answer with a range. Such an
// answer proves nothing, so a file that nothing checks is fetched whole.
// With a hash or a check of the caller the bytes are taken: the check of
// the whole file decides.
func TestDownloadTakesARangeWithoutAValidatorOnlyWhenTheFileIsChecked(t *testing.T) {
	data := testData(200_000, 63)
	matches := func(_ context.Context, path string) error {
		got, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, data) {
			return errors.New("the file is not the expected one")
		}
		return nil
	}
	checked := map[string]func(*DownloadRequest){
		"a hash":                func(r *DownloadRequest) { r.SHA256 = sumOf(data) },
		"a check of the caller": func(r *DownloadRequest) { r.Verify = matches },
	}
	for name, change := range checked {
		t.Run(name, func(t *testing.T) {
			srv, date := datedFileServer(t, data)
			req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: filepath.Join(t.TempDir(), "pear.gguf"), MaxSize: testMaxSize}
			change(&req)
			interrupt(t, req, 60_000)

			env := newTestEnv(t)
			res, err := env.client.Download(context.Background(), req)
			if err != nil {
				t.Fatalf("the second Download: %v", err)
			}
			if res.Resumed != 60_000 {
				t.Errorf("Resumed = %d, want 60000", res.Resumed)
			}
			mustHold(t, req.Dest, data)
			reqs := srv.seen()
			if len(reqs) != 2 {
				t.Fatalf("the server saw %d requests, want 2", len(reqs))
			}
			if got := reqs[1].Header.Get("Range"); got != "bytes=60000-" {
				t.Errorf("Range = %q, want the rest of the file", got)
			}
			if got := reqs[1].Header.Get("If-Range"); got != date {
				t.Errorf("If-Range = %q, want the date %q that the server gave", got, date)
			}
			if !strings.Contains(env.logs.String(), "the check of the file decides") {
				t.Errorf("the log does not say that the answer gave no proof:\n%s", env.logs.String())
			}
		})
	}

	t.Run("no check", func(t *testing.T) {
		srv, _ := datedFileServer(t, data)
		req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: filepath.Join(t.TempDir(), "pear.gguf"), MaxSize: testMaxSize, Unverified: true}
		interrupt(t, req, 60_000)

		env := newTestEnv(t)
		// The whole file comes in two halves. The call must not ask for a
		// range again: the answer would prove as little as the first.
		env.transport.onAnswer(func(n int, resp *http.Response) {
			if n == 2 {
				cutAfter(resp, 100_000, nil)
			}
		})
		res, err := env.client.Download(context.Background(), req)
		if err != nil {
			t.Fatalf("the second Download: %v", err)
		}
		if res.Resumed != 0 {
			t.Errorf("Resumed = %d, want 0", res.Resumed)
		}
		mustHold(t, req.Dest, data)
		reqs := srv.seen()
		if len(reqs) != 4 {
			t.Fatalf("the server saw %d requests, want 4", len(reqs))
		}
		for i, want := range []string{"", "bytes=60000-", "", ""} {
			if got := reqs[i].Header.Get("Range"); got != want {
				t.Errorf("request %d has Range = %q, want %q", i+1, got, want)
			}
		}
	})
}

// When the check fails after bytes that the server did not prove, the file
// on the server can still be the right one: the bytes on the disk were of
// an older version. So the download starts once more from zero, and only
// then fails.
func TestDownloadStartsOnceFromZeroWhenTheCheckFailsAfterBytesWithoutProof(t *testing.T) {
	old := testData(200_000, 64)
	next := testData(200_000, 65)
	matches := func(want []byte) func(context.Context, string) error {
		return func(_ context.Context, path string) error {
			got, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if !bytes.Equal(got, want) {
				return errors.New("the file is not the expected one")
			}
			return nil
		}
	}
	// publish replaces the file on the server. The date of the file stays,
	// so only the content can tell the two versions apart.
	publish := func(srv *fileServer) {
		srv.change(func(s *fileServer) {
			s.data = next
			s.before = rangeWithoutValidator(next)
		})
	}

	good := map[string]func(*DownloadRequest){
		"a hash":                func(r *DownloadRequest) { r.SHA256 = sumOf(next) },
		"a check of the caller": func(r *DownloadRequest) { r.Verify = matches(next) },
	}
	for name, change := range good {
		t.Run(name, func(t *testing.T) {
			srv, _ := datedFileServer(t, old)
			req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: filepath.Join(t.TempDir(), "pear.gguf"), Size: int64(len(next))}
			change(&req)
			interrupt(t, req, 60_000)
			publish(srv)

			env := newTestEnv(t)
			res, err := env.client.Download(context.Background(), req)
			if err != nil {
				t.Fatalf("the second Download: %v", err)
			}
			if res.Resumed != 0 {
				t.Errorf("Resumed = %d, want 0: the bytes of the first call were dropped", res.Resumed)
			}
			mustHold(t, req.Dest, next)
			reqs := srv.seen()
			if len(reqs) != 3 {
				t.Fatalf("the server saw %d requests, want 3", len(reqs))
			}
			for i, want := range []string{"", "bytes=60000-", ""} {
				if got := reqs[i].Header.Get("Range"); got != want {
					t.Errorf("request %d has Range = %q, want %q", i+1, got, want)
				}
			}
			if !strings.Contains(env.logs.String(), "start once from zero") {
				t.Errorf("the log does not name the second download:\n%s", env.logs.String())
			}
			mustNotExist(t, req.Dest+partSuffix)
			mustNotExist(t, req.Dest+sideSuffix)
		})
	}

	// The file on the server is not the expected one either. The second
	// download is the last.
	bad := map[string]func(*DownloadRequest){
		"a hash":                func(r *DownloadRequest) { r.SHA256 = sumOf(testData(200_000, 66)) },
		"a check of the caller": func(r *DownloadRequest) { r.Verify = matches(testData(200_000, 66)) },
	}
	for name, change := range bad {
		t.Run(name+" that the file on the server fails too", func(t *testing.T) {
			srv, _ := datedFileServer(t, old)
			req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: filepath.Join(t.TempDir(), "pear.gguf"), Size: int64(len(next))}
			change(&req)
			interrupt(t, req, 60_000)
			publish(srv)

			_, err := newTestEnv(t).client.Download(context.Background(), req)
			var mismatch *HashMismatchError
			if req.SHA256 != "" && !errors.As(err, &mismatch) {
				t.Fatalf("the second Download returned %v, want a *HashMismatchError", err)
			}
			if err == nil {
				t.Fatal("the second Download succeeded")
			}
			if n := len(srv.seen()); n != 3 {
				t.Errorf("the server saw %d requests, want 3: one new download and no more", n)
			}
			mustNotExist(t, req.Dest)
			mustNotExist(t, req.Dest+partSuffix)
			mustNotExist(t, req.Dest+sideSuffix)
		})
	}

	// The second download is cut as well, and goes on with bytes that the
	// server does not prove. It is still the last one.
	t.Run("a second download that is cut too", func(t *testing.T) {
		srv, _ := datedFileServer(t, old)
		req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: filepath.Join(t.TempDir(), "pear.gguf"), Size: int64(len(next)), SHA256: sumOf(testData(200_000, 66))}
		interrupt(t, req, 60_000)
		publish(srv)

		env := newTestEnv(t)
		env.transport.onAnswer(func(n int, resp *http.Response) {
			// Every answer with the whole file is cut. The limit ends
			// the test for a client that starts from zero without end.
			if resp.StatusCode == http.StatusOK && n <= 12 {
				cutAfter(resp, 60_000, nil)
			}
		})
		_, err := env.client.Download(context.Background(), req)
		var mismatch *HashMismatchError
		if !errors.As(err, &mismatch) {
			t.Fatalf("the second Download returned %v, want a *HashMismatchError", err)
		}
		var ranges []string
		for _, r := range srv.seen() {
			ranges = append(ranges, r.Header.Get("Range"))
		}
		if want := []string{"", "bytes=60000-", "", "bytes=60000-"}; !slices.Equal(ranges, want) {
			t.Errorf("ranges = %q, want %q", ranges, want)
		}
		mustNotExist(t, req.Dest)
		mustNotExist(t, req.Dest+partSuffix)
		mustNotExist(t, req.Dest+sideSuffix)
	})

	// The side file says that the part file holds bytes without proof. A
	// later call that checks nothing must not go on from them.
	t.Run("a later call without a check", func(t *testing.T) {
		srv, _ := datedFileServer(t, old)
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		checked := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, SHA256: sumOf(next)}
		interrupt(t, checked, 60_000)
		publish(srv)
		// The second call takes bytes without proof and is stopped too.
		interrupt(t, checked, 50_000)
		state := readSide(t, dest)
		if !state.Unproven || state.Synced != 110_000 {
			t.Fatalf("side file = %+v, want 110000 bytes marked as not proven", state)
		}

		unchecked := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}
		res, err := newTestEnv(t).client.Download(context.Background(), unchecked)
		if err != nil {
			t.Fatalf("the third Download: %v", err)
		}
		if res.Resumed != 0 {
			t.Errorf("Resumed = %d, want 0", res.Resumed)
		}
		mustHold(t, dest, next)
		reqs := srv.seen()
		if got := reqs[len(reqs)-1].Header.Get("Range"); len(reqs) != 3 || got != "" {
			t.Errorf("want a third request for the whole file, got %d requests and Range = %q", len(reqs), got)
		}
	})
}

// cappedRanges answers like a host that sends at most limit bytes for a
// range and never states the size of the file.
func cappedRanges(data []byte, limit int) func(http.ResponseWriter, *http.Request, int) bool {
	return func(w http.ResponseWriter, r *http.Request, _ int) bool {
		w.Header().Set("ETag", `"v1"`)
		spec := r.Header.Get("Range")
		if spec == "" {
			// A flush before the body leaves the size out of the answer.
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			_, _ = w.Write(data)
			return true
		}
		var first int
		if _, err := fmt.Sscanf(spec, "bytes=%d-", &first); err != nil || first >= len(data) {
			http.Error(w, "no such range", http.StatusRequestedRangeNotSatisfiable)
			return true
		}
		end := min(first+limit, len(data))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/*", first, end-1))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(data[first:end])
		return true
	}
}

// The end of a range is not the end of the file. A host that caps its
// ranges and does not state the size must not get a cut file accepted.
func TestDownloadFromAHostThatCapsRanges(t *testing.T) {
	data := testData(200_000, 67)
	cutTheFirst := func(env *testEnv) {
		env.transport.onAnswer(func(n int, resp *http.Response) {
			if n == 1 {
				cutAfter(resp, 30_000, nil)
			}
		})
	}

	t.Run("the caller knows the size", func(t *testing.T) {
		srv := newFileServer(t, data, "")
		srv.setBefore(cappedRanges(data, 50_000))
		env := newTestEnv(t)
		cutTheFirst(env)
		var totals []int64
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		_, err := env.client.Download(context.Background(), DownloadRequest{
			URL: srv.URL + "/pear.gguf", Dest: dest, Size: int64(len(data)), Unverified: true,
			Progress: func(_, total int64) { totals = append(totals, total) },
		})
		if err != nil {
			t.Fatalf("Download: %v", err)
		}
		mustHold(t, dest, data)
		var ranges []string
		for _, r := range srv.seen() {
			ranges = append(ranges, r.Header.Get("Range"))
		}
		want := []string{"", "bytes=30000-", "bytes=80000-", "bytes=130000-", "bytes=180000-"}
		if !slices.Equal(ranges, want) {
			t.Errorf("ranges = %q, want %q", ranges, want)
		}
		// One wait, after the cut. A range that ends in order is no failure.
		if slept := env.clock.Slept(); len(slept) != 1 {
			t.Errorf("waits = %v, want one", slept)
		}
		// The server never states the size, so the size of the caller is
		// the total of every report.
		if len(totals) == 0 || slices.Min(totals) != int64(len(data)) || slices.Max(totals) != int64(len(data)) {
			t.Errorf("totals of the progress reports = %v, want the size of the caller in each", totals)
		}
	})

	t.Run("the caller knows a limit only", func(t *testing.T) {
		srv := newFileServer(t, data, "")
		srv.setBefore(cappedRanges(data, 50_000))
		env := newTestEnv(t)
		cutTheFirst(env)
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		res, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
		if err != nil {
			t.Fatalf("Download: %v", err)
		}
		if res.Size != int64(len(data)) {
			t.Errorf("Size = %d, want %d: the end of a range is not the end of the file", res.Size, len(data))
		}
		mustHold(t, dest, data)
		var ranges []string
		for _, r := range srv.seen() {
			ranges = append(ranges, r.Header.Get("Range"))
		}
		if want := []string{"", "bytes=30000-", ""}; !slices.Equal(ranges, want) {
			t.Errorf("ranges = %q, want %q", ranges, want)
		}
	})

	// The whole file is cut again and again. The call asks for no range
	// any more, and it ends when no answer gets further than the one
	// before.
	t.Run("a limit only, and every answer is cut", func(t *testing.T) {
		srv := newFileServer(t, data, "")
		srv.setBefore(cappedRanges(data, 50_000))
		env := newTestEnv(t)
		env.transport.onAnswer(func(n int, resp *http.Response) {
			// The limit is the end of the test for a client that never gives up.
			if n <= 40 {
				cutAfter(resp, 30_000, nil)
			}
		})
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
		if err == nil || !strings.Contains(err.Error(), "failures in a row") {
			t.Fatalf("Download returned %v, want the end of the tries", err)
		}
		reqs := srv.seen()
		for i, r := range reqs {
			if got := r.Header.Get("Range"); (got != "") != (i == 1) {
				t.Errorf("request %d has Range = %q: only the second request asks for a range", i+1, got)
			}
		}
		if len(reqs) != 7 {
			t.Errorf("the server saw %d requests, want 7", len(reqs))
		}
		mustNotExist(t, dest)
	})
}

func TestBackoff(t *testing.T) {
	c := New(Options{})
	tests := []struct {
		failures int
		jitter   float64
		want     time.Duration
	}{
		{1, 0, 250 * time.Millisecond},
		{1, 1, 500 * time.Millisecond},
		{2, 0.5, 750 * time.Millisecond},
		{5, 1, 8 * time.Second},
		{7, 0, 15 * time.Second},
		{7, 1, 30 * time.Second},
		{1000, 1, 30 * time.Second},
	}
	for _, tt := range tests {
		c.jitter = func() float64 { return tt.jitter }
		if got := c.backoff(tt.failures); got != tt.want {
			t.Errorf("backoff(%d) with the random part %v = %v, want %v", tt.failures, tt.jitter, got, tt.want)
		}
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2031, time.March, 4, 5, 6, 7, 0, time.UTC)
	tests := []struct {
		value string
		want  time.Duration
		ok    bool
	}{
		{"", 0, false},
		{"0", 0, true},
		{"120", 2 * time.Minute, true},
		{" 5 ", 5 * time.Second, true},
		{"-1", 0, false},
		{"soon", 0, false},
		{"1.5", 0, false},
		{"99999999999999", 24 * time.Hour, true},
		{"Tue, 04 Mar 2031 05:07:07 GMT", time.Minute, true},
		{"Tue, 04 Mar 2031 05:00:00 GMT", 0, true},
	}
	for _, tt := range tests {
		got, ok := retryAfter(http.Header{"Retry-After": {tt.value}}, now)
		if got != tt.want || ok != tt.ok {
			t.Errorf("retryAfter(%q) = %v, %v, want %v, %v", tt.value, got, ok, tt.want, tt.ok)
		}
	}
}

func TestDownloadCancelDuringTheWaitLeavesNothing(t *testing.T) {
	data := testData(20_000, 15)
	srv := newFileServer(t, data, `"v1"`)
	srv.setBefore(func(w http.ResponseWriter, _ *http.Request, _ int) bool {
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env := newTestEnv(t, func(o *Options) {
		o.Sleep = func(ctx context.Context, _ time.Duration) error {
			cancel()
			return ctx.Err()
		}
	})
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	_, err := env.client.Download(ctx, DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Download returned %v, want context.Canceled", err)
	}
	if n := len(srv.seen()); n != 1 {
		t.Errorf("the server saw %d requests, want 1", n)
	}
	mustNotExist(t, dest)
	mustNotExist(t, dest+partSuffix)
	mustNotExist(t, dest+sideSuffix)
}

func TestDownloadRefusesWhenTheDiskIsTooFull(t *testing.T) {
	data := testData(300_000, 16)
	size := uint64(len(data))
	const margin = 5_000

	t.Run("the caller knows the size", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		disk := diskWith(size + margin - 1)
		env := newTestEnv(t, onDisk(disk, margin))
		dir := t.TempDir()
		dest := filepath.Join(dir, "pear.gguf")
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, Size: int64(size), Unverified: true})
		var noSpace *NoSpaceError
		if !errors.As(err, &noSpace) {
			t.Fatalf("Download returned %v, want a *NoSpaceError", err)
		}
		if want := (&NoSpaceError{Dir: dir, Need: size + margin, Free: size + margin - 1}); *noSpace != *want {
			t.Errorf("error = %+v, want %+v", noSpace, want)
		}
		if n := len(srv.seen()); n != 0 {
			t.Errorf("the server saw %d requests, want none", n)
		}
		if got := disk.asked(); !reflect.DeepEqual(got, []string{dir}) {
			t.Errorf("measured %v, want the folder of the destination once", got)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
	})

	t.Run("the server states the size", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t, onDisk(diskWith(size), margin))
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
		var noSpace *NoSpaceError
		if !errors.As(err, &noSpace) || noSpace.Need != size+margin {
			t.Fatalf("Download returned %v, want a *NoSpaceError for the size of the server and the margin", err)
		}
		if n := len(srv.seen()); n != 1 {
			t.Errorf("the server saw %d requests, want 1", n)
		}
		mustNotExist(t, dest)
		// Not one byte was written.
		mustNotExist(t, dest+partSuffix)
		mustNotExist(t, dest+sideSuffix)
	})

	// While no size is known, the margin alone must be free.
	t.Run("less than the margin is free", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t, onDisk(diskWith(margin-1), margin))
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true})
		var noSpace *NoSpaceError
		if !errors.As(err, &noSpace) || noSpace.Need != margin || noSpace.Free != margin-1 {
			t.Fatalf("Download returned %v, want a *NoSpaceError for the margin", err)
		}
		if n := len(srv.seen()); n != 0 {
			t.Errorf("the server saw %d requests, want none", n)
		}
		mustNotExist(t, dest+partSuffix)
	})

	t.Run("just enough", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		disk := diskWith(size + margin)
		env := newTestEnv(t, onDisk(disk, margin))
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, Size: int64(size), Unverified: true}); err != nil {
			t.Fatalf("Download: %v", err)
		}
		mustHold(t, dest, data)
		// Before the request and before the first byte.
		if n := len(disk.asked()); n != 2 {
			t.Errorf("the free space was measured %d times, want 2", n)
		}
	})

	t.Run("a resume needs room for the rest only", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, Size: int64(size), Unverified: true}
		interrupt(t, req, 200_000)
		env := newTestEnv(t, onDisk(diskWith(100_000+margin), margin))
		if _, err := env.client.Download(context.Background(), req); err != nil {
			t.Fatalf("Download: %v", err)
		}
		mustHold(t, dest, data)

		interrupt(t, DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest + "-2", Size: int64(size), Unverified: true}, 200_000)
		env = newTestEnv(t, onDisk(diskWith(100_000+margin-1), margin))
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest + "-2", Size: int64(size), Unverified: true})
		var noSpace *NoSpaceError
		if !errors.As(err, &noSpace) || noSpace.Need != 100_000+margin {
			t.Fatalf("Download returned %v, want a *NoSpaceError for the rest and the margin", err)
		}
		// The bytes of the earlier call stay for a call with more room.
		if got := readSide(t, dest+"-2").Synced; got != 200_000 {
			t.Errorf("the side file records %d bytes, want 200000", got)
		}
	})

	// Other programs write to the disk while a download runs. So the space
	// is measured again each time the download saves how far it got.
	t.Run("the space runs out in the middle", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		// Before the request, before the first byte, and after each of
		// five pieces there is room. After the sixth piece there is none.
		disk := &fakeDisk{free: func(call int) (uint64, error) {
			if call <= 7 {
				return 1 << 40, nil
			}
			return 10, nil
		}}
		env := newTestEnv(t, onDisk(disk, margin))
		env.client.syncEvery = 0
		env.transport.onAnswer(func(_ int, resp *http.Response) { slowBody(resp, 20_000) })
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}
		_, err := env.client.Download(context.Background(), req)
		var noSpace *NoSpaceError
		if !errors.As(err, &noSpace) {
			t.Fatalf("Download returned %v, want a *NoSpaceError", err)
		}
		if want := (&NoSpaceError{Dir: filepath.Dir(dest), Need: size - 120_000 + margin, Free: 10}); *noSpace != *want {
			t.Errorf("error = %+v, want %+v", noSpace, want)
		}
		if n := len(srv.seen()); n != 1 {
			t.Errorf("the server saw %d requests, want 1: a full disk is not tried again", n)
		}
		if slept := env.clock.Slept(); len(slept) != 0 {
			t.Errorf("waits = %v, want none", slept)
		}
		mustNotExist(t, dest)
		mustHold(t, dest+partSuffix, data[:120_000])
		if got := readSide(t, dest).Synced; got != 120_000 {
			t.Errorf("the side file records %d bytes, want 120000", got)
		}

		// With room again, a later call goes on from there.
		res, err := newTestEnv(t).client.Download(context.Background(), req)
		if err != nil {
			t.Fatalf("the second Download: %v", err)
		}
		if res.Resumed != 120_000 {
			t.Errorf("Resumed = %d, want 120000", res.Resumed)
		}
		mustHold(t, dest, data)
	})

	t.Run("the measurement fails", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		disk := &fakeDisk{free: func(int) (uint64, error) { return 0, errors.New("no such volume") }}
		env := newTestEnv(t, onDisk(disk, margin))
		env.client.syncEvery = 0
		env.transport.onAnswer(func(_ int, resp *http.Response) { slowBody(resp, 20_000) })
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}); err != nil {
			t.Fatalf("Download: %v", err)
		}
		mustHold(t, dest, data)
		// A folder that cannot be measured now cannot be measured a moment
		// later either.
		if n := len(disk.asked()); n != 1 {
			t.Errorf("the free space was measured %d times, want once", n)
		}
		if n := strings.Count(env.logs.String(), "the free space cannot be measured"); n != 1 {
			t.Errorf("the log holds the warning %d times, want once:\n%s", n, env.logs.String())
		}
	})

	t.Run("the system has no answer", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		disk := &fakeDisk{free: func(int) (uint64, error) { return 0, fmt.Errorf("read disk space: %w", winsys.ErrUnsupported) }}
		env := newTestEnv(t, onDisk(disk, margin))
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}); err != nil {
			t.Fatalf("Download: %v", err)
		}
		mustHold(t, dest, data)
		if logs := env.logs.String(); strings.Contains(logs, "level=WARN") {
			t.Errorf("the log holds a warning for a system that has no answer:\n%s", logs)
		}
	})
}

// A server that sends without end must not fill the disk.
func TestDownloadStopsAtTheSizeLimit(t *testing.T) {
	t.Run("the server states a size over the limit", func(t *testing.T) {
		srv := newFileServer(t, testData(50_000, 17), `"v1"`)
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "catalog.json")
		started := 0
		_, err := env.client.Download(context.Background(), DownloadRequest{
			URL: srv.URL + "/catalog.json", Dest: dest, MaxSize: 49_999, Unverified: true,
			Progress: func(int64, int64) { started++ },
		})
		var tooLarge *TooLargeError
		if !errors.As(err, &tooLarge) || tooLarge.Max != 49_999 {
			t.Fatalf("Download returned %v, want a *TooLargeError", err)
		}
		// The size in the answer is enough: no byte of the body is read.
		if started != 0 {
			t.Errorf("the body was started: Progress was called %d times", started)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
		mustNotExist(t, dest+sideSuffix)
	})

	t.Run("the server states no size and sends far more than the limit", func(t *testing.T) {
		chunk := testData(64<<10, 18)
		srv := newFileServer(t, nil, "")
		srv.setBefore(func(w http.ResponseWriter, r *http.Request, _ int) bool {
			// Four times the limit, and then an end: a download that
			// does not stop must fail this test, not fill the disk.
			for sent := 0; sent < 4<<20 && r.Context().Err() == nil; sent += len(chunk) {
				if _, err := w.Write(chunk); err != nil {
					break
				}
				w.(http.Flusher).Flush()
			}
			return true
		})
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "catalog.json")
		_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/catalog.json", Dest: dest, MaxSize: 1 << 20, Unverified: true})
		var tooLarge *TooLargeError
		if !errors.As(err, &tooLarge) {
			t.Fatalf("Download returned %v, want a *TooLargeError", err)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
		mustNotExist(t, dest+sideSuffix)
		if n := len(srv.seen()); n != 1 {
			t.Errorf("the server saw %d requests, want 1", n)
		}
	})

	t.Run("a file at the limit passes", func(t *testing.T) {
		data := testData(50_000, 19)
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "catalog.json")
		if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/catalog.json", Dest: dest, MaxSize: 50_000, Unverified: true}); err != nil {
			t.Fatalf("Download: %v", err)
		}
		mustHold(t, dest, data)
	})
}

func TestDownloadVerify(t *testing.T) {
	data := testData(90_000, 20)

	t.Run("the check sees the whole file before it has its final name", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "pear-engine.zip")
		called := 0
		_, err := env.client.Download(context.Background(), DownloadRequest{
			URL:  srv.URL + "/pear-engine.zip",
			Dest: dest,
			Verify: func(_ context.Context, path string) error {
				called++
				if path == dest {
					t.Errorf("the check got the destination itself")
				}
				mustHold(t, path, data)
				mustNotExist(t, dest)
				return nil
			},
			MaxSize: testMaxSize,
		})
		if err != nil {
			t.Fatalf("Download: %v", err)
		}
		if called != 1 {
			t.Errorf("the check ran %d times, want once", called)
		}
		mustHold(t, dest, data)
	})

	t.Run("a refused file leaves nothing", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "pear-engine.zip")
		refused := errors.New("the publisher did not sign this")
		_, err := env.client.Download(context.Background(), DownloadRequest{
			URL:     srv.URL + "/pear-engine.zip",
			Dest:    dest,
			Verify:  func(context.Context, string) error { return refused },
			MaxSize: testMaxSize,
		})
		if !errors.Is(err, refused) {
			t.Fatalf("Download returned %v, want the error of the check", err)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
		mustNotExist(t, dest+sideSuffix)
	})
}

func TestDownloadBadSignatureLeavesNoFile(t *testing.T) {
	data := testData(90_000, 21)
	signer := newTestSigner(t)
	key := signer.publicKey()
	good := signer.prehashed(data, "file:pear-engine.zip").text()
	forged := signer.prehashed(testData(90_000, 22), "file:pear-engine.zip").text()

	download := func(t *testing.T, signature []byte) (string, error) {
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "pear-engine.zip")
		_, err := env.client.Download(context.Background(), DownloadRequest{
			URL:  srv.URL + "/pear-engine.zip",
			Dest: dest,
			Verify: func(_ context.Context, path string) error {
				file, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				_, err = VerifyMinisign(key, file, signature)
				return err
			},
			MaxSize: testMaxSize,
		})
		return dest, err
	}

	t.Run("the signature of another file", func(t *testing.T) {
		dest, err := download(t, forged)
		if !errors.Is(err, ErrBadSignature) {
			t.Fatalf("Download returned %v, want ErrBadSignature", err)
		}
		mustNotExist(t, dest)
		mustNotExist(t, dest+partSuffix)
		mustNotExist(t, dest+sideSuffix)
	})

	t.Run("the signature of this file", func(t *testing.T) {
		dest, err := download(t, good)
		if err != nil {
			t.Fatalf("Download: %v", err)
		}
		mustHold(t, dest, data)
	})
}

func TestDownloadToOneDestinationRunsOnce(t *testing.T) {
	data := testData(40_000, 23)
	srv := newFileServer(t, data, `"v1"`)
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	t.Cleanup(free)
	srv.setBefore(func(_ http.ResponseWriter, _ *http.Request, n int) bool {
		if n == 1 {
			close(started)
			<-release
		}
		return false
	})
	env := newTestEnv(t)
	dir := t.TempDir()
	dest := filepath.Join(dir, "pear.gguf")
	req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}

	first := make(chan error, 1)
	go func() {
		_, err := env.client.Download(context.Background(), req)
		first <- err
	}()
	<-started

	// The same file under another spelling of its path.
	t.Chdir(dir)
	second := req
	second.Dest = "pear.gguf"
	if _, err := env.client.Download(context.Background(), second); !errors.Is(err, ErrDownloadRunning) {
		t.Errorf("the second Download returned %v, want ErrDownloadRunning", err)
	}
	// Another destination is free.
	other := req
	other.Dest = filepath.Join(dir, "other.gguf")
	if _, err := env.client.Download(context.Background(), other); err != nil {
		t.Errorf("a Download to another destination: %v", err)
	}

	free()
	if err := <-first; err != nil {
		t.Fatalf("the first Download: %v", err)
	}
	mustHold(t, dest, data)
	if _, err := env.client.Download(context.Background(), req); err != nil {
		t.Errorf("a Download after the first one ended: %v", err)
	}
}

func TestDownloadFinishesACompletePartWithoutARequest(t *testing.T) {
	data := testData(70_000, 24)
	srv := newFileServer(t, data, "")
	dest := filepath.Join(t.TempDir(), "pear-engine.zip")
	req := DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}

	// The first call gets every byte and is stopped during the last check.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := req
	first.Verify = func(ctx context.Context, _ string) error {
		cancel()
		return ctx.Err()
	}
	if _, err := newTestEnv(t).client.Download(ctx, first); !errors.Is(err, context.Canceled) {
		t.Fatalf("the first Download returned %v, want context.Canceled", err)
	}
	mustNotExist(t, dest)
	mustHold(t, dest+partSuffix, data)

	res, err := newTestEnv(t).client.Download(context.Background(), req)
	if err != nil {
		t.Fatalf("the second Download: %v", err)
	}
	if res.Resumed != int64(len(data)) || res.SHA256 != sumOf(data) {
		t.Errorf("result = %+v", res)
	}
	mustHold(t, dest, data)
	mustNotExist(t, dest+partSuffix)
	mustNotExist(t, dest+sideSuffix)
	if n := len(srv.seen()); n != 1 {
		t.Errorf("the server saw %d requests, want 1", n)
	}
}

// A complete part file of an older version is no reason to report a wrong
// hash: the server has the right file.
func TestDownloadDropsACompletePartOfAnotherVersion(t *testing.T) {
	old := testData(70_000, 25)
	srv := newFileServer(t, old, `"v1"`)
	dest := filepath.Join(t.TempDir(), "pear-engine.zip")
	req := DownloadRequest{URL: srv.URL + "/pear-engine.zip", Dest: dest, MaxSize: testMaxSize}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := req
	first.Verify = func(ctx context.Context, _ string) error {
		cancel()
		return ctx.Err()
	}
	if _, err := newTestEnv(t).client.Download(ctx, first); !errors.Is(err, context.Canceled) {
		t.Fatalf("the first Download returned %v, want context.Canceled", err)
	}
	mustHold(t, dest+partSuffix, old)

	next := testData(80_000, 26)
	srv.set(next, `"v2"`)
	req.SHA256 = sumOf(next)
	res, err := newTestEnv(t).client.Download(context.Background(), req)
	if err != nil {
		t.Fatalf("the second Download: %v", err)
	}
	if res.Resumed != 0 {
		t.Errorf("Resumed = %d, want 0", res.Resumed)
	}
	mustHold(t, dest, next)
	reqs := srv.seen()
	if len(reqs) != 2 || reqs[1].Header.Get("Range") != "" {
		t.Errorf("want a second request for the whole file, got %d requests", len(reqs))
	}
}

// After a crash or a power cut, the part file can be longer than what was
// flushed, and its end can hold bytes that were never written. The download
// goes on from the last flush.
func TestDownloadGoesOnFromTheLastFlushAfterACrash(t *testing.T) {
	data := testData(300_000, 27)
	srv := newFileServer(t, data, `"v1"`)
	dir := t.TempDir()
	dest := filepath.Join(dir, "pear.gguf")
	crashed := filepath.Join(t.TempDir(), "pear.gguf")
	req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}

	env := newTestEnv(t)
	// Every reading of the clock is a second later, so the download
	// flushes after every few writes.
	env.clock.SetStep(time.Second)
	env.transport.onAnswer(func(n int, resp *http.Response) {
		if n != 1 {
			return
		}
		// Keep the files as a crash at this moment leaves them.
		snapshot := func() {
			part, err := os.ReadFile(dest + partSuffix)
			if err != nil {
				t.Errorf("read the part file: %v", err)
			}
			side, err := os.ReadFile(dest + sideSuffix)
			if err != nil {
				t.Errorf("read the side file: %v", err)
			}
			torn := slices.Concat(part, make([]byte, 7_000))
			if err := os.WriteFile(crashed+partSuffix, torn, 0o600); err != nil {
				t.Error(err)
			}
			if err := os.WriteFile(crashed+sideSuffix, side, 0o600); err != nil {
				t.Error(err)
			}
		}
		resp.Body = &cutBody{ReadCloser: resp.Body, left: 100_000, chunk: 10_000, then: snapshot}
	})
	if _, err := env.client.Download(context.Background(), req); err != nil {
		t.Fatalf("Download: %v", err)
	}
	mustHold(t, dest, data)

	state := readSide(t, crashed)
	if state.Synced <= 0 || state.Synced > 100_000 || state.Synced%10_000 != 0 {
		t.Fatalf("the side file says that %d bytes are safe, want a count of whole writes up to 100000", state.Synced)
	}
	before := len(srv.seen())

	req.Dest = crashed
	res, err := newTestEnv(t).client.Download(context.Background(), req)
	if err != nil {
		t.Fatalf("Download after the crash: %v", err)
	}
	if res.Resumed != state.Synced {
		t.Errorf("Resumed = %d, want the %d bytes that were flushed", res.Resumed, state.Synced)
	}
	mustHold(t, crashed, data)
	reqs := srv.seen()[before:]
	if len(reqs) != 1 {
		t.Fatalf("the server saw %d requests after the crash, want 1", len(reqs))
	}
	if got, want := reqs[0].Header.Get("Range"), "bytes="+strconv.FormatInt(state.Synced, 10)+"-"; got != want {
		t.Errorf("Range = %q, want %q", got, want)
	}
}

func TestDownloadValidators(t *testing.T) {
	data := testData(200_000, 28)
	hour := time.Now().Add(-time.Hour).Truncate(time.Second)
	tests := []struct {
		name    string
		etag    string
		modTime time.Time
		// wantIfRange is the If-Range header of the second request, or
		// empty when the second request must ask for the whole file.
		wantIfRange string
	}{
		{"a strong entity tag", `"v1"`, time.Time{}, `"v1"`},
		{"an entity tag wins over the date", `"v1"`, hour, `"v1"`},
		{"a weak entity tag", `W/"v1"`, time.Time{}, ""},
		{"no validator", "", time.Time{}, ""},
		{"a date of the last change that is old", "", hour, hour.UTC().Format(http.TimeFormat)},
		// A file that changed in the second of the answer can change again
		// in that second and keep its date.
		{"a date of the last change that is not older than the answer", "", time.Now().Add(time.Hour), ""},
		{"a weak entity tag and an old date", `W/"v1"`, hour, hour.UTC().Format(http.TimeFormat)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFileServer(t, data, tt.etag)
			srv.change(func(s *fileServer) { s.modTime = tt.modTime })
			env := newTestEnv(t)
			env.transport.onAnswer(func(n int, resp *http.Response) {
				if n == 1 {
					cutAfter(resp, 80_000, nil)
				}
			})
			dest := filepath.Join(t.TempDir(), "pear.gguf")
			if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}); err != nil {
				t.Fatalf("Download: %v", err)
			}
			mustHold(t, dest, data)
			reqs := srv.seen()
			if len(reqs) != 2 {
				t.Fatalf("the server saw %d requests, want 2", len(reqs))
			}
			if got := reqs[1].Header.Get("If-Range"); got != tt.wantIfRange {
				t.Errorf("If-Range = %q, want %q", got, tt.wantIfRange)
			}
			wantRange := ""
			if tt.wantIfRange != "" {
				wantRange = "bytes=80000-"
			}
			if got := reqs[1].Header.Get("Range"); got != wantRange {
				t.Errorf("Range = %q, want %q", got, wantRange)
			}
		})
	}
}

func TestDownloadRefusesACodedBody(t *testing.T) {
	srv := newFileServer(t, nil, "")
	srv.setBefore(func(w http.ResponseWriter, _ *http.Request, _ int) bool {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write([]byte("bytes that are not the file"))
		return true
	})
	env := newTestEnv(t)
	dest := filepath.Join(t.TempDir(), "catalog.json")
	_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/catalog.json", Dest: dest, MaxSize: testMaxSize, Unverified: true})
	if err == nil || !strings.Contains(err.Error(), "content coding") {
		t.Fatalf("Download returned %v, want an error about the content coding", err)
	}
	mustNotExist(t, dest)
	mustNotExist(t, dest+partSuffix)
	if n := len(srv.seen()); n != 1 {
		t.Errorf("the server saw %d requests, want 1", n)
	}
}

func TestDownloadProgress(t *testing.T) {
	data := testData(300_000, 29)

	t.Run("at most a few times a second", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t)
		// Every reading of the clock is 100 ms later, and the body comes
		// in 30 pieces.
		env.clock.SetStep(100 * time.Millisecond)
		env.transport.onAnswer(func(_ int, resp *http.Response) {
			resp.Body = &cutBody{ReadCloser: resp.Body, left: math.MaxInt64, chunk: 10_000}
		})
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		var reports [][2]int64
		_, err := env.client.Download(context.Background(), DownloadRequest{
			URL:        srv.URL + "/pear.gguf",
			Dest:       dest,
			Progress:   func(done, total int64) { reports = append(reports, [2]int64{done, total}) },
			MaxSize:    testMaxSize,
			Unverified: true,
		})
		if err != nil {
			t.Fatalf("Download: %v", err)
		}
		size := int64(len(data))
		if len(reports) < 3 || len(reports) > 20 {
			t.Fatalf("%d progress reports for 30 writes, want some and not one for each write: %v", len(reports), reports)
		}
		if reports[0] != [2]int64{0, size} || reports[len(reports)-1] != [2]int64{size, size} {
			t.Errorf("first and last report = %v and %v", reports[0], reports[len(reports)-1])
		}
		for i := 1; i < len(reports); i++ {
			if reports[i][0] < reports[i-1][0] || reports[i][1] != size {
				t.Errorf("report %d = %v after %v", i, reports[i], reports[i-1])
			}
		}
	})

	t.Run("the size is not known until the end", func(t *testing.T) {
		srv := newFileServer(t, data, "")
		srv.setBefore(func(w http.ResponseWriter, _ *http.Request, _ int) bool {
			_, _ = w.Write(data[:100_000])
			w.(http.Flusher).Flush()
			_, _ = w.Write(data[100_000:])
			return true
		})
		env := newTestEnv(t)
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		var reports [][2]int64
		_, err := env.client.Download(context.Background(), DownloadRequest{
			URL:        srv.URL + "/pear.gguf",
			Dest:       dest,
			Progress:   func(done, total int64) { reports = append(reports, [2]int64{done, total}) },
			MaxSize:    testMaxSize,
			Unverified: true,
		})
		if err != nil {
			t.Fatalf("Download: %v", err)
		}
		size := int64(len(data))
		if want := [][2]int64{{0, -1}, {size, size}}; !reflect.DeepEqual(reports, want) {
			t.Errorf("progress reports = %v, want %v", reports, want)
		}
		mustHold(t, dest, data)
	})

	t.Run("a resume starts at the bytes of the earlier call", func(t *testing.T) {
		srv := newFileServer(t, data, `"v1"`)
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}
		interrupt(t, req, 120_000)
		var reports [][2]int64
		req.Progress = func(done, total int64) { reports = append(reports, [2]int64{done, total}) }
		if _, err := newTestEnv(t).client.Download(context.Background(), req); err != nil {
			t.Fatalf("Download: %v", err)
		}
		size := int64(len(data))
		if want := [][2]int64{{120_000, size}, {size, size}}; !reflect.DeepEqual(reports, want) {
			t.Errorf("progress reports = %v, want %v", reports, want)
		}
	})
}

func TestDownloadSideFile(t *testing.T) {
	data := testData(200_000, 30)
	srv := newFileServer(t, data, `"v1"`)
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	address := srv.URL + "/pear.gguf?download=1&token=query-secret-5f1c"
	interrupt(t, DownloadRequest{URL: address, Dest: dest, MaxSize: testMaxSize, Unverified: true}, 50_000)

	raw, err := os.ReadFile(dest + sideSuffix)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "query-secret") {
		t.Errorf("the side file holds the query string of the address:\n%s", raw)
	}
	want := partState{
		URL:       srv.URL + "/pear.gguf",
		URLSHA256: sumOf([]byte(address)),
		ETag:      `"v1"`,
		Size:      int64(len(data)),
		Synced:    50_000,
	}
	if got := readSide(t, dest); got != want {
		t.Errorf("side file = %+v, want %+v", got, want)
	}
}

// A part file belongs to one address. Another address with the same
// destination must not go on from it, even on the same server and with the
// same entity tag.
func TestDownloadDoesNotGoOnFromAnotherAddress(t *testing.T) {
	first := testData(200_000, 31)
	srv := newFileServer(t, first, `"same"`)
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	interrupt(t, DownloadRequest{URL: srv.URL + "/pear.gguf?revision=1", Dest: dest, MaxSize: testMaxSize, Unverified: true}, 50_000)

	second := testData(200_000, 32)
	srv.set(second, `"same"`)
	env := newTestEnv(t)
	res, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf?revision=2", Dest: dest, MaxSize: testMaxSize, Unverified: true})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if res.Resumed != 0 {
		t.Errorf("Resumed = %d, want 0", res.Resumed)
	}
	mustHold(t, dest, second)
	reqs := srv.seen()
	if got := reqs[len(reqs)-1].Header.Get("Range"); got != "" {
		t.Errorf("the request for the second address has the Range %q", got)
	}
}

// The side file is data from the disk. Whatever it holds, the download
// ends with the right file.
func TestDownloadDoesNotTrustABrokenSideFile(t *testing.T) {
	data := testData(120_000, 33)
	tests := []struct {
		name string
		// side makes the content of the side file from a good state.
		side func(state partState) string
		// wantResumed is true when the side file is good enough to go on.
		wantResumed bool
	}{
		{"a good side file", marshal, true},
		{"not JSON", func(partState) string { return "{not json" }, false},
		{"empty", func(partState) string { return "" }, false},
		{"more bytes than the part file holds", func(s partState) string { s.Synced = 60_000; return marshal(s) }, false},
		{"a negative count", func(s partState) string { s.Synced = -5; return marshal(s) }, false},
		{"more bytes than the file has", func(s partState) string { s.Size = 10_000; return marshal(s) }, false},
		{"the hash of another address", func(s partState) string { s.URLSHA256 = sumOf([]byte("x")); return marshal(s) }, false},
		{"an entity tag without quotes", func(s partState) string { s.ETag = "v1"; return marshal(s) }, false},
		{"an entity tag with a line break", func(s partState) string { s.ETag = "\"v1\r\nX-Evil: 1\""; return marshal(s) }, false},
		{"a weak entity tag", func(s partState) string { s.ETag = `W/"v1"`; return marshal(s) }, false},
		{"no validator", func(s partState) string { s.ETag = ""; return marshal(s) }, false},
		{"a date that is none", func(s partState) string { s.ETag, s.LastModified = "", "yesterday"; return marshal(s) }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFileServer(t, data, `"v1"`)
			dest := filepath.Join(t.TempDir(), "pear.gguf")
			req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}
			interrupt(t, req, 40_000)
			if err := os.WriteFile(dest+sideSuffix, []byte(tt.side(readSide(t, dest))), 0o600); err != nil {
				t.Fatal(err)
			}

			res, err := newTestEnv(t).client.Download(context.Background(), req)
			if err != nil {
				t.Fatalf("Download: %v", err)
			}
			mustHold(t, dest, data)
			if resumed := res.Resumed > 0; resumed != tt.wantResumed {
				t.Errorf("Resumed = %d, want resumed = %v", res.Resumed, tt.wantResumed)
			}
			reqs := srv.seen()
			if ranged := reqs[len(reqs)-1].Header.Get("Range") != ""; ranged != tt.wantResumed {
				t.Errorf("the last request has the Range %q", reqs[len(reqs)-1].Header.Get("Range"))
			}
		})
	}
}

// unreadSide returns a side-file reader that fails as a file does when another
// program holds it. The error names the path, as the reader of the store does.
func unreadSide(path string) func(string, any) error {
	return func(string, any) error {
		return fmt.Errorf("read JSON file: %w", &fs.PathError{Op: "open", Path: path, Err: errors.New("the file is held by another program")})
	}
}

// readBytes returns the bytes of the file at path.
func readBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// An unread side file keeps the part file. The call stops before it changes
// anything, and a later call goes on from the same byte.
func TestAnUnreadSideFileKeepsThePartFile(t *testing.T) {
	data := testData(120_000, 41)
	srv := newFileServer(t, data, `"v1"`)
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}
	interrupt(t, req, 40_000)
	wantOffset := readSide(t, dest).Synced
	wantPart, wantSide := readBytes(t, dest+partSuffix), readBytes(t, dest+sideSuffix)
	before := len(srv.seen())

	env := newTestEnv(t)
	realRead := env.client.readSide
	env.client.readSide = unreadSide(dest + sideSuffix)
	_, err := env.client.Download(context.Background(), req)
	if !errors.Is(err, ErrResumeUnknown) {
		t.Fatalf("Download = %v, want ErrResumeUnknown", err)
	}
	if n := len(srv.seen()) - before; n != 0 {
		t.Errorf("the server got %d requests, want none", n)
	}
	if got := readBytes(t, dest+partSuffix); !bytes.Equal(got, wantPart) {
		t.Errorf("the part file changed: %d bytes, want the %d bytes of before", len(got), len(wantPart))
	}
	if got := readBytes(t, dest+sideSuffix); !bytes.Equal(got, wantSide) {
		t.Errorf("the side file changed: %q, want %q", got, wantSide)
	}

	// The side file can be read again: the call goes on from the same byte.
	env.client.readSide = realRead
	if _, err := env.client.Download(context.Background(), req); err != nil {
		t.Fatalf("Download after the read works: %v", err)
	}
	mustHold(t, dest, data)
	reqs := srv.seen()
	if got, want := reqs[len(reqs)-1].Header.Get("Range"), fmt.Sprintf("bytes=%d-", wantOffset); got != want {
		t.Errorf("Range of the last request = %q, want %q", got, want)
	}
}

// Without part bytes there is nothing to keep, so an unread side file does
// not stop the download: it starts from zero.
func TestAnUnreadSideFileWithoutPartBytesStartsFromZero(t *testing.T) {
	data := testData(120_000, 42)
	tests := []struct {
		name string
		// empty makes the part file of the interrupted call.
		empty func(part string)
	}{
		{"no part file", func(part string) { _ = os.Remove(part) }},
		{"an empty part file", func(part string) {
			if err := os.WriteFile(part, nil, 0o600); err != nil {
				panic(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFileServer(t, data, `"v1"`)
			dest := filepath.Join(t.TempDir(), "pear.gguf")
			req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}
			interrupt(t, req, 40_000)
			tt.empty(dest + partSuffix)

			env := newTestEnv(t)
			env.client.readSide = unreadSide(dest + sideSuffix)
			if _, err := env.client.Download(context.Background(), req); err != nil {
				t.Fatalf("Download: %v", err)
			}
			mustHold(t, dest, data)
			reqs := srv.seen()
			if got := reqs[len(reqs)-1].Header.Get("Range"); got != "" {
				t.Errorf("Range of the last request = %q, want none", got)
			}
		})
	}
}

// The error and the log of an unread side file name no folder.
func TestTheErrorOfAnUnreadSideFileHoldsNoPath(t *testing.T) {
	data := testData(120_000, 43)
	srv := newFileServer(t, data, `"v1"`)
	dir := t.TempDir()
	dest := filepath.Join(dir, "pear.gguf")
	req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}
	interrupt(t, req, 40_000)

	var logs bytes.Buffer
	env := newTestEnv(t, func(o *Options) { o.Logger = slog.New(slog.NewTextHandler(&logs, nil)) })
	env.client.readSide = unreadSide(dest + sideSuffix)
	_, err := env.client.Download(context.Background(), req)
	if !errors.Is(err, ErrResumeUnknown) {
		t.Fatalf("Download = %v, want ErrResumeUnknown", err)
	}
	if strings.Contains(err.Error(), dir) {
		t.Errorf("the error holds the folder: %q", err)
	}
	if logs.Len() == 0 {
		t.Error("no log record says that the side file cannot be read")
	}
	if strings.Contains(logs.String(), dir) {
		t.Errorf("the log holds the folder: %q", logs.String())
	}
}

// A folder in the place of the side file cannot be read by the real reader.
// The call stops with ErrResumeUnknown, asks the server for nothing, and
// leaves the part file as it was.
func TestASideFolderKeepsThePartFile(t *testing.T) {
	data := testData(120_000, 45)
	srv := newFileServer(t, data, `"v1"`)
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}
	interrupt(t, req, 40_000)
	side := dest + sideSuffix
	if err := os.Remove(side); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(side, 0o700); err != nil {
		t.Fatal(err)
	}
	wantPart := readBytes(t, dest+partSuffix)
	before := len(srv.seen())

	_, err := newTestEnv(t).client.Download(context.Background(), req)
	if !errors.Is(err, ErrResumeUnknown) {
		t.Fatalf("Download = %v, want ErrResumeUnknown", err)
	}
	if n := len(srv.seen()) - before; n != 0 {
		t.Errorf("the server got %d requests, want none", n)
	}
	if got := readBytes(t, dest+partSuffix); !bytes.Equal(got, wantPart) {
		t.Errorf("the part file changed: %d bytes, want the %d bytes of before", len(got), len(wantPart))
	}
}

func marshal(state partState) string {
	data, err := json.Marshal(state)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func TestDownloadRefusesBadRequests(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "pear.gguf")
	good := "https://downloads.example/pear.gguf"
	tests := []struct {
		name     string
		req      DownloadRequest
		insecure bool
	}{
		{"no address", DownloadRequest{Dest: dest, MaxSize: testMaxSize, Unverified: true}, true},
		{"http to another machine", DownloadRequest{URL: "http://downloads.example/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}, true},
		{"http to a name for this machine", DownloadRequest{URL: "http://localhost:9/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}, true},
		{"a file address", DownloadRequest{URL: "file:///pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}, true},
		{"a user name in the address", DownloadRequest{URL: "https://user:password-1f@downloads.example/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}, true},
		{"an address that cannot be read", DownloadRequest{URL: "https://downloads.example/%zz?token=query-secret", Dest: dest, MaxSize: testMaxSize, Unverified: true}, false},
		{"no destination", DownloadRequest{URL: good, MaxSize: testMaxSize, Unverified: true}, false},
		{"a hash that is too short", DownloadRequest{URL: good, Dest: dest, SHA256: "abc123", MaxSize: testMaxSize}, false},
		{"a hash that is not hexadecimal", DownloadRequest{URL: good, Dest: dest, SHA256: strings.Repeat("z", 64), MaxSize: testMaxSize}, false},
		{"a negative size", DownloadRequest{URL: good, Dest: dest, Size: -1, Unverified: true}, false},
		{"a negative size limit", DownloadRequest{URL: good, Dest: dest, MaxSize: -1, Unverified: true}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The transport of the test fails the test on any request.
			env := newTestEnv(t)
			_, err := env.client.Download(context.Background(), tt.req)
			if err == nil {
				t.Fatal("Download succeeded")
			}
			if got := errors.Is(err, ErrInsecureURL); got != tt.insecure {
				t.Errorf("errors.Is(%v, ErrInsecureURL) = %v, want %v", err, got, tt.insecure)
			}
			for _, secret := range []string{"password-1f", "query-secret"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error %q holds a secret of the address", err)
				}
			}
			entries, readErr := os.ReadDir(dir)
			if readErr != nil || len(entries) != 0 {
				t.Errorf("the folder holds %d files after a refused request", len(entries))
			}
		})
	}
}

func TestDownloadNeedsTheFolderOfTheDestination(t *testing.T) {
	data := testData(1_000, 34)
	srv := newFileServer(t, data, `"v1"`)
	env := newTestEnv(t)
	missing := filepath.Join(t.TempDir(), "missing")
	_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: filepath.Join(missing, "pear.gguf"), MaxSize: testMaxSize, Unverified: true})
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Download returned %v, want an error for the missing folder", err)
	}
	mustNotExist(t, missing)
	if n := len(srv.seen()); n != 0 {
		t.Errorf("the server saw %d requests, want none", n)
	}
}

// The package decides how much of the file it asks for. A Range header of
// the caller would make a part of the file look like all of it.
func TestDownloadOwnsItsRequestHeaders(t *testing.T) {
	data := testData(30_000, 35)
	srv := newFileServer(t, data, `"v1"`)
	env := newTestEnv(t)
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	header := http.Header{}
	header.Set("Range", "bytes=100-200")
	header.Set("If-Range", `"v0"`)
	header.Set("Accept-Encoding", "gzip")
	header.Set("User-Agent", "another-agent")
	header.Set("X-Pear-Key", "value-of-the-caller")
	_, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, Header: header, MaxSize: testMaxSize, Unverified: true})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	mustHold(t, dest, data)
	want := http.Header{
		"User-Agent":      {testUserAgent},
		"Accept-Encoding": {"identity"},
		"X-Pear-Key":      {"value-of-the-caller"},
	}
	if got := srv.seen()[0].Header; !reflect.DeepEqual(got, want) {
		t.Errorf("request headers = %v, want %v", got, want)
	}
	if header.Get("Range") == "" {
		t.Error("Download changed the header map of the caller")
	}
}

// The watchdog for a body that stalls is a timer of the time package, and
// this test waits for it in real time. The clock of Options has Now and
// Sleep only. A watchdog on Sleep would need a goroutine for each read, and
// the Sleep of a test returns at once, so every read of every test would
// count as a stall. A watchdog that a test can fire needs a timer in
// Options, and a fake of it in every test that reads a body.
func TestDownloadTriesAgainWhenTheBodyStalls(t *testing.T) {
	data := testData(100_000, 36)
	srv := newFileServer(t, data, `"v1"`)
	srv.setBefore(func(w http.ResponseWriter, r *http.Request, n int) bool {
		if n != 1 {
			return false
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		_, _ = w.Write(data[:1_000])
		w.(http.Flusher).Flush()
		// Send nothing more until the client gives up. The limit ends the
		// test when the client never does.
		select {
		case <-r.Context().Done():
		case <-time.After(30 * time.Second):
		}
		return true
	})
	env := newTestEnv(t)
	env.client.stallTimeout = 200 * time.Millisecond
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}); err != nil {
		t.Fatalf("Download: %v", err)
	}
	mustHold(t, dest, data)
	// A slow machine can stall once more by itself, so this is a lower
	// bound.
	if n := len(srv.seen()); n < 2 {
		t.Errorf("the server saw %d requests, want a second one after the stall", n)
	}
	if !strings.Contains(env.logs.String(), "the server stopped sending") {
		t.Errorf("the log does not name the stall:\n%s", env.logs.String())
	}
}

func TestParseContentRange(t *testing.T) {
	tests := []struct {
		value string
		first int64
		size  int64
		ok    bool
	}{
		{"bytes 0-99/100", 0, 100, true},
		{"bytes 40-99/100", 40, 100, true},
		{"bytes 40-99/*", 40, -1, true},
		{"bytes 99-99/100", 99, 100, true},
		{"", 0, 0, false},
		{"bytes */100", 0, 0, false},
		{"bytes 40-99", 0, 0, false},
		{"bytes 40/100", 0, 0, false},
		{"bytes 99-40/100", 0, 0, false},
		{"bytes 40-100/100", 0, 0, false},
		{"bytes -40-99/100", 0, 0, false},
		{"bytes 40-99/1e3", 0, 0, false},
		{"bytes +40-99/100", 0, 0, false},
		{"bytes 40 - 99/100", 0, 0, false},
		{"items 40-99/100", 0, 0, false},
		{"bytes 40-99/9999999999999999999", 0, 0, false},
	}
	for _, tt := range tests {
		first, size, ok := parseContentRange(tt.value)
		if first != tt.first || size != tt.size || ok != tt.ok {
			t.Errorf("parseContentRange(%q) = %d, %d, %v, want %d, %d, %v", tt.value, first, size, ok, tt.first, tt.size, tt.ok)
		}
	}
}

func TestStrongETag(t *testing.T) {
	tests := []struct {
		tag  string
		want bool
	}{
		{`"v1"`, true},
		{`""`, true},
		{`"a b"`, false},
		{`W/"v1"`, false},
		{`v1`, false},
		{`"v1`, false},
		{`"`, false},
		{``, false},
		{`"a"b"`, false},
		{"\"a\nb\"", false},
		{"\"a\x7fb\"", false},
		{`"sha256:9f86d0"`, true},
	}
	for _, tt := range tests {
		if got := strongETag(tt.tag) != ""; got != tt.want {
			t.Errorf("strongETag(%q) is accepted = %v, want %v", tt.tag, got, tt.want)
		}
	}
}

const (
	// The helper process reads the request from these.
	helperURLEnv  = "SPORK_FETCH_TEST_HELPER_URL"
	helperDestEnv = "SPORK_FETCH_TEST_HELPER_DEST"
	helperSumEnv  = "SPORK_FETCH_TEST_HELPER_SHA256"
	// helperRun selects TestDownloadHelperProcess in the test binary.
	helperRun = "-test.run=^TestDownloadHelperProcess$"
)

// TestDownloadHelperProcess is not a test. With helperURLEnv set, it is a
// program that downloads one file, prints the result and ends.
func TestDownloadHelperProcess(t *testing.T) {
	url := os.Getenv(helperURLEnv)
	if url == "" {
		return
	}
	client := allowPlainHTTP(New(Options{FreeSpace: plentyOfSpace}))
	res, err := client.Download(context.Background(), DownloadRequest{
		URL: url, Dest: os.Getenv(helperDestEnv), SHA256: os.Getenv(helperSumEnv), MaxSize: testMaxSize,
	})
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	fmt.Println("done", res.SHA256)
	os.Exit(0)
}

// startDownloadHelper starts this test binary again as a process that
// downloads url to dest. wait returns the end of the process; it can be
// called more than once.
func startDownloadHelper(t *testing.T, url, dest, sum string) (cmd *exec.Cmd, out *syncBuffer, wait func() error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test binary: %v", err)
	}
	cmd = exec.Command(exe, helperRun)
	cmd.Env = append(os.Environ(), helperURLEnv+"="+url, helperDestEnv+"="+dest, helperSumEnv+"="+sum)
	out = &syncBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the helper process: %v", err)
	}
	wait = sync.OnceValue(cmd.Wait)
	// The helper must go also when the test fails.
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = wait()
	})
	return cmd, out, wait
}

// holdFirstRequest makes the first request to srv wait until release
// closes or its client goes. started closes when the request arrives: the
// download has its lock by then.
func holdFirstRequest(srv *fileServer, started, release chan struct{}) {
	srv.setBefore(func(_ http.ResponseWriter, r *http.Request, n int) bool {
		if n != 1 {
			return false
		}
		close(started)
		select {
		case <-release:
			return false
		case <-r.Context().Done():
			return true
		}
	})
}

// waitForHelperRequest fails the test unless the helper process has sent its
// request within 30 seconds.
func waitForHelperRequest(t *testing.T, started chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("the helper process sent no request")
	}
}

func TestDownloadLockOfAnotherProcess(t *testing.T) {
	data := testData(200_000, 41)
	srv := newFileServer(t, data, `"v1"`)
	started, release := make(chan struct{}), make(chan struct{})
	holdFirstRequest(srv, started, release)
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)

	dest := filepath.Join(t.TempDir(), "pear.gguf")
	_, out, wait := startDownloadHelper(t, srv.URL+"/pear.gguf", dest, sumOf(data))
	waitForHelperRequest(t, started)

	env := newTestEnv(t)
	req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}
	if _, err := env.client.Download(context.Background(), req); !errors.Is(err, ErrDownloadRunning) {
		t.Fatalf("Download while another process downloads to the destination: error = %v, want ErrDownloadRunning", err)
	}
	if n := len(srv.seen()); n != 1 {
		t.Errorf("the server saw %d requests, want 1: the refused call sends none", n)
	}

	free()
	if err := wait(); err != nil {
		t.Fatalf("the helper process: %v; its output: %q", err, out.String())
	}
	if want := "done " + sumOf(data); !strings.Contains(out.String(), want) {
		t.Errorf("the helper process said %q, want %q", out.String(), want)
	}
	mustHold(t, dest, data)
	mustNotExist(t, dest+lockSuffix)
	mustNotExist(t, dest+partSuffix)
	mustNotExist(t, dest+sideSuffix)

	if _, err := env.client.Download(context.Background(), req); err != nil {
		t.Fatalf("Download after the helper process ended: %v", err)
	}
}

func TestDownloadLockAfterAProcessThatEnded(t *testing.T) {
	data := testData(200_000, 43)
	srv := newFileServer(t, data, `"v1"`)
	started, release := make(chan struct{}), make(chan struct{})
	holdFirstRequest(srv, started, release)
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)

	dest := filepath.Join(t.TempDir(), "pear.gguf")
	cmd, _, wait := startDownloadHelper(t, srv.URL+"/pear.gguf", dest, sumOf(data))
	waitForHelperRequest(t, started)

	// The helper never unlocks. The system releases its lock, and its lock
	// file stays behind.
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("end the helper process: %v", err)
	}
	_ = wait()
	free()
	if _, err := os.Stat(dest + lockSuffix); err != nil {
		t.Fatalf("the ended process left no lock file: %v", err)
	}

	env := newTestEnv(t)
	req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := env.client.Download(context.Background(), req)
		if err == nil {
			break
		}
		if !errors.Is(err, ErrDownloadRunning) || time.Now().After(deadline) {
			t.Fatalf("Download after the ended process: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	mustHold(t, dest, data)
	mustNotExist(t, dest+lockSuffix)
}

func TestDownloadLockHeldInThisProcess(t *testing.T) {
	data := testData(30_000, 42)
	srv := newFileServer(t, data, `"v1"`)
	dest := filepath.Join(t.TempDir(), "pear.gguf")

	// Another process holds the lock: this test takes it the same way.
	unlock, err := winsys.LockTransientFile(dest + lockSuffix)
	if err != nil {
		t.Fatalf("lock the destination: %v", err)
	}
	env := newTestEnv(t)
	req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}
	if _, err := env.client.Download(context.Background(), req); !errors.Is(err, ErrDownloadRunning) {
		t.Fatalf("Download while the lock is held: error = %v, want ErrDownloadRunning", err)
	}
	if n := len(srv.seen()); n != 0 {
		t.Errorf("the server saw %d requests, want none", n)
	}
	mustNotExist(t, dest+partSuffix)

	if err := unlock(); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if _, err := env.client.Download(context.Background(), req); err != nil {
		t.Fatalf("Download after the unlock: %v", err)
	}
	mustHold(t, dest, data)
	mustNotExist(t, dest+lockSuffix)
}

func TestDownloadLockFileWithoutAHolder(t *testing.T) {
	data := testData(30_000, 44)
	srv := newFileServer(t, data, `"v1"`)
	dest := filepath.Join(t.TempDir(), "pear.gguf")
	if err := os.WriteFile(dest+lockSuffix, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	env := newTestEnv(t)
	req := DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, SHA256: sumOf(data), MaxSize: testMaxSize}
	if _, err := env.client.Download(context.Background(), req); err != nil {
		t.Fatalf("Download over a lock file without a holder: %v", err)
	}
	mustHold(t, dest, data)
	mustNotExist(t, dest+lockSuffix)
}
