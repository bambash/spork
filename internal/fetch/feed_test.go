package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// feedJSON is a release list in the form of the GitHub API, with the fields
// that the package reads and some that it does not. The releases are not in
// order, and one is a draft.
const feedJSON = `[
  {
    "id": 3, "tag_name": "v1.3.2", "name": "Pear Engine 1.3.2",
    "published_at": "2031-01-20T08:00:00Z", "prerelease": false, "draft": false,
    "body": "Fixes a crash at start.",
    "author": {"login": "someone"},
    "assets": [
      {"name": "pear-engine-1.3.2-windows-arm64.zip", "size": 73400320, "download_count": 12,
       "browser_download_url": "https://downloads.example/orchard/pear-engine/v1.3.2/pear-engine-1.3.2-windows-arm64.zip"}
    ]
  },
  {
    "id": 5, "tag_name": "v1.5.0-rc.1", "name": "Pear Engine 1.5.0, first candidate",
    "published_at": "2031-02-25T10:15:00+01:00", "prerelease": true, "draft": false,
    "body": "", "assets": []
  },
  {
    "id": 6, "tag_name": "v1.5.0", "name": "Not published yet",
    "published_at": null, "prerelease": false, "draft": true,
    "body": "A draft.", "assets": []
  },
  {
    "id": 4, "tag_name": "v1.4.0", "name": "Pear Engine 1.4.0",
    "published_at": "2031-02-10T09:30:00Z", "prerelease": false, "draft": false,
    "body": "Faster loading.\r\n\r\n- one\r\n- two",
    "assets": [
      {"name": "pear-engine-1.4.0-windows-arm64.zip", "size": 78643200,
       "browser_download_url": "https://downloads.example/orchard/pear-engine/v1.4.0/pear-engine-1.4.0-windows-arm64.zip"},
      {"name": "SHA256SUMS", "size": 212,
       "browser_download_url": "https://downloads.example/orchard/pear-engine/v1.4.0/SHA256SUMS"}
    ]
  }
]`

// feedReleases is what the package makes of feedJSON.
func feedReleases() []Release {
	return []Release{
		{
			Tag: "v1.5.0-rc.1", Name: "Pear Engine 1.5.0, first candidate",
			PublishedAt: time.Date(2031, time.February, 25, 9, 15, 0, 0, time.UTC),
			Prerelease:  true,
			Assets:      []Asset{},
		},
		{
			Tag: "v1.4.0", Name: "Pear Engine 1.4.0",
			PublishedAt: time.Date(2031, time.February, 10, 9, 30, 0, 0, time.UTC),
			Notes:       "Faster loading.\r\n\r\n- one\r\n- two",
			Assets: []Asset{
				{Name: "pear-engine-1.4.0-windows-arm64.zip", Size: 78643200,
					URL: "https://downloads.example/orchard/pear-engine/v1.4.0/pear-engine-1.4.0-windows-arm64.zip"},
				{Name: "SHA256SUMS", Size: 212,
					URL: "https://downloads.example/orchard/pear-engine/v1.4.0/SHA256SUMS"},
			},
		},
		{
			Tag: "v1.3.2", Name: "Pear Engine 1.3.2",
			PublishedAt: time.Date(2031, time.January, 20, 8, 0, 0, 0, time.UTC),
			Notes:       "Fixes a crash at start.",
			Assets: []Asset{
				{Name: "pear-engine-1.3.2-windows-arm64.zip", Size: 73400320,
					URL: "https://downloads.example/orchard/pear-engine/v1.3.2/pear-engine-1.3.2-windows-arm64.zip"},
			},
		},
	}
}

// feedServer is a test server whose answer a test can change.
type feedServer struct {
	*recorder

	mu     sync.Mutex
	answer http.HandlerFunc
}

func newFeedServer(t *testing.T, answer http.HandlerFunc) *feedServer {
	t.Helper()
	s := &feedServer{answer: answer}
	s.recorder = newRecorder(t, false, func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		answer := s.answer
		s.mu.Unlock()
		answer(w, r)
	})
	return s
}

func (s *feedServer) set(answer http.HandlerFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer = answer
}

// feed returns the feed of the invented repository on the server.
func (s *feedServer) feed() Feed {
	return Feed{BaseURL: s.URL, Owner: "orchard", Repo: "pear-engine"}
}

// serveFeed answers with a release list and its entity tag, and with "not
// modified" when the request names that entity tag.
func serveFeed(etag, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if etag != "" {
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, body)
	}
}

