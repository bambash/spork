package fetch

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBytes(t *testing.T) {
	data := testData(40_000, 90)
	srv := newRecorder(t, false, serveBytes(data))
	cache := t.TempDir()
	env := newTestEnv(t, withCache(cache))

	header := callerHeaders()
	header.Set("Range", "bytes=0-10")
	header.Set("If-Range", `"v0"`)
	header.Set("Accept-Encoding", "br")
	header.Set("User-Agent", "another-agent/1.0")
	got, err := env.client.Bytes(context.Background(), BytesRequest{
		URL:     srv.URL + "/orchard/pear-engine/v1.4.0/SHA256SUMS?signature=query-secret",
		MaxSize: int64(len(data)),
		Header:  header,
	})
	if err != nil {
		t.Fatalf("Bytes: %v", err)
	}
	if !bytes.Equal(got, data) {
		t.Errorf("Bytes returned %d bytes, want the %d bytes of the file", len(got), len(data))
	}

	reqs := srv.seen()
	if len(reqs) != 1 {
		t.Fatalf("the server saw %d requests, want 1", len(reqs))
	}
	if reqs[0].Path != "/orchard/pear-engine/v1.4.0/SHA256SUMS" || reqs[0].Query != "signature=query-secret" {
		t.Errorf("request = %s?%s", reqs[0].Path, reqs[0].Query)
	}
	// The headers of the caller without those that the package sets, and
	// without a range: a part of the file must not pass for all of it.
	want := http.Header{
		"User-Agent":      {testUserAgent},
		"Accept-Encoding": {"identity"},
		"Authorization":   {"Bearer header-secret-77aa"},
		"X-Pear-Key":      {"header-secret-91bc"},
		"Cookie":          {"session=header-secret-c00c"},
	}
	if !reflect.DeepEqual(reqs[0].Header, want) {
		t.Errorf("request headers = %v, want %v", reqs[0].Header, want)
	}
	if header.Get("Range") == "" {
		t.Error("Bytes changed the header map of the caller")
	}
	// Nothing goes to the disk.
	if files := cacheFiles(t, cache); len(files) != 0 {
		t.Errorf("the cache folder holds %q, want no file", files)
	}
	if logs := env.logs.String(); strings.Contains(logs, "secret") {
		t.Errorf("the log holds a secret:\n%s", logs)
	}
}

// The file is held in memory, so a call without a limit is refused before
// anything is sent.
func TestBytesRefusesARequestWithoutASizeLimit(t *testing.T) {
	srv := newFileServer(t, nil, "")
	srv.setBefore(endlessBody(testData(64<<10, 91)))
	env := newTestEnv(t)
	for _, limit := range []int64{0, -1} {
		_, err := env.client.Bytes(context.Background(), BytesRequest{URL: srv.URL + "/manifest.json", MaxSize: limit})
		if !errors.Is(err, ErrNoSizeBound) {
			t.Errorf("Bytes with MaxSize %d returned %v, want ErrNoSizeBound", limit, err)
		}
	}
	if n := len(srv.seen()); n != 0 {
		t.Errorf("the server saw %d requests, want none", n)
	}
}

