package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// noCalls is a Doer that fails the test when a request reaches it.
type noCalls struct{ t *testing.T }

func (n noCalls) Do(req *http.Request) (*http.Response, error) {
	n.t.Errorf("a request was sent to %s", req.URL.Host)
	return nil, errors.New("no request may be sent")
}

// refusing returns a client whose connections are refused, as they are on a
// port where nobody listens. It opens no connection, so a request cannot
// reach a program that took the port in the meantime.
func refusing() *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
		},
	}}
}

// nobodyListens is an endpoint for the refusing client.
func nobodyListens() Endpoint {
	return Endpoint{BaseURL: "http://127.0.0.1:49152", Key: NewSecret(testKey)}
}

func TestGetSendsTheKeyAndReturnsTheAnswer(t *testing.T) {
	type seen struct{ auth, path, query, method string }
	requests := make(chan seen, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- seen{r.Header.Get("Authorization"), r.URL.Path, r.URL.RawQuery, r.Method}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"loading"}`))
	}))
	defer srv.Close()

	ep := Endpoint{BaseURL: srv.URL, Key: NewSecret(testKey)}
	status, body, err := Get(context.Background(), srv.Client(), ep, "/metrics?format=prometheus", 1024)
	if err != nil {
		t.Fatal(err)
	}
	// A status that is not 200 is an answer, not an error: the adapter reads it.
	if status != http.StatusServiceUnavailable || string(body) != `{"status":"loading"}` {
		t.Errorf("answer = %d %q", status, body)
	}
	got := <-requests
	if got.auth != "Bearer "+testKey {
		t.Error("the request did not carry the key as a bearer token")
	}
	if got.method != http.MethodGet || got.path != "/metrics" || got.query != "format=prometheus" {
		t.Errorf("request = %s %s?%s", got.method, got.path, got.query)
	}

	ep.Key = Secret{}
	if _, _, err := Get(context.Background(), srv.Client(), ep, "/health", 1024); err != nil {
		t.Fatal(err)
	}
	if got := <-requests; got.auth != "" {
		t.Error("an endpoint with no key must send no credentials")
	}
}

func TestGetLimitsTheBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 100)))
	}))
	defer srv.Close()
	ep := Endpoint{BaseURL: srv.URL}

	if _, body, err := Get(context.Background(), srv.Client(), ep, "/metrics", 100); err != nil || len(body) != 100 {
		t.Errorf("a body at the limit: %d bytes, %v", len(body), err)
	}
	if _, body, err := Get(context.Background(), srv.Client(), ep, "/metrics", 99); err == nil || body != nil {
		t.Errorf("a body over the limit must be an error, got %d bytes", len(body))
	}
}

func TestGetRefusesAnAddressThatIsNotLoopback(t *testing.T) {
	for _, base := range []string{
		"http://192.0.2.7:49152",
		"http://[2001:db8::7]:49152",
		"http://engine.invalid:49152",
		"http://localhost:49152", // a name can resolve to another machine
		"http://0.0.0.0:49152",
		// Other spellings of loopback. No engine of Spork listens there.
		"http://127.0.0.2:49152",
		"http://[::ffff:127.0.0.1]:49152",
		"http://[0:0:0:0:0:0:0:1]:49152",
		// The loopback address as the user name of another host.
		"http://127.0.0.1@engine.invalid:49152",
		"",
		"://bad",
	} {
		ep := Endpoint{BaseURL: base, Key: NewSecret(testKey)}
		_, _, err := Get(context.Background(), noCalls{t}, ep, "/health", 1024)
		if err == nil {
			t.Errorf("Get sent the key to %q", base)
			continue
		}
		if strings.Contains(err.Error(), testKey) {
			t.Errorf("the error for %q holds the key", base)
		}
	}
}

// A masked key holds no key. Get says so and sends nothing: a request with
// no key would only bring the refusal of the engine.
func TestGetRefusesAMaskedKey(t *testing.T) {
	ep := Endpoint{BaseURL: "http://127.0.0.1:49152", Key: NewSecret(Mask)}
	_, _, err := Get(context.Background(), noCalls{t}, ep, "/metrics", 1024)
	if err == nil || !strings.Contains(err.Error(), "masked") {
		t.Errorf("Get gave %v for an endpoint with a masked key, want an error that names the masked key", err)
	}
	if errors.Is(err, ErrNoAnswer) {
		t.Error("a masked key reads as an engine that does not answer")
	}
}

func TestGetStopsWithTheContext(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := Get(ctx, srv.Client(), Endpoint{BaseURL: srv.URL, Key: NewSecret(testKey)}, "/health", 1024)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want the context error", err)
	}
}

func TestGetSaysWhenTheEngineDoesNotAnswer(t *testing.T) {
	// The engine accepts the connection and ends it with no answer.
	hangsUp := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	defer hangsUp.Close()

	// The engine ends the connection in the middle of its answer.
	breaks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("half"))
		panic(http.ErrAbortHandler)
	}))
	defer breaks.Close()

	client := NewClient(5 * time.Second)
	defer client.CloseIdleConnections()
	tests := []struct {
		name   string
		client Doer
		ep     Endpoint
	}{
		{"a refused connection", refusing(), nobodyListens()},
		{"a dropped request", client, Endpoint{BaseURL: hangsUp.URL}},
		{"a half-sent answer", client, Endpoint{BaseURL: breaks.URL}},
	}
	for _, tc := range tests {
		_, _, err := Get(context.Background(), tc.client, tc.ep, "/health", 1024)
		if !errors.Is(err, ErrNoAnswer) {
			t.Errorf("%s: error = %v, want ErrNoAnswer", tc.name, err)
		}
	}
}

func TestGetKeepsOtherErrorsApartFromNoAnswer(t *testing.T) {
	long := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 100)))
	}))
	defer long.Close()

	// The caller gave up. That says nothing about the engine.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Get(ended, long.Client(), Endpoint{BaseURL: long.URL}, "/health", 1024); err == nil || errors.Is(err, ErrNoAnswer) {
		t.Errorf("an ended context: error = %v, want an error that is not ErrNoAnswer", err)
	}
	// The engine answered, with too much.
	if _, _, err := Get(context.Background(), long.Client(), Endpoint{BaseURL: long.URL}, "/health", 10); err == nil || errors.Is(err, ErrNoAnswer) {
		t.Errorf("a body over the limit: error = %v, want an error that is not ErrNoAnswer", err)
	}
	// No request was sent.
	if _, _, err := Get(context.Background(), noCalls{t}, Endpoint{BaseURL: "http://192.0.2.7:49152"}, "/health", 10); err == nil || errors.Is(err, ErrNoAnswer) {
		t.Errorf("an address that is not loopback: error = %v, want an error that is not ErrNoAnswer", err)
	}
}

func TestGetErrorHoldsNoKey(t *testing.T) {
	_, _, err := Get(context.Background(), refusing(), nobodyListens(), "/health", 1024)
	if err == nil {
		t.Fatal("a refused connection must be an error")
	}
	if strings.Contains(err.Error(), testKey) {
		t.Error("the error of a failed request holds the key")
	}
}

func TestNewClientFollowsNoRedirect(t *testing.T) {
	// The target of the redirect must never get the request, because the
	// request carries the key.
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the client followed a redirect")
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/elsewhere", http.StatusFound)
	}))
	defer srv.Close()

	client := NewClient(5 * time.Second)
	status, _, err := Get(context.Background(), client, Endpoint{BaseURL: srv.URL, Key: NewSecret(testKey)}, "/health", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusFound {
		t.Errorf("status = %d, want the redirect itself as the answer", status)
	}
	if client.Timeout != 5*time.Second {
		t.Errorf("timeout = %v, want 5s", client.Timeout)
	}
}

func TestNewClientUsesNoProxy(t *testing.T) {
	transport, ok := NewClient(time.Second).Transport.(*http.Transport)
	if !ok {
		t.Fatal("the client has no transport of its own")
	}
	if transport.Proxy != nil {
		t.Error("the client reads a proxy from the environment")
	}
}

func TestPostSendsTheBodyAndTheKey(t *testing.T) {
	type seen struct{ auth, contentType, method, path, body string }
	requests := make(chan seen, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		requests <- seen{r.Header.Get("Authorization"), r.Header.Get("Content-Type"), r.Method, r.URL.Path, string(data)}
		_, _ = w.Write([]byte(`{"prompt":"x"}`))
	}))
	defer srv.Close()

	ep := Endpoint{BaseURL: srv.URL, Key: NewSecret(testKey)}
	status, body, err := Post(context.Background(), srv.Client(), ep, "/apply-template", []byte(`{"a":1}`), 1024)
	if err != nil || status != http.StatusOK || string(body) != `{"prompt":"x"}` {
		t.Fatalf("answer = %d %q, error = %v", status, body, err)
	}
	got := <-requests
	if got.auth != "Bearer "+testKey {
		t.Error("the request did not carry the key as a bearer token")
	}
	if got.contentType != "application/json" || got.method != http.MethodPost || got.path != "/apply-template" || got.body != `{"a":1}` {
		t.Errorf("request = %s %s %q with %q", got.method, got.path, got.body, got.contentType)
	}

	ep.Key = Secret{}
	if _, _, err := Post(context.Background(), srv.Client(), ep, "/apply-template", []byte(`{}`), 1024); err != nil {
		t.Fatal(err)
	}
	if got := <-requests; got.auth != "" {
		t.Error("an endpoint with no key must send no credentials")
	}
}

func TestPostRefusesWhatGetRefuses(t *testing.T) {
	for _, base := range []string{"http://192.0.2.7:49152", "http://localhost:49152", "://bad"} {
		ep := Endpoint{BaseURL: base, Key: NewSecret(testKey)}
		if _, _, err := Post(context.Background(), noCalls{t}, ep, "/apply-template", []byte(`{}`), 1024); err == nil {
			t.Errorf("Post sent the key to %q", base)
		}
	}
	ep := Endpoint{BaseURL: "http://127.0.0.1:49152", Key: NewSecret(Mask)}
	if _, _, err := Post(context.Background(), noCalls{t}, ep, "/apply-template", []byte(`{}`), 1024); err == nil || !strings.Contains(err.Error(), "masked") {
		t.Errorf("a masked key: error = %v, want an error that names the masked key", err)
	}
}

func TestPostLimitsTheAnswerAndSaysWhenNoOneAnswers(t *testing.T) {
	long := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 100)))
	}))
	defer long.Close()
	ep := Endpoint{BaseURL: long.URL}
	if _, body, err := Post(context.Background(), long.Client(), ep, "/apply-template", []byte(`{}`), 100); err != nil || len(body) != 100 {
		t.Errorf("an answer at the limit: %d bytes, %v", len(body), err)
	}
	if _, body, err := Post(context.Background(), long.Client(), ep, "/apply-template", []byte(`{}`), 99); err == nil || body != nil {
		t.Errorf("an answer over the limit must be an error, got %d bytes", len(body))
	}
	_, _, err := Post(context.Background(), refusing(), nobodyListens(), "/apply-template", []byte(`{}`), 1024)
	if !errors.Is(err, ErrNoAnswer) {
		t.Errorf("no listener: error = %v, want ErrNoAnswer", err)
	}
}