// serveStatus answers with a status and headers.
func serveStatus(status int, header map[string]string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for name, value := range header {
			w.Header().Set(name, value)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"message": "the server says no"}`)
	}
}

func withCache(dir string) func(*Options) {
	return func(o *Options) { o.CacheDir = dir }
}

// cacheFiles returns the names of the files in a cache folder.
func cacheFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestReleases(t *testing.T) {
	srv := newFeedServer(t, serveFeed(`"feed-1"`, feedJSON))
	cache := filepath.Join(t.TempDir(), "cache")
	env := newTestEnv(t, withCache(cache))
	feed := Feed{BaseURL: srv.URL + "/api/v1/", Owner: "orchard", Repo: "pear-engine"}

	got, err := env.client.Releases(context.Background(), feed)
	if err != nil {
		t.Fatalf("Releases: %v", err)
	}
	want := FeedResult{Releases: feedReleases(), FetchedAt: env.clock.Now(), FromCache: false}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Releases =\n%+v\nwant\n%+v", got, want)
	}

	reqs := srv.seen()
	if len(reqs) != 1 {
		t.Fatalf("the server saw %d requests, want 1", len(reqs))
	}
	if reqs[0].Path != "/api/v1/repos/orchard/pear-engine/releases" || reqs[0].Query != "" {
		t.Errorf("request = %s?%s", reqs[0].Path, reqs[0].Query)
	}
	// No token, and nothing about the machine or the user. The transport
	// adds Accept-Encoding by itself.
	wantHeader := http.Header{
		"User-Agent":      {testUserAgent},
		"Accept":          {"application/vnd.github+json, application/json;q=0.9"},
		"Accept-Encoding": {"gzip"},
	}
	if !reflect.DeepEqual(reqs[0].Header, wantHeader) {
		t.Errorf("request headers = %v, want %v", reqs[0].Header, wantHeader)
	}

	// The answer is kept in the cache folder, which the call made.
	files := cacheFiles(t, cache)
	if len(files) != 1 || !strings.HasPrefix(files[0], "releases-") || !strings.HasSuffix(files[0], ".json") {
		t.Fatalf("cache folder holds %q, want one releases file", files)
	}
	raw, err := os.ReadFile(filepath.Join(cache, files[0]))
	if err != nil {
		t.Fatal(err)
	}
	var kept struct {
		Format    int    `json:"format"`
		URL       string `json:"url"`
		ETag      string `json:"etag"`
		FetchedAt string `json:"fetched_at"`
		Releases  []struct {
			Tag         string `json:"tag"`
			PublishedAt string `json:"published_at"`
			Assets      []struct {
				Size json.Number `json:"size"`
			} `json:"assets"`
		} `json:"releases"`
	}
	if err := json.Unmarshal(raw, &kept); err != nil {
		t.Fatalf("the cache file is not JSON: %v", err)
	}
	if kept.Format != feedCacheFormat || kept.ETag != `"feed-1"` || kept.URL != srv.URL+"/api/v1/repos/orchard/pear-engine/releases" {
		t.Errorf("cache file = %+v", kept)
	}
	// A time is an RFC 3339 text and a size is a whole number of bytes.
	if kept.FetchedAt != "2031-03-04T05:06:07Z" || kept.Releases[1].PublishedAt != "2031-02-10T09:30:00Z" {
		t.Errorf("times in the cache file: %q and %q", kept.FetchedAt, kept.Releases[1].PublishedAt)
	}
	if got := kept.Releases[1].Assets[0].Size.String(); got != "78643200" {
		t.Errorf("size in the cache file = %s, want 78643200", got)
	}
}

func TestReleasesNotModifiedGivesTheCachedAnswer(t *testing.T) {
	for _, etag := range []string{`"feed-1"`, `W/"feed-1"`} {
		t.Run(etag, func(t *testing.T) {
			srv := newFeedServer(t, serveFeed(etag, feedJSON))
			cache := t.TempDir()
			first := newTestEnv(t, withCache(cache))
			if _, err := first.client.Releases(context.Background(), srv.feed()); err != nil {
				t.Fatalf("the first Releases: %v", err)
			}

			// A new Client an hour later, as after a restart of the program.
			second := newTestEnv(t, withCache(cache))
			second.clock.Advance(time.Hour)
			got, err := second.client.Releases(context.Background(), srv.feed())
			if err != nil {
				t.Fatalf("the second Releases: %v", err)
			}
			want := FeedResult{Releases: feedReleases(), FetchedAt: second.clock.Now(), FromCache: true}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Releases =\n%+v\nwant\n%+v", got, want)
			}
			reqs := srv.seen()
			if len(reqs) != 2 {
				t.Fatalf("the server saw %d requests, want 2", len(reqs))
			}
			if got := reqs[0].Header.Get("If-None-Match"); got != "" {
				t.Errorf("the first request has If-None-Match = %q", got)
			}
			if got := reqs[1].Header.Get("If-None-Match"); got != etag {
				t.Errorf("the second request has If-None-Match = %q, want %q", got, etag)
			}

			// The publisher makes a release: the entity tag changes.
			srv.set(serveFeed(`"feed-2"`, `[{"tag_name": "v2.0.0", "published_at": "2031-03-04T00:00:00Z"}]`))
			third := newTestEnv(t, withCache(cache))
			got, err = third.client.Releases(context.Background(), srv.feed())
			if err != nil {
				t.Fatalf("the third Releases: %v", err)
			}
			if got.FromCache || len(got.Releases) != 1 || got.Releases[0].Tag != "v2.0.0" {
				t.Errorf("Releases after a change = %+v, want the new list from the server", got)
			}
			if got := srv.seen()[2].Header.Get("If-None-Match"); got != etag {
				t.Errorf("the third request has If-None-Match = %q, want %q", got, etag)
			}
		})
	}
}

func TestReleasesRateLimitGivesTheCachedAnswer(t *testing.T) {
	now := newFakeClock().Now()
	reset := now.Add(37 * time.Minute)
	resetHeader := strconv.FormatInt(reset.Unix(), 10)
	tests := []struct {
		name   string
		status int
		header map[string]string
		// limited is false for an answer that is not a rate limit.
		limited bool
		retryAt time.Time
	}{
		{"no quota left", http.StatusForbidden,
			map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": resetHeader}, true, reset},
		{"no quota left, with 429", http.StatusTooManyRequests,
			map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": resetHeader}, true, reset},
		{"a wait in seconds", http.StatusTooManyRequests,
			map[string]string{"Retry-After": "120"}, true, now.Add(2 * time.Minute)},
		{"a wait in seconds, with 403", http.StatusForbidden,
			map[string]string{"Retry-After": "60"}, true, now.Add(time.Minute)},
		{"a wait until a date", http.StatusForbidden,
			map[string]string{"Retry-After": now.Add(5 * time.Minute).Format(http.TimeFormat)}, true, now.Add(5 * time.Minute)},
		{"both, and the wait is later", http.StatusForbidden,
			map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": resetHeader, "Retry-After": "3600"}, true, now.Add(time.Hour)},
		{"both, and the reset is later", http.StatusForbidden,
			map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": resetHeader, "Retry-After": "5"}, true, reset},
		{"429 and no time", http.StatusTooManyRequests, nil, true, time.Time{}},
		{"no quota left and no time", http.StatusForbidden,
			map[string]string{"X-RateLimit-Remaining": "0"}, true, time.Time{}},
		{"no quota left and a reset that is no number", http.StatusForbidden,
			map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "soon"}, true, time.Time{}},
		{"403 with quota left is not a rate limit", http.StatusForbidden,
			map[string]string{"X-RateLimit-Remaining": "41", "X-RateLimit-Reset": resetHeader}, false, time.Time{}},
		{"403 alone is not a rate limit", http.StatusForbidden, nil, false, time.Time{}},
		{"500 with no quota left is not a rate limit", http.StatusInternalServerError,
			map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": resetHeader}, false, time.Time{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFeedServer(t, serveFeed(`"feed-1"`, feedJSON))
			cache := t.TempDir()

			// Without a cached answer there is only the error.
			env := newTestEnv(t, withCache(cache))
			srv.set(serveStatus(tt.status, tt.header))
			got, err := env.client.Releases(context.Background(), srv.feed())
			checkLimit := func(err error) {
				t.Helper()
				var limited *RateLimitError
				var status *HTTPError
				switch {
				case tt.limited && !errors.As(err, &limited):
					t.Fatalf("Releases returned %v, want a *RateLimitError", err)
				case tt.limited && !limited.RetryAt.Equal(tt.retryAt):
					t.Errorf("RetryAt = %v, want %v", limited.RetryAt, tt.retryAt)
				case tt.limited && limited.URL != srv.URL+"/repos/orchard/pear-engine/releases":
					t.Errorf("the error names %q", limited.URL)
				case !tt.limited && (!errors.As(err, &status) || status.StatusCode != tt.status || errors.As(err, &limited)):
					t.Fatalf("Releases returned %v, want an *HTTPError with %d", err, tt.status)
				}
				if tt.limited && !tt.retryAt.IsZero() && !strings.Contains(err.Error(), tt.retryAt.UTC().Format(time.RFC3339)) {
					t.Errorf("the error %q does not name the time to try again", err)
				}
			}
			checkLimit(err)
			if !reflect.DeepEqual(got, FeedResult{}) {
				t.Errorf("Releases without a cached answer = %+v, want nothing", got)
			}

			// With a cached answer, the caller gets it with the error.
			srv.set(serveFeed(`"feed-1"`, feedJSON))
			if _, err := env.client.Releases(context.Background(), srv.feed()); err != nil {
				t.Fatalf("Releases: %v", err)
			}
			fetched := env.clock.Now()
			env.clock.Advance(time.Minute)
			srv.set(serveStatus(tt.status, tt.header))
			got, err = env.client.Releases(context.Background(), srv.feed())
			tt.retryAt = shift(tt.retryAt, tt.header, time.Minute)
			checkLimit(err)
			want := FeedResult{Releases: feedReleases(), FetchedAt: fetched, FromCache: true}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Releases with a cached answer =\n%+v\nwant\n%+v", got, want)
			}
			if n := len(srv.seen()); n != 3 {
				t.Errorf("the server saw %d requests, want 3: a feed request is not tried again", n)
			}
			if slept := env.clock.Slept(); len(slept) != 0 {
				t.Errorf("waits = %v, want none", slept)
			}
		})
	}
}

// shift moves a time that comes from a wait in seconds by the time that
// the clock of the test moved.
func shift(retryAt time.Time, header map[string]string, moved time.Duration) time.Time {
	seconds, err := strconv.Atoi(header["Retry-After"])
	if err != nil || retryAt.IsZero() {
		return retryAt
	}
	start := newFakeClock().Now()
	if retryAt.Equal(start.Add(time.Duration(seconds) * time.Second)) {
		return retryAt.Add(moved)
	}
	return retryAt
}

func TestReleasesOffline(t *testing.T) {
	offline := func(o *Options) { o.Offline = true }

	t.Run("the cached answer, and no request", func(t *testing.T) {
		srv := newFeedServer(t, serveFeed(`"feed-1"`, feedJSON))
		cache := t.TempDir()
		online := newTestEnv(t, withCache(cache))
		if _, err := online.client.Releases(context.Background(), srv.feed()); err != nil {
			t.Fatalf("Releases: %v", err)
		}

		env := newTestEnv(t, withCache(cache), offline)
		env.clock.Advance(48 * time.Hour)
		got, err := env.client.Releases(context.Background(), srv.feed())
		if err != nil {
			t.Fatalf("Releases with the switch set: %v", err)
		}
		want := FeedResult{Releases: feedReleases(), FetchedAt: online.clock.Now(), FromCache: true}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Releases =\n%+v\nwant\n%+v", got, want)
		}
		if n := len(srv.seen()); n != 1 {
			t.Errorf("the server saw %d requests, want only the one before the switch was set", n)
		}
	})

	t.Run("no cached answer", func(t *testing.T) {
		srv := newFeedServer(t, serveFeed(`"feed-1"`, feedJSON))
		env := newTestEnv(t, withCache(t.TempDir()), offline)
		got, err := env.client.Releases(context.Background(), srv.feed())
		if !errors.Is(err, ErrOffline) {
			t.Fatalf("Releases returned %v, want ErrOffline", err)
		}
		if !reflect.DeepEqual(got, FeedResult{}) {
			t.Errorf("Releases = %+v, want nothing", got)
		}
		if n := len(srv.seen()); n != 0 {
			t.Errorf("the server saw %d requests, want none", n)
		}
	})

	t.Run("no cache folder", func(t *testing.T) {
		srv := newFeedServer(t, serveFeed(`"feed-1"`, feedJSON))
		env := newTestEnv(t, offline)
		if _, err := env.client.Releases(context.Background(), srv.feed()); !errors.Is(err, ErrOffline) {
			t.Fatalf("Releases returned %v, want ErrOffline", err)
		}
		if n := len(srv.seen()); n != 0 {
			t.Errorf("the server saw %d requests, want none", n)
		}
	})

	// The switch is for update checks. A download runs when the user asks.
	t.Run("a download still runs", func(t *testing.T) {
		data := testData(5_000, 60)
		srv := newFileServer(t, data, `"v1"`)
		env := newTestEnv(t, offline)
		dest := filepath.Join(t.TempDir(), "pear.gguf")
		if _, err := env.client.Download(context.Background(), DownloadRequest{URL: srv.URL + "/pear.gguf", Dest: dest, MaxSize: testMaxSize, Unverified: true}); err != nil {
			t.Fatalf("Download: %v", err)
		}
		mustHold(t, dest, data)
	})
}

func TestReleasesFailureGivesTheCachedAnswer(t *testing.T) {
	tests := []struct {
		name   string
		answer http.HandlerFunc
		// status is the status of the *HTTPError, or 0 for another error.
		status int
	}{
		{"a server error", serveStatus(http.StatusInternalServerError, nil), http.StatusInternalServerError},
		{"not found", serveStatus(http.StatusNotFound, nil), http.StatusNotFound},
		{"an answer that is not JSON", serveFeed("", "<html>sign in to the network</html>"), 0},
		{"an answer that is not a list", serveFeed("", `{"message": "moved"}`), 0},
		{"a redirect to http on another machine", redirectTo(func() string { return "http://feeds.example/releases" }, http.StatusFound), 0},
		{"a connection that ends early", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "5000")
			_, _ = io.WriteString(w, "[")
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newFeedServer(t, serveFeed(`"feed-1"`, feedJSON))
			env := newTestEnv(t, withCache(t.TempDir()))
			if _, err := env.client.Releases(context.Background(), srv.feed()); err != nil {
				t.Fatalf("Releases: %v", err)
			}
			fetched := env.clock.Now()
			env.clock.Advance(time.Hour)

			srv.set(tt.answer)
			got, err := env.client.Releases(context.Background(), srv.feed())
			if err == nil {
				t.Fatal("Releases succeeded")
			}
			var status *HTTPError
			if tt.status != 0 && (!errors.As(err, &status) || status.StatusCode != tt.status) {
				t.Errorf("Releases returned %v, want an *HTTPError with %d", err, tt.status)
			}
			var limited *RateLimitError
			if errors.As(err, &limited) {
				t.Errorf("Releases returned the rate limit error %v", err)
			}
			want := FeedResult{Releases: feedReleases(), FetchedAt: fetched, FromCache: true}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Releases =\n%+v\nwant\n%+v", got, want)
			}

			// The failed answer did not replace the cached one.
			srv.set(serveFeed(`"feed-1"`, feedJSON))
			got, err = env.client.Releases(context.Background(), srv.feed())
			if err != nil || !got.FromCache {
				t.Errorf("Releases after the failure = %+v, %v, want the cached list confirmed by the server", got, err)
			}
		})
	}
}

func TestReleasesCache(t *testing.T) {
	other := `[{"tag_name": "b4021", "published_at": "2031-03-01T00:00:00Z"}]`

	t.Run("each feed has its own file", func(t *testing.T) {
		srv := newFeedServer(t, func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/plum-engine/") {
				serveFeed(`"plum"`, other)(w, r)
				return
			}
			serveFeed(`"pear"`, feedJSON)(w, r)
		})
		cache := t.TempDir()
		env := newTestEnv(t, withCache(cache))
		plum := Feed{BaseURL: srv.URL, Owner: "orchard", Repo: "plum-engine"}
		for range 2 {
			pears, err := env.client.Releases(context.Background(), srv.feed())
			if err != nil || len(pears.Releases) != 3 {
				t.Fatalf("Releases of the first feed = %+v, %v", pears, err)
			}
			plums, err := env.client.Releases(context.Background(), plum)
			if err != nil || len(plums.Releases) != 1 || plums.Releases[0].Tag != "b4021" {
				t.Fatalf("Releases of the second feed = %+v, %v", plums, err)
			}
		}
		if files := cacheFiles(t, cache); len(files) != 2 {
			t.Errorf("cache folder holds %q, want two files", files)
		}
	})

	t.Run("a cache file that cannot be used is replaced", func(t *testing.T) {
		broken := map[string]func(good []byte) []byte{
			"not JSON": func([]byte) []byte { return []byte("{not json") },
			"empty":    func([]byte) []byte { return nil },
			"another format": func(good []byte) []byte {
				return []byte(strings.Replace(string(good), fmt.Sprintf(`"format": %d`, feedCacheFormat), fmt.Sprintf(`"format": %d`, feedCacheFormat-1), 1))
			},
			"another feed": func(good []byte) []byte {
				return []byte(strings.Replace(string(good), "pear-engine/releases", "plum-engine/releases", 1))
			},
		}
		for name, breakIt := range broken {
			t.Run(name, func(t *testing.T) {
				srv := newFeedServer(t, serveFeed(`"feed-1"`, feedJSON))
				cache := t.TempDir()
				env := newTestEnv(t, withCache(cache))
				if _, err := env.client.Releases(context.Background(), srv.feed()); err != nil {
					t.Fatalf("Releases: %v", err)
				}
				path := filepath.Join(cache, cacheFiles(t, cache)[0])
				good, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				changed := breakIt(good)
				if string(changed) == string(good) {
					t.Fatal("the cache file did not change, so the test shows nothing")
				}
				if err := os.WriteFile(path, changed, 0o600); err != nil {
					t.Fatal(err)
				}

				got, err := env.client.Releases(context.Background(), srv.feed())
				if err != nil || got.FromCache || len(got.Releases) != 3 {
					t.Fatalf("Releases = %+v, %v, want the list from the server", got, err)
				}
				if got := srv.seen()[1].Header.Get("If-None-Match"); got != "" {
					t.Errorf("the request names the entity tag %q of a cache file that cannot be used", got)
				}
				// The good answer is in the file again.
				got, err = env.client.Releases(context.Background(), srv.feed())
				if err != nil || !got.FromCache {
					t.Errorf("Releases after the repair = %+v, %v, want the cached list", got, err)
				}
			})
		}
	})

	t.Run("an entity tag that is none is not sent", func(t *testing.T) {
		srv := newFeedServer(t, serveFeed("not-quoted", feedJSON))
		env := newTestEnv(t, withCache(t.TempDir()))
		for range 2 {
			got, err := env.client.Releases(context.Background(), srv.feed())
			if err != nil || got.FromCache {
				t.Fatalf("Releases = %+v, %v", got, err)
			}
		}
		if got := srv.seen()[1].Header.Get("If-None-Match"); got != "" {
			t.Errorf("If-None-Match = %q", got)
		}
	})

	t.Run("no cache folder, no file", func(t *testing.T) {
		srv := newFeedServer(t, serveFeed(`"feed-1"`, feedJSON))
		env := newTestEnv(t)
		t.Chdir(t.TempDir())
		for range 2 {
			got, err := env.client.Releases(context.Background(), srv.feed())
			if err != nil || got.FromCache {
				t.Fatalf("Releases = %+v, %v", got, err)
			}
		}
		if got := srv.seen()[1].Header.Get("If-None-Match"); got != "" {
			t.Errorf("If-None-Match = %q without a cache", got)
		}
		if files := cacheFiles(t, "."); len(files) != 0 {
			t.Errorf("the working folder holds %q", files)
		}
	})

	t.Run("a cache folder that cannot be made", func(t *testing.T) {
		srv := newFeedServer(t, serveFeed(`"feed-1"`, feedJSON))
		blocker := filepath.Join(t.TempDir(), "a-file")
		if err := os.WriteFile(blocker, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		env := newTestEnv(t, withCache(filepath.Join(blocker, "cache")))
		got, err := env.client.Releases(context.Background(), srv.feed())
		if err != nil || len(got.Releases) != 3 {
			t.Fatalf("Releases = %+v, %v, want the list: the cache is a help and not a need", got, err)
		}
		if !strings.Contains(env.logs.String(), "cannot be cached") {
			t.Errorf("the log does not say that the answer was not kept:\n%s", env.logs.String())
		}
	})
}

// The name of an asset comes from the publisher, and a caller joins it to a
// folder of its own. A name that is a path would put the file elsewhere.
func TestReleasesDropsAnAssetWhoseNameIsNoPlainFileName(t *testing.T) {
	bad := []string{
		"",
		".",
		"..",
		"../pear-engine-9.9.9-windows-arm64.zip",
		`..\pear-engine-9.9.9-windows-arm64.zip`,
		"startup/pear-engine-9.9.9-windows-arm64.zip",
		"/pear-engine-9.9.9-windows-arm64.zip",
		`\\files.example\share\pear-engine-9.9.9-windows-arm64.zip`,
		"C:pear-engine-9.9.9-windows-arm64.zip",
		"pear-engine-9.9.9-windows-arm64.zip:stream",
		"pear-engine-9.9.9\n-windows-arm64.zip",
		"pear-engine-9.9.9\x00-windows-arm64.zip",
		"pear-engine-9.9.9\x7f-windows-arm64.zip",
		"pear-engine-9.9.9\u0085-windows-arm64.zip",
		"pear-engine-9.9.9-windows-arm64.zip.",
		"pear-engine-9.9.9-windows-arm64.zip ",
		"pear-engine-9.9.9?-windows-arm64.zip",
		"NUL",
		"aux.9.9.9-windows-arm64.zip",
	}
	good := []string{
		"pear-engine-1.4.0-windows-arm64.zip",
		"SHA256SUMS",
		".hidden",
		"..pear",
		"pear engine (1).tar.gz",
		"birne-größe-梨.txt",
	}
	type wireAsset struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
		URL  string `json:"browser_download_url"`
	}
	type wireRelease struct {
		Tag    string      `json:"tag_name"`
		Assets []wireAsset `json:"assets"`
	}
	// The names that are refused come first, and they are spread over two
	// releases.
	releases := []wireRelease{{Tag: "v1.4.0"}, {Tag: "v1.3.0"}}
	for i, name := range slices.Concat(bad, good) {
		r := &releases[i%2]
		r.Assets = append(r.Assets, wireAsset{Name: name, Size: int64(100 + i), URL: fmt.Sprintf("https://downloads.example/orchard/%d", i)})
	}
	list, err := json.Marshal(releases)
	if err != nil {
		t.Fatal(err)
	}
	names := func(result FeedResult) []string {
		var names []string
		for _, r := range result.Releases {
			for _, a := range r.Assets {
				names = append(names, a.Name)
			}
		}
		slices.Sort(names)
		return names
	}
	want := slices.Clone(good)
	slices.Sort(want)

	srv := newFeedServer(t, serveFeed(`"feed-1"`, string(list)))
	cache := t.TempDir()
	env := newTestEnv(t, withCache(cache))
	got, err := env.client.Releases(context.Background(), srv.feed())
	if err != nil {
		t.Fatalf("Releases: %v", err)
	}
	if got.DroppedAssets != len(bad) {
		t.Errorf("DroppedAssets = %d, want %d", got.DroppedAssets, len(bad))
	}
	if kept := names(got); !slices.Equal(kept, want) {
		t.Errorf("assets = %q, want %q", kept, want)
	}
	if logs := env.logs.String(); !strings.Contains(logs, "level=WARN") || !strings.Contains(logs, fmt.Sprintf("dropped=%d", len(bad))) {
		t.Errorf("the log does not hold a warning with the number of the assets that were left out:\n%s", logs)
	}

	// This pattern fits a name with a path before it. With such names
	// left out, it fits one asset.
	var all []Asset
	for _, r := range got.Releases {
		all = append(all, r.Assets...)
	}
	picked, err := PickAsset(all, "*-windows-arm64.zip")
	if err != nil || picked.Name != "pear-engine-1.4.0-windows-arm64.zip" {
		t.Errorf("PickAsset = %+v, %v, want the asset with the plain name", picked, err)
	}

	// The cached list gives the same answer: after "not modified", and
	// without a request.
	for name, change := range map[string]func(*Options){
		"not modified": func(*Options) {},
		"offline":      func(o *Options) { o.Offline = true },
	} {
		t.Run(name, func(t *testing.T) {
			later := newTestEnv(t, withCache(cache), change)
			got, err := later.client.Releases(context.Background(), srv.feed())
			if err != nil || !got.FromCache {
				t.Fatalf("Releases = %+v, %v, want the cached list", got, err)
			}
			if got.DroppedAssets != len(bad) {
				t.Errorf("DroppedAssets = %d, want %d", got.DroppedAssets, len(bad))
			}
			if kept := names(got); !slices.Equal(kept, want) {
				t.Errorf("assets = %q, want %q", kept, want)
			}
		})
	}

	// The cache file is data from the disk. A name in it gets the same
	// check as a name from the server.
	t.Run("a cache file that another program changed", func(t *testing.T) {
		path := filepath.Join(cache, cacheFiles(t, cache)[0])
		kept, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		changed := strings.Replace(string(kept), `"SHA256SUMS"`, `"../SHA256SUMS"`, 1)
		if changed == string(kept) {
			t.Fatal("the cache file did not change, so the test shows nothing")
		}
		if err := os.WriteFile(path, []byte(changed), 0o600); err != nil {
			t.Fatal(err)
		}
		offline := newTestEnv(t, withCache(cache), func(o *Options) { o.Offline = true })
		got, err := offline.client.Releases(context.Background(), srv.feed())
		if err != nil {
			t.Fatalf("Releases: %v", err)
		}
		if got.DroppedAssets != len(bad)+1 {
			t.Errorf("DroppedAssets = %d, want %d", got.DroppedAssets, len(bad)+1)
		}
		if kept := names(got); slices.Contains(kept, "../SHA256SUMS") || len(kept) != len(good)-1 {
			t.Errorf("assets = %q, want the list without the changed name", kept)
		}
	})
}

func TestPlainFileName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"pear-engine-1.4.0-windows-arm64.zip", true},
		{"SHA256SUMS", true},
		{"a", true},
		{".hidden", true},
		{"..pear", true},
		{"pear..zip", true},
		{"pear engine.zip", true},
		{" pear.zip", true},
		{"梨.zip", true},
		{"console.zip", true},
		{"COM10", true},
		{"", false},
		{".", false},
		{"..", false},
		{"...", false},
		{"pear.", false},
		{"pear ", false},
		{"/", false},
		{"a/b", false},
		{"/a", false},
		{"a/", false},
		{`a\b`, false},
		{`\a`, false},
		{"C:", false},
		{"C:a", false},
		{"a:b", false},
		{"a\tb", false},
		{"a\rb", false},
		{"a\x00", false},
		{"a\x1fb", false},
		{"a\x7fb", false},
		{"a\u009fb", false},
		{"a\xffb", false},
		{"a?b", false},
		{"a*b", false},
		{"a<b", false},
		{"a>b", false},
		{"a|b", false},
		{`a"b`, false},
		{"CON", false},
		{"nul.zip", false},
		{"Com1", false},
		{"LPT9.tar.gz", false},
		{strings.Repeat("a", maxNameBytes+1), false},
	}
	for _, tt := range tests {
		if got := plainFileName(tt.name); got != tt.want {
			t.Errorf("plainFileName(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// A release feed is small. A server that is slow with it must not hold the
// caller up for as long as a download is allowed to take.
func TestReleasesHasATimeLimitOfItsOwn(t *testing.T) {
	// wait keeps an answer open until the client leaves. The limit ends
	// the test when the client never does.
	wait := func(r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(30 * time.Second):
		}
	}
	slow := map[string]http.HandlerFunc{
		"no answer": func(_ http.ResponseWriter, r *http.Request) { wait(r) },
		"a body that does not end": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "[")
			w.(http.Flusher).Flush()
			wait(r)
		},
	}
	for name, answer := range slow {
		t.Run(name, func(t *testing.T) {
			srv := newFeedServer(t, serveFeed(`"feed-1"`, feedJSON))
			cache := t.TempDir()
			first := newTestEnv(t, withCache(cache))
			if _, err := first.client.Releases(context.Background(), srv.feed()); err != nil {
				t.Fatalf("Releases: %v", err)
			}
			fetched := first.clock.Now()

			srv.set(answer)
			env := newTestEnv(t, withCache(cache), func(o *Options) { o.ReadTimeout = 250 * time.Millisecond })
			start := time.Now()
			got, err := env.client.Releases(context.Background(), srv.feed())
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Releases returned %v, want an error that wraps context.DeadlineExceeded", err)
			}
			if !strings.Contains(err.Error(), "no complete answer in 250ms") {
				t.Errorf("the error %q does not name the time limit", err)
			}
			if took := time.Since(start); took > 20*time.Second {
				t.Errorf("Releases took %v with a time limit of 250ms", took)
			}
			// The old list is still an answer.
			want := FeedResult{Releases: feedReleases(), FetchedAt: fetched, FromCache: true}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Releases =\n%+v\nwant\n%+v", got, want)
			}
			if n := len(srv.seen()); n != 2 {
				t.Errorf("the server saw %d requests, want 2: a slow answer is not asked for again", n)
			}
		})
	}

	// The end of the context of the caller is not the time limit.
	t.Run("the caller ends the call", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		srv := newFeedServer(t, func(_ http.ResponseWriter, r *http.Request) {
			cancel()
			wait(r)
		})
		env := newTestEnv(t, withCache(t.TempDir()))
		_, err := env.client.Releases(ctx, srv.feed())
		if !errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Releases returned %v, want context.Canceled", err)
		}
	})
}