func TestBytesRefusesAFileThatIsLargerThanTheLimit(t *testing.T) {
	data := testData(50_000, 92)
	mustBeTooLarge := func(t *testing.T, env *testEnv, address string, limit int64) {
		t.Helper()
		got, err := env.client.Bytes(context.Background(), BytesRequest{URL: address, MaxSize: limit})
		var tooLarge *TooLargeError
		if !errors.As(err, &tooLarge) || tooLarge.Max != limit {
			t.Fatalf("Bytes returned %d bytes and %v, want a *TooLargeError with the limit %d", len(got), err, limit)
		}
		if got != nil {
			t.Errorf("Bytes returned %d bytes together with the error", len(got))
		}
		if slept := env.clock.Slept(); len(slept) != 0 {
			t.Errorf("waits = %v: a file that is too large is not asked for again", slept)
		}
	}

	t.Run("the server states the size", func(t *testing.T) {
		srv := newRecorder(t, false, serveBytes(data))
		env := newTestEnv(t)
		mustBeTooLarge(t, env, srv.URL+"/manifest.json", int64(len(data))-1)
		if n := len(srv.seen()); n != 1 {
			t.Errorf("the server saw %d requests, want 1", n)
		}
		// A file of exactly the limit passes.
		got, err := env.client.Bytes(context.Background(), BytesRequest{URL: srv.URL + "/manifest.json", MaxSize: int64(len(data))})
		if err != nil || !bytes.Equal(got, data) {
			t.Errorf("Bytes with the size of the file as the limit: %d bytes, %v", len(got), err)
		}
	})

	t.Run("the server does not state the size", func(t *testing.T) {
		srv := newRecorder(t, false, func(w http.ResponseWriter, _ *http.Request) {
			// A flush before the body leaves the size out of the answer.
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			_, _ = w.Write(data)
		})
		env := newTestEnv(t)
		mustBeTooLarge(t, env, srv.URL+"/manifest.json", int64(len(data))-1)
		got, err := env.client.Bytes(context.Background(), BytesRequest{URL: srv.URL + "/manifest.json", MaxSize: int64(len(data))})
		if err != nil || !bytes.Equal(got, data) {
			t.Errorf("Bytes with the size of the file as the limit: %d bytes, %v", len(got), err)
		}
	})

	// The server sends far more than the limit and then stops. A client
	// that reads without a limit takes all of it, and fails the test. The
	// buffers of a connection hold far less than the server has to send,
	// so the server ends early only when the client stops reading.
	t.Run("a body that does not end", func(t *testing.T) {
		const all = 64 << 20
		var mu sync.Mutex
		sent := 0
		chunk := testData(64<<10, 93)
		srv := newRecorder(t, false, func(w http.ResponseWriter, r *http.Request) {
			for n := 0; n < all && r.Context().Err() == nil; n += len(chunk) {
				if _, err := w.Write(chunk); err != nil {
					return
				}
				mu.Lock()
				sent += len(chunk)
				mu.Unlock()
			}
		})
		env := newTestEnv(t)
		mustBeTooLarge(t, env, srv.URL+"/manifest.json", 100_000)
		// Close waits for the handler.
		srv.Close()
		mu.Lock()
		defer mu.Unlock()
		if sent >= all {
			t.Errorf("the server sent all %d bytes: the client did not stop reading at the limit", sent)
		}
	})
}

