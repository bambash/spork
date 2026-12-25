package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fetch"
)

const (
	testToken     = "hf_InventedTestToken0123456789"
	testUserAgent = "spork/1.2.3-test"
)

// testServer is a local Hub: a TLS server that answers from a table of
// paths and records each request. httptest TLS servers share one test
// certificate, so the client of one server trusts every other.
type testServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []*http.Request
}

func newTestServer(t *testing.T, routes map[string]http.HandlerFunc) *testServer {
	t.Helper()
	s := &testServer{}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r.Clone(context.Background()))
		s.mu.Unlock()
		if handler, ok := routes[r.URL.Path]; ok {
			handler(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *testServer) seen() []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// newTestClient returns a Client of srv whose token function returns
// token. With logs set, the records of the client and of fetch go there.
// fetch does not sleep between tries.
func newTestClient(t *testing.T, srv *httptest.Server, token string, logs *bytes.Buffer) *Client {
	t.Helper()
	return newTestClientFunc(t, srv, func() string { return token }, logs)
}

// newTestClientFunc is newTestClient with a token function of the caller.
func newTestClientFunc(t *testing.T, srv *httptest.Server, token func() string, logs *bytes.Buffer) *Client {
	t.Helper()
	var logger *slog.Logger
	if logs != nil {
		logger = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	f := fetch.New(fetch.Options{
		HTTPClient: srv.Client(),
		UserAgent:  testUserAgent,
		Logger:     logger,
		Sleep:      func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
	c, err := New(Options{Fetch: f, BaseURL: srv.URL, Token: token, Logger: logger})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func jsonAnswer(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}
}

func statusAnswer(status int, header ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i+1 < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		w.WriteHeader(status)
	}
}

func wantHubError(t *testing.T, err error, code string) *Error {
	t.Helper()
	var hubErr *Error
	if !errors.As(err, &hubErr) || hubErr.Code != code {
		t.Fatalf("error = %v, want the code %s", err, code)
	}
	return hubErr
}

const (
	repoPath = "/api/models/mapleworks/heron-7b-gguf/revision/main"
	cardPath = "/mapleworks/heron-7b-gguf/resolve/main/README.md"
)

func TestNewRefusesABaseAddressThatIsNotHTTPS(t *testing.T) {
	f := fetch.New(fetch.Options{})
	for _, base := range []string{
		"http://x.example", "https://", "https://u:p@x.example", "https://x.example/api",
		"https://x.example?q=1", "ftp://x.example",
	} {
		if _, err := New(Options{Fetch: f, BaseURL: base}); err == nil {
			t.Errorf("New(%q) succeeded, want an error", base)
		}
	}
	if _, err := New(Options{BaseURL: "https://x.example"}); err == nil {
		t.Error("New without a fetch client succeeded, want an error")
	}
	if _, err := New(Options{Fetch: f}); err != nil {
		t.Errorf("New with an empty base address: %v", err)
	}
}

func TestSearchSendsTheQueryToTheHubOnly(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{"/api/models": jsonAnswer(`[]`)})
	c := newTestClient(t, srv.Server, testToken, nil)
	if _, err := c.Search(context.Background(), SearchQuery{Text: "heron", Format: apitypes.HubFormatGGUF, Task: "text-generation"}); err != nil {
		t.Fatalf("Search: %v", err)
	}
	seen := srv.seen()
	if len(seen) != 1 {
		t.Fatalf("requests = %d, want 1", len(seen))
	}
	r := seen[0]
	want := "direction=-1&filter=gguf&limit=30&pipeline_tag=text-generation&search=heron&sort=downloads"
	if r.URL.Path != "/api/models" || r.URL.RawQuery != want {
		t.Errorf("request = %s?%s, want /api/models?%s", r.URL.Path, r.URL.RawQuery, want)
	}
	if r.Header.Get("User-Agent") != testUserAgent {
		t.Errorf("User-Agent = %q, want %q", r.Header.Get("User-Agent"), testUserAgent)
	}
	if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
		t.Errorf("search sent Authorization %q or Cookie %q, want neither", r.Header.Get("Authorization"), r.Header.Get("Cookie"))
	}
}

func TestSearchMapsTheFilters(t *testing.T) {
	tests := []struct {
		name  string
		query SearchQuery
		want  map[string]string
	}{
		{"pack", SearchQuery{Format: apitypes.HubFormatPack}, map[string]string{"filter": "basalt"}},
		{"safetensors", SearchQuery{Format: apitypes.HubFormatSafetensors}, map[string]string{"filter": "safetensors"}},
		{"any", SearchQuery{}, map[string]string{"filter": ""}},
		{"likes", SearchQuery{Sort: apitypes.HubSortLikes}, map[string]string{"sort": "likes"}},
		{"updated", SearchQuery{Sort: apitypes.HubSortUpdated}, map[string]string{"sort": "lastModified"}},
		{"trending", SearchQuery{Sort: apitypes.HubSortTrending}, map[string]string{"sort": "trendingScore"}},
		{"empty text", SearchQuery{Text: ""}, map[string]string{"search": ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newTestServer(t, map[string]http.HandlerFunc{"/api/models": jsonAnswer(`[]`)})
			c := newTestClient(t, srv.Server, "", nil)
			if _, err := c.Search(context.Background(), tt.query); err != nil {
				t.Fatalf("Search: %v", err)
			}
			q := srv.seen()[0].URL.Query()
			for key, value := range tt.want {
				if value == "" {
					if q.Has(key) {
						t.Errorf("query has %s = %q, want no %s", key, q.Get(key), key)
					}
					continue
				}
				if q.Get(key) != value {
					t.Errorf("query %s = %q, want %q", key, q.Get(key), value)
				}
			}
		})
	}
}

func TestRepoSendsTheTokenToTheHub(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{repoPath: jsonAnswer(ggufRepoAnswer)})
	c := newTestClient(t, srv.Server, testToken, nil)
	got, err := c.Repo(context.Background(), "mapleworks/heron-7b-gguf", "")
	if err != nil {
		t.Fatalf("Repo: %v", err)
	}
	r := srv.seen()[0]
	if r.Header.Get("Authorization") != "Bearer "+testToken {
		t.Errorf("Authorization = %q, want the bearer token", r.Header.Get("Authorization"))
	}
	if r.URL.Query().Get("blobs") != "true" {
		t.Errorf("query = %q, want blobs=true", r.URL.RawQuery)
	}
	if !got.TokenPresent {
		t.Error("TokenPresent = false, want true")
	}
}