func TestFeedURL(t *testing.T) {
	good := []struct {
		feed Feed
		want string
	}{
		{Feed{Owner: "orchard", Repo: "pear-engine"}, "https://api.github.com/repos/orchard/pear-engine/releases"},
		{Feed{BaseURL: "https://forge.example/api/v1", Owner: "orchard", Repo: "pear.engine_2"}, "https://forge.example/api/v1/repos/orchard/pear.engine_2/releases"},
		{Feed{BaseURL: "https://forge.example/api/v1/", Owner: "Orchard", Repo: "Pear-Engine"}, "https://forge.example/api/v1/repos/Orchard/Pear-Engine/releases"},
	}
	product := New(Options{})
	for _, tt := range good {
		u, err := product.feedURL(tt.feed)
		if err != nil {
			t.Errorf("%+v: %v", tt.feed, err)
			continue
		}
		if u.String() != tt.want {
			t.Errorf("%+v: address = %q, want %q", tt.feed, u, tt.want)
		}
	}

	// Only the Client of the tests reaches a server without a certificate.
	local := Feed{BaseURL: "http://127.0.0.1:3000", Owner: "o", Repo: "r"}
	if u, err := allowPlainHTTP(New(Options{})).feedURL(local); err != nil || u.String() != "http://127.0.0.1:3000/repos/o/r/releases" {
		t.Errorf("a test client: address = %v, %v", u, err)
	}
	if _, err := product.feedURL(local); !errors.Is(err, ErrInsecureURL) {
		t.Errorf("a client of the product returned %v for a base address without TLS, want ErrInsecureURL", err)
	}

	bad := []struct {
		name     string
		feed     Feed
		insecure bool
	}{
		{"no owner", Feed{Repo: "pear-engine"}, false},
		{"no repository", Feed{Owner: "orchard"}, false},
		{"a slash in the owner", Feed{Owner: "orchard/evil", Repo: "pear-engine"}, false},
		{"a parent folder as the repository", Feed{Owner: "orchard", Repo: ".."}, false},
		{"this folder as the owner", Feed{Owner: ".", Repo: "pear-engine"}, false},
		{"a query in the repository", Feed{Owner: "orchard", Repo: "pear?per_page=100"}, false},
		{"an escape in the repository", Feed{Owner: "orchard", Repo: "pear%2Fengine"}, false},
		{"a space in the owner", Feed{Owner: "or chard", Repo: "pear-engine"}, false},
		{"a name that is too long", Feed{Owner: strings.Repeat("a", 101), Repo: "pear-engine"}, false},
		{"a base address without TLS", Feed{BaseURL: "http://forge.example/api/v1", Owner: "o", Repo: "r"}, true},
		{"a base address with a user name", Feed{BaseURL: "https://user:word@forge.example", Owner: "o", Repo: "r"}, true},
		{"a base address with a query", Feed{BaseURL: "https://forge.example/api?token=query-secret", Owner: "o", Repo: "r"}, false},
		{"a base address with a fragment", Feed{BaseURL: "https://forge.example/api#x", Owner: "o", Repo: "r"}, false},
		{"a base address that cannot be read", Feed{BaseURL: "https://forge.example/%zz", Owner: "o", Repo: "r"}, false},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			// The transport of the test fails the test on any request.
			env := newTestEnv(t, withCache(t.TempDir()))
			_, err := env.client.Releases(context.Background(), tt.feed)
			if err == nil {
				t.Fatal("Releases succeeded")
			}
			if got := errors.Is(err, ErrInsecureURL); got != tt.insecure {
				t.Errorf("errors.Is(%v, ErrInsecureURL) = %v, want %v", err, got, tt.insecure)
			}
			for _, secret := range []string{"word", "query-secret"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error %q holds a secret of the address", err)
				}
			}
		})
	}
}