func TestBytesTriesAgainLikeADownload(t *testing.T) {
	data := testData(30_000, 94)
	// failThenServe answers the first requests with a status and the
	// later ones with the file.
	failThenServe := func(failures, status int, header map[string]string) http.HandlerFunc {
		var mu sync.Mutex
		seen := 0
		return func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen++
			n := seen
			mu.Unlock()
			if n <= failures {
				serveStatus(status, header)(w, r)
				return
			}
			serveBytes(data)(w, r)
		}
	}
	request := func(srv *recorder) BytesRequest {
		return BytesRequest{URL: srv.URL + "/SHA256SUMS?signature=query-secret", MaxSize: 1 << 20}
	}

	t.Run("a server error and then the file", func(t *testing.T) {
		srv := newRecorder(t, false, failThenServe(2, http.StatusServiceUnavailable, nil))
		env := newTestEnv(t)
		got, err := env.client.Bytes(context.Background(), request(srv))
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("Bytes = %d bytes, %v, want the file", len(got), err)
		}
		if n := len(srv.seen()); n != 3 {
			t.Errorf("the server saw %d requests, want 3", n)
		}
		if slept, want := env.clock.Slept(), []time.Duration{250 * time.Millisecond, 500 * time.Millisecond}; !reflect.DeepEqual(slept, want) {
			t.Errorf("waits = %v, want %v", slept, want)
		}
	})

	t.Run("the wait that the server asks for", func(t *testing.T) {
		srv := newRecorder(t, false, failThenServe(1, http.StatusTooManyRequests, map[string]string{"Retry-After": "7"}))
		env := newTestEnv(t)
		got, err := env.client.Bytes(context.Background(), request(srv))
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("Bytes = %d bytes, %v, want the file", len(got), err)
		}
		if slept, want := env.clock.Slept(), []time.Duration{7 * time.Second}; !reflect.DeepEqual(slept, want) {
			t.Errorf("waits = %v, want %v", slept, want)
		}
	})

	t.Run("a wait that is too long to sleep through", func(t *testing.T) {
		srv := newRecorder(t, false, failThenServe(1, http.StatusTooManyRequests, map[string]string{"Retry-After": "600"}))
		env := newTestEnv(t)
		_, err := env.client.Bytes(context.Background(), request(srv))
		var limited *RateLimitError
		if !errors.As(err, &limited) {
			t.Fatalf("Bytes returned %v, want a *RateLimitError", err)
		}
		if want := env.clock.Now().Add(10 * time.Minute); !limited.RetryAt.Equal(want) {
			t.Errorf("RetryAt = %v, want %v", limited.RetryAt, want)
		}
		if n := len(srv.seen()); n != 1 {
			t.Errorf("the server saw %d requests, want 1", n)
		}
	})

	t.Run("a server that never recovers", func(t *testing.T) {
		srv := newRecorder(t, false, serveStatus(http.StatusBadGateway, nil))
		env := newTestEnv(t)
		_, err := env.client.Bytes(context.Background(), request(srv))
		var status *HTTPError
		if !errors.As(err, &status) || status.StatusCode != http.StatusBadGateway {
			t.Fatalf("Bytes returned %v, want an *HTTPError with 502", err)
		}
		if !strings.Contains(err.Error(), "failures in a row") {
			t.Errorf("the error %q does not say that the tries are used up", err)
		}
		if n := len(srv.seen()); n != maxRetries+1 {
			t.Errorf("the server saw %d requests, want %d", n, maxRetries+1)
		}
		if strings.Contains(err.Error(), "query-secret") {
			t.Errorf("the error %q holds the query string of the address", err)
		}
	})

	t.Run("a status that is final", func(t *testing.T) {
		for _, code := range []int{http.StatusNotFound, http.StatusForbidden, http.StatusUnauthorized, http.StatusPartialContent, http.StatusNoContent} {
			srv := newRecorder(t, false, serveStatus(code, nil))
			env := newTestEnv(t)
			got, err := env.client.Bytes(context.Background(), request(srv))
			var status *HTTPError
			if !errors.As(err, &status) || status.StatusCode != code {
				t.Fatalf("Bytes returned %d bytes and %v, want an *HTTPError with %d", len(got), err, code)
			}
			if n := len(srv.seen()); n != 1 {
				t.Errorf("status %d: the server saw %d requests, want 1", code, n)
			}
			if slept := env.clock.Slept(); len(slept) != 0 {
				t.Errorf("status %d: waits = %v, want none", code, slept)
			}
		}
	})

	t.Run("a body that ends early", func(t *testing.T) {
		srv := newRecorder(t, false, serveBytes(data))
		env := newTestEnv(t)
		env.transport.onAnswer(func(n int, resp *http.Response) {
			if n == 1 {
				cutAfter(resp, 10_000, nil)
			}
		})
		got, err := env.client.Bytes(context.Background(), request(srv))
		// The second try gives the whole file, not the rest of it.
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("Bytes = %d bytes, %v, want the file", len(got), err)
		}
		reqs := srv.seen()
		if len(reqs) != 2 || reqs[1].Header.Get("Range") != "" {
			t.Errorf("want a second request for the whole file, got %d requests", len(reqs))
		}
	})

	t.Run("a server that states more than it sends", func(t *testing.T) {
		srv := newRecorder(t, false, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data[:1_000])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		})
		env := newTestEnv(t)
		got, err := env.client.Bytes(context.Background(), request(srv))
		if err == nil || !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("Bytes returned %d bytes and %v, want the error of a body that ends early", len(got), err)
		}
		if got != nil {
			t.Errorf("Bytes returned %d bytes of a file that is not complete", len(got))
		}
		if n := len(srv.seen()); n != maxRetries+1 {
			t.Errorf("the server saw %d requests, want %d", n, maxRetries+1)
		}
	})
}

// A coded body is not the file: its size is not the size that is checked.
func TestBytesRefusesACodedBody(t *testing.T) {
	srv := newRecorder(t, false, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = io.WriteString(w, "not the bytes of the file")
	})
	env := newTestEnv(t)
	got, err := env.client.Bytes(context.Background(), BytesRequest{URL: srv.URL + "/manifest.json", MaxSize: 1 << 20})
	if err == nil || !strings.Contains(err.Error(), "content coding") {
		t.Fatalf("Bytes returned %q and %v, want an error about the content coding", got, err)
	}
	if n := len(srv.seen()); n != 1 {
		t.Errorf("the server saw %d requests, want 1", n)
	}
}