func TestRepoSendsALongTokenWhole(t *testing.T) {
	token := longToken(870)
	srv := newTestServer(t, map[string]http.HandlerFunc{repoPath: jsonAnswer(ggufRepoAnswer)})
	c := newTestClient(t, srv.Server, token, nil)
	if _, err := c.Repo(context.Background(), "mapleworks/heron-7b-gguf", ""); err != nil {
		t.Fatalf("Repo: %v", err)
	}
	if h := srv.seen()[0].Header.Get("Authorization"); h != "Bearer "+token {
		t.Errorf("Authorization holds %d bytes, want the bearer of the 870-byte token", len(h))
	}
}

func TestNoTokenMeansNoHeader(t *testing.T) {
	for _, token := range []string{"", "has space"} {
		srv := newTestServer(t, map[string]http.HandlerFunc{repoPath: jsonAnswer(ggufRepoAnswer)})
		c := newTestClient(t, srv.Server, token, nil)
		got, err := c.Repo(context.Background(), "mapleworks/heron-7b-gguf", "")
		if err != nil {
			t.Fatalf("Repo with token %q: %v", token, err)
		}
		if h := srv.seen()[0].Header.Get("Authorization"); h != "" {
			t.Errorf("token %q: Authorization = %q, want none", token, h)
		}
		if got.TokenPresent {
			t.Errorf("token %q: TokenPresent = true, want false", token)
		}
	}
}

func TestTheTokenIsReadAtEachRequest(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{repoPath: jsonAnswer(ggufRepoAnswer)})
	tokens := []string{"hf_first0001", "hf_second002"}
	next := 0
	c := newTestClientFunc(t, srv.Server, func() string {
		token := tokens[next]
		next++
		return token
	}, nil)
	for range tokens {
		if _, err := c.Repo(context.Background(), "mapleworks/heron-7b-gguf", ""); err != nil {
			t.Fatalf("Repo: %v", err)
		}
	}
	seen := srv.seen()
	for i, want := range tokens {
		if got := seen[i].Header.Get("Authorization"); got != "Bearer "+want {
			t.Errorf("request %d: Authorization = %q, want the bearer of %q", i, got, want)
		}
	}
}

func TestTheTokenIsNotSentAfterARedirectToAnotherHost(t *testing.T) {
	b := newTestServer(t, map[string]http.HandlerFunc{
		"/README.md": jsonAnswer("# Card"),
	})
	a := newTestServer(t, map[string]http.HandlerFunc{
		cardPath: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, b.URL+"/README.md", http.StatusTemporaryRedirect)
		},
	})
	c := newTestClient(t, a.Server, testToken, nil)
	got, err := c.Card(context.Background(), "mapleworks/heron-7b-gguf", "")
	if err != nil {
		t.Fatalf("Card: %v", err)
	}
	if !got.Present || got.Text != "# Card" {
		t.Errorf("card = %+v, want present with the text of the other host", got)
	}
	if h := a.seen()[0].Header.Get("Authorization"); h != "Bearer "+testToken {
		t.Errorf("first host: Authorization = %q, want the bearer token", h)
	}
	if h := b.seen()[0].Header.Get("Authorization"); h != "" {
		t.Errorf("redirect host: Authorization = %q, want none", h)
	}
}