func TestReleasesFollowsARedirectOnTheSameRules(t *testing.T) {
	srv := newFeedServer(t, func(w http.ResponseWriter, r *http.Request) {
		// A repository that got a new name.
		if strings.Contains(r.URL.Path, "/old-name/") {
			w.Header().Set("Location", "/repos/orchard/pear-engine/releases")
			w.WriteHeader(http.StatusMovedPermanently)
			return
		}
		serveFeed(`"feed-1"`, feedJSON)(w, r)
	})
	env := newTestEnv(t)
	got, err := env.client.Releases(context.Background(), Feed{BaseURL: srv.URL, Owner: "orchard", Repo: "old-name"})
	if err != nil || len(got.Releases) != 3 {
		t.Fatalf("Releases = %+v, %v", got, err)
	}
	if reqs := srv.seen(); len(reqs) != 2 || reqs[1].Header.Get("Accept") == "" || reqs[1].Header.Get("Referer") != "" {
		t.Errorf("requests = %+v", reqs)
	}
}

func TestReleasesRefusesAnAnswerThatIsTooLarge(t *testing.T) {
	srv := newFeedServer(t, func(w http.ResponseWriter, r *http.Request) {
		// Half as much again as the limit, and then an end: a client that
		// reads without a limit must fail this test, not fill the memory.
		chunk := []byte("[" + strings.Repeat(" ", 1<<20))
		for sent := 0; sent < maxFeedBytes+maxFeedBytes/2 && r.Context().Err() == nil; sent += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	})
	env := newTestEnv(t, withCache(t.TempDir()))
	_, err := env.client.Releases(context.Background(), srv.feed())
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("Releases returned %v, want an error about the size", err)
	}
}