// The rules for the address and for the headers of the caller are those of
// a download.
func TestBytesFollowsARedirectOnTheSameRules(t *testing.T) {
	data := testData(10_000, 95)

	t.Run("the token stays on the first server", func(t *testing.T) {
		storage := newRecorder(t, false, serveBytes(data))
		front := newRecorder(t, false, redirectTo(func() string {
			return storage.URL + "/blob/SHA256SUMS?signature=query-secret-of-the-server"
		}, http.StatusFound))
		env := newTestEnv(t)
		got, err := env.client.Bytes(context.Background(), BytesRequest{URL: front.URL + "/SHA256SUMS", MaxSize: 1 << 20, Header: callerHeaders()})
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("Bytes = %d bytes, %v, want the file", len(got), err)
		}
		if got := front.seen()[0].Header.Get("Authorization"); got == "" {
			t.Error("the first server did not get the token of the caller")
		}
		want := http.Header{"User-Agent": {testUserAgent}, "Accept-Encoding": {"identity"}}
		if got := storage.seen()[0].Header; !reflect.DeepEqual(got, want) {
			t.Errorf("the second server got the headers %v, want %v", got, want)
		}
		if logs := env.logs.String(); strings.Contains(logs, "secret") {
			t.Errorf("the log holds a secret:\n%s", logs)
		}
	})

	t.Run("a redirect to an address without TLS on another machine", func(t *testing.T) {
		front := newRecorder(t, false, redirectTo(func() string { return "http://files.example/SHA256SUMS" }, http.StatusFound))
		env := newTestEnv(t)
		_, err := env.client.Bytes(context.Background(), BytesRequest{URL: front.URL + "/SHA256SUMS", MaxSize: 1 << 20})
		if !errors.Is(err, ErrInsecureURL) {
			t.Fatalf("Bytes returned %v, want ErrInsecureURL", err)
		}
	})

	t.Run("an address that is refused", func(t *testing.T) {
		// The transport of the test fails the test on a request that
		// leaves the machine.
		env := newTestEnv(t)
		for _, address := range []string{
			"http://files.example/SHA256SUMS",
			"https://user:word@files.example/SHA256SUMS",
			"ftp://files.example/SHA256SUMS",
			"file:///SHA256SUMS",
			"SHA256SUMS",
			"",
		} {
			_, err := env.client.Bytes(context.Background(), BytesRequest{URL: address, MaxSize: 1 << 20})
			if !errors.Is(err, ErrInsecureURL) {
				t.Errorf("Bytes(%q) returned %v, want ErrInsecureURL", address, err)
			}
			if err != nil && strings.Contains(err.Error(), "word") {
				t.Errorf("the error %q holds the password of the address", err)
			}
		}
	})
}

// A small file needs little time. A server that is slow with it must not
// hold the caller up, and it gets no second try.
func TestBytesHasATimeLimit(t *testing.T) {
	// wait keeps an answer open until the client leaves. The limit ends
	// the test when the client never does.
	wait := func(r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(30 * time.Second):
		}
	}

	t.Run("a body that does not end", func(t *testing.T) {
		srv := newRecorder(t, false, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "{")
			w.(http.Flusher).Flush()
			wait(r)
		})
		env := newTestEnv(t, func(o *Options) { o.ReadTimeout = 250 * time.Millisecond })
		start := time.Now()
		got, err := env.client.Bytes(context.Background(), BytesRequest{URL: srv.URL + "/manifest.json", MaxSize: 1 << 20})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Bytes returned %q and %v, want an error that wraps context.DeadlineExceeded", got, err)
		}
		if !strings.Contains(err.Error(), "no complete answer in 250ms") {
			t.Errorf("the error %q does not name the time limit", err)
		}
		if took := time.Since(start); took > 20*time.Second {
			t.Errorf("Bytes took %v with a time limit of 250ms", took)
		}
		if n := len(srv.seen()); n != 1 {
			t.Errorf("the server saw %d requests, want 1", n)
		}
		if slept := env.clock.Slept(); len(slept) != 0 {
			t.Errorf("waits = %v, want none", slept)
		}
	})

	t.Run("the caller ends the call", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		srv := newRecorder(t, false, func(_ http.ResponseWriter, r *http.Request) {
			cancel()
			wait(r)
		})
		env := newTestEnv(t)
		_, err := env.client.Bytes(ctx, BytesRequest{URL: srv.URL + "/manifest.json", MaxSize: 1 << 20})
		if !errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Bytes returned %v, want context.Canceled", err)
		}
		if slept := env.clock.Slept(); len(slept) != 0 {
			t.Errorf("waits = %v, want none", slept)
		}
	})
}

func TestBytesRefusesALimitAboveThePackageMaximum(t *testing.T) {
	srv := newFileServer(t, nil, "")
	srv.setBefore(endlessBody(testData(64<<10, 93)))
	env := newTestEnv(t)
	_, err := env.client.Bytes(context.Background(), BytesRequest{URL: srv.URL + "/manifest.json", MaxSize: MaxBytesSize + 1})
	if !errors.Is(err, ErrBytesTooLarge) {
		t.Fatalf("Bytes returned %v, want ErrBytesTooLarge", err)
	}
	if n := len(srv.seen()); n != 0 {
		t.Errorf("the server saw %d requests, want none", n)
	}
	data := testData(1000, 94)
	ok := newFileServer(t, data, `"v1"`)
	if got, err := env.client.Bytes(context.Background(), BytesRequest{URL: ok.URL + "/m", MaxSize: MaxBytesSize}); err != nil || len(got) != len(data) {
		t.Errorf("Bytes at the maximum = %d bytes, %v", len(got), err)
	}
}