func TestTheTokenNeverAppearsInALogAnErrorOrAnAnswer(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		repoPath:      statusAnswer(http.StatusForbidden),
		cardPath:      statusAnswer(http.StatusInternalServerError),
		"/api/models": jsonAnswer(searchAnswer),
		"/api/models/mapleworks/heron-7b/revision/main": jsonAnswer(checkpointRepoAnswer),
	})
	var logs bytes.Buffer
	c := newTestClient(t, srv.Server, testToken, &logs)
	ctx := context.Background()

	var errs []error
	_, err := c.Repo(ctx, "mapleworks/heron-7b-gguf", "")
	errs = append(errs, err)
	_, err = c.Card(ctx, "mapleworks/heron-7b-gguf", "")
	errs = append(errs, err)
	search, err := c.Search(ctx, SearchQuery{})
	errs = append(errs, err)
	repo, err := c.Repo(ctx, "mapleworks/heron-7b", "")
	errs = append(errs, err)

	for _, e := range errs {
		if e != nil && strings.Contains(e.Error(), testToken) {
			t.Errorf("an error holds the token: %v", e)
		}
	}
	for _, v := range []any{search, repo} {
		out, _ := json.Marshal(v)
		if strings.Contains(string(out), testToken) {
			t.Errorf("an answer holds the token: %s", out)
		}
	}
	if strings.Contains(logs.String(), testToken) {
		t.Errorf("the log holds the token:\n%s", logs.String())
	}
}

func TestRateLimitAnswers(t *testing.T) {
	t.Run("with Retry-After", func(t *testing.T) {
		srv := newTestServer(t, map[string]http.HandlerFunc{"/api/models": statusAnswer(http.StatusTooManyRequests, "Retry-After", "3600")})
		c := newTestClient(t, srv.Server, "", nil)
		_, err := c.Search(context.Background(), SearchQuery{})
		hubErr := wantHubError(t, err, apitypes.CodeHubRateLimited)
		if hubErr.RetryAt.IsZero() {
			t.Error("RetryAt is zero, want the time that the Hub named")
		}
	})
	t.Run("without Retry-After", func(t *testing.T) {
		srv := newTestServer(t, map[string]http.HandlerFunc{"/api/models": statusAnswer(http.StatusTooManyRequests)})
		c := newTestClient(t, srv.Server, "", nil)
		_, err := c.Search(context.Background(), SearchQuery{})
		wantHubError(t, err, apitypes.CodeHubRateLimited)
		if n := len(srv.seen()); n != 6 {
			t.Errorf("requests = %d, want 6 tries", n)
		}
	})
}

func TestAnAnswerOverTheSizeLimitIsRefused(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api/models": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, strings.Repeat(" ", maxSearchBytes+1))
		},
		cardPath: func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, strings.Repeat("x", maxCardBytes+1))
		},
	})
	c := newTestClient(t, srv.Server, "", nil)
	_, err := c.Search(context.Background(), SearchQuery{})
	wantHubError(t, err, apitypes.CodeHubAnswerTooLarge)
	_, err = c.Card(context.Background(), "mapleworks/heron-7b-gguf", "")
	wantHubError(t, err, apitypes.CodeHubAnswerTooLarge)
}

func TestAHubThatCannotBeReachedIsOffline(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{"/api/models": jsonAnswer(`[]`)})
	c := newTestClient(t, srv.Server, "", nil)
	srv.Close()
	_, err := c.Search(context.Background(), SearchQuery{})
	wantHubError(t, err, apitypes.CodeHubOffline)
}

func TestStatusesHaveTheirCodes(t *testing.T) {
	repo := []struct {
		status int
		code   string
	}{
		{http.StatusUnauthorized, apitypes.CodeHubNotFound},
		{http.StatusForbidden, apitypes.CodeHubGated},
		{http.StatusNotFound, apitypes.CodeHubNotFound},
		{http.StatusInternalServerError, apitypes.CodeHubOffline},
		{418, apitypes.CodeHubBadAnswer},
	}
	for _, tt := range repo {
		srv := newTestServer(t, map[string]http.HandlerFunc{repoPath: statusAnswer(tt.status)})
		c := newTestClient(t, srv.Server, "", nil)
		_, err := c.Repo(context.Background(), "mapleworks/heron-7b-gguf", "")
		wantHubError(t, err, tt.code)
	}
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		srv := newTestServer(t, map[string]http.HandlerFunc{cardPath: statusAnswer(status)})
		c := newTestClient(t, srv.Server, "", nil)
		_, err := c.Card(context.Background(), "mapleworks/heron-7b-gguf", "")
		wantHubError(t, err, apitypes.CodeHubGated)
	}
	srv := newTestServer(t, map[string]http.HandlerFunc{})
	c := newTestClient(t, srv.Server, "", nil)
	card, err := c.Card(context.Background(), "mapleworks/heron-7b-gguf", "")
	if err != nil || card.Present {
		t.Errorf("Card of a repo with no README = %+v, %v; want not present and no error", card, err)
	}
}

func TestACallerThatGoesAwayGetsItsOwnError(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{repoPath: jsonAnswer(ggufRepoAnswer)})
	c := newTestClient(t, srv.Server, "", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.Repo(ctx, "mapleworks/heron-7b-gguf", "")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want the context error of the caller", err)
	}
	var hubErr *Error
	if errors.As(err, &hubErr) {
		t.Errorf("error = %v, want no hub error for a caller that went away", err)
	}
}