func TestParseReleases(t *testing.T) {
	t.Run("the fixture", func(t *testing.T) {
		got, _, err := parseReleases([]byte(feedJSON))
		if err != nil {
			t.Fatalf("parseReleases: %v", err)
		}
		if want := feedReleases(); !reflect.DeepEqual(got, want) {
			t.Errorf("parseReleases =\n%+v\nwant\n%+v", got, want)
		}
	})

	good := []struct {
		name string
		body string
		want []Release
	}{
		{"no release", `[]`, []Release{}},
		{"only drafts", `[{"tag_name": "v1", "draft": true}]`, []Release{}},
		{"a release without a tag", `[{"name": "nameless"}, {"tag_name": "v1"}]`, []Release{{Tag: "v1", Assets: []Asset{}}}},
		{"dates in forms that are not RFC 3339", `[{"tag_name": "v2", "published_at": "yesterday"}, {"tag_name": "v1", "published_at": 17}]`, nil},
		{"null where a list is", `[{"tag_name": "v1", "assets": null, "body": null, "name": null}]`, []Release{{Tag: "v1", Assets: []Asset{}}}},
		{"a very large asset", `[{"tag_name": "v1", "assets": [{"name": "pear.gguf", "size": 68719476736, "browser_download_url": "https://downloads.example/pear.gguf"}]}]`,
			[]Release{{Tag: "v1", Assets: []Asset{{Name: "pear.gguf", Size: 1 << 36, URL: "https://downloads.example/pear.gguf"}}}}},
	}
	for _, tt := range good {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := parseReleases([]byte(tt.body))
			if tt.want == nil {
				// A field of the wrong type fails the whole list. A text
				// that is no date does not.
				if err == nil {
					t.Errorf("parseReleases = %+v, want an error for a number where a text is", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseReleases: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseReleases = %+v, want %+v", got, tt.want)
			}
		})
	}

	t.Run("a date that is no date", func(t *testing.T) {
		got, _, err := parseReleases([]byte(`[{"tag_name": "v1", "published_at": "yesterday"}]`))
		if err != nil || len(got) != 1 || !got[0].PublishedAt.IsZero() {
			t.Errorf("parseReleases = %+v, %v, want the release with no date", got, err)
		}
	})

	for _, body := range []string{``, ` `, `null`, `{}`, `"text"`, `[1, 2]`, `[{"tag_name": 5}]`, `[{"tag_name": "v1"}`} {
		if got, _, err := parseReleases([]byte(body)); err == nil {
			t.Errorf("parseReleases(%q) = %+v, want an error", body, got)
		}
	}
	if got, _, err := parseReleases([]byte(" \r\n\t[ ]\n")); err != nil || len(got) != 0 {
		t.Errorf("parseReleases of an empty list with space around it = %+v, %v", got, err)
	}
}

// digestHex is the SHA-256 of an empty text, in lower case.
const digestHex = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// digestAssetList is a release with one asset of invented size. The digest
// field is put in as given; an empty value leaves the field out.
func digestAssetList(digestField string) string {
	field := ""
	if digestField != "" {
		field = `, "digest": ` + digestField
	}
	return fmt.Sprintf(`[{"tag_name": "v1.4.0", "assets": [
		{"name": "pear-engine-1.4.0-windows-arm64.zip", "size": 1024,
		 "browser_download_url": "https://downloads.example/orchard/pear-engine-1.4.0-windows-arm64.zip"%s}
	]}]`, field)
}

func TestAssetDigestTable(t *testing.T) {
	tests := []struct {
		name  string
		field string // the digest field as JSON text, or "" for no field
		want  string // the digest in lower case, or "" for none
	}{
		{"a good digest", `"sha256:` + digestHex + `"`, digestHex},
		{"upper-case hex", `"sha256:` + strings.ToUpper(digestHex) + `"`, digestHex},
		{"mixed-case hex", `"sha256:` + strings.ToUpper(digestHex[:10]) + digestHex[10:] + `"`, digestHex},
		{"a missing field", "", ""},
		{"an empty string", `""`, ""},
		{"null", `null`, ""},
		{"sha512", `"sha512:` + strings.Repeat("ab", 64) + `"`, ""},
		{"an upper-case algorithm name", `"SHA256:` + digestHex + `"`, ""},
		{"63 hex digits", `"sha256:` + digestHex[1:] + `"`, ""},
		{"65 hex digits", `"sha256:` + digestHex + `0"`, ""},
		{"a non-hex character", `"sha256:` + digestHex[:63] + `g"`, ""},
		{"a space inside", `"sha256:` + digestHex[:32] + ` ` + digestHex[33:] + `"`, ""},
		{"a leading space", `" sha256:` + digestHex + `"`, ""},
		{"a trailing space", `"sha256:` + digestHex + ` "`, ""},
		{"no prefix", `"` + digestHex + `"`, ""},
		{"a number", `12`, ""},
		{"a list", `["sha256:` + digestHex + `"]`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := parseReleases([]byte(digestAssetList(tt.field)))
			if err != nil {
				t.Fatalf("parseReleases: %v, want the release list read", err)
			}
			if len(got) != 1 || len(got[0].Assets) != 1 {
				t.Fatalf("parseReleases = %+v, want one release with one asset", got)
			}
			a := got[0].Assets[0]
			if a.Name != "pear-engine-1.4.0-windows-arm64.zip" || a.Size != 1024 {
				t.Errorf("asset = %+v, want its name and size", a)
			}
			if a.SHA256.Hex() != tt.want || a.SHA256.Has() != (tt.want != "") {
				t.Errorf("digest = %q (has %t), want %q", a.SHA256.Hex(), a.SHA256.Has(), tt.want)
			}
		})
	}
}

func TestAssetDigestTwoAssets(t *testing.T) {
	body := `[{"tag_name": "v1.4.0", "assets": [
		{"name": "pear-engine-1.4.0-windows-arm64.zip", "size": 1024, "digest": "sha256:` + digestHex + `"},
		{"name": "pear-engine-1.4.0-notes.txt", "size": 12}
	]}]`
	got, _, err := parseReleases([]byte(body))
	if err != nil {
		t.Fatalf("parseReleases: %v", err)
	}
	want := []Asset{
		{Name: "pear-engine-1.4.0-windows-arm64.zip", Size: 1024, SHA256: mustDigest(t, digestHex)},
		{Name: "pear-engine-1.4.0-notes.txt", Size: 12},
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0].Assets, want) {
		t.Errorf("assets = %+v, want %+v", got, want)
	}
	if !got[0].Assets[0].SHA256.Has() || got[0].Assets[1].SHA256.Has() {
		t.Errorf("Has = %t and %t, want true and false", got[0].Assets[0].SHA256.Has(), got[0].Assets[1].SHA256.Has())
	}
}

// mustDigest returns the digest of the text in the feed form.
func mustDigest(t *testing.T, hexText string) Digest {
	t.Helper()
	d, ok := parseDigest(digestPrefix + hexText)
	if !ok {
		t.Fatalf("parseDigest(%q) refused", hexText)
	}
	return d
}

func TestAssetDigestRead(t *testing.T) {
	srv := newFeedServer(t, serveFeed("", digestAssetList(`"sha256:`+strings.ToUpper(digestHex)+`"`)))
	env := newTestEnv(t)
	got, err := env.client.Releases(context.Background(), srv.feed())
	if err != nil {
		t.Fatalf("Releases: %v", err)
	}
	if len(got.Releases) != 1 || len(got.Releases[0].Assets) != 1 {
		t.Fatalf("Releases = %+v, want one asset", got.Releases)
	}
	if d := got.Releases[0].Assets[0].SHA256; d.Hex() != digestHex || !d.Has() {
		t.Errorf("digest = %q, want %q", d.Hex(), digestHex)
	}
}

func TestAssetDigestCached(t *testing.T) {
	srv := newFeedServer(t, serveFeed(`"feed-d"`, digestAssetList(`"sha256:`+digestHex+`"`)))
	cache := t.TempDir()
	env := newTestEnv(t, withCache(cache))
	first, err := env.client.Releases(context.Background(), srv.feed())
	if err != nil {
		t.Fatalf("Releases: %v", err)
	}
	// The second call sends the entity tag, so the server answers "not
	// modified" and the answer comes from the cache file.
	second, err := env.client.Releases(context.Background(), srv.feed())
	if err != nil {
		t.Fatalf("Releases from the cache: %v", err)
	}
	if !second.FromCache {
		t.Fatalf("second answer FromCache = false, want the cached list")
	}
	for name, r := range map[string]FeedResult{"fresh": first, "cached": second} {
		if d := r.Releases[0].Assets[0].SHA256; d.Hex() != digestHex || !d.Has() {
			t.Errorf("%s digest = %q, want %q", name, d.Hex(), digestHex)
		}
	}
}

func TestAssetDigestJSON(t *testing.T) {
	none, err := json.Marshal(Digest{})
	if err != nil || string(none) != `""` {
		t.Errorf("json of no digest = %s, %v, want \"\"", none, err)
	}
	var back Digest
	if err := json.Unmarshal(none, &back); err != nil || back.Has() {
		t.Errorf("no digest read back = %+v, %v", back, err)
	}
	set := mustDigest(t, digestHex)
	raw, err := json.Marshal(set)
	if err != nil || string(raw) != `"sha256:`+digestHex+`"` {
		t.Fatalf("json of a digest = %s, %v", raw, err)
	}
	var again Digest
	if err := json.Unmarshal(raw, &again); err != nil || again != set {
		t.Errorf("digest read back = %+v, %v, want %+v", again, err, set)
	}
	// A value that the form does not accept gives no digest, and is not an
	// error, so a cache file with one is still read.
	var bad Digest
	if err := json.Unmarshal([]byte(`"sha512:abc"`), &bad); err != nil || bad.Has() {
		t.Errorf("bad digest read = %+v, %v, want no digest and no error", bad, err)
	}
}

func TestRateLimit(t *testing.T) {
	now := newFakeClock().Now()
	answer := func(status int, header map[string]string) *http.Response {
		h := http.Header{}
		for name, value := range header {
			h.Set(name, value)
		}
		return &http.Response{StatusCode: status, Header: h}
	}
	if at, limited := rateLimit(answer(http.StatusOK, map[string]string{"X-RateLimit-Remaining": "0"}), now); limited || !at.IsZero() {
		t.Errorf("a 200 with no quota left is seen as a rate limit")
	}
	if at, limited := rateLimit(answer(http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "-5"}), now); !limited || !at.IsZero() {
		t.Errorf("a negative reset time: %v, %v", at, limited)
	}
}
