package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// keyServer is a server on loopback that answers by whether a request carries
// the key. It records each request.
type keyServer struct {
	answer func(withKey bool) (int, string)

	mu      sync.Mutex
	withKey []bool
}

func (s *keyServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	withKey := r.Header.Get("Authorization") != ""
	s.mu.Lock()
	s.withKey = append(s.withKey, withKey)
	s.mu.Unlock()
	status, body := s.answer(withKey)
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// requests returns how many requests reached the server, and how many of
// them carried the key.
func (s *keyServer) requests() (total, keyed int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.withKey {
		if k {
			keyed++
		}
	}
	return len(s.withKey), keyed
}

// endpointOf returns the endpoint of a test server on loopback.
func endpointOf(t *testing.T, srv *httptest.Server, key Secret) Endpoint {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("read the address of the test server: %v", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("read the port of the test server: %v", err)
	}
	return NewEndpoint(u.Hostname(), port, key)
}

// statusByKey answers bare without the key and keyed with the key.
func statusByKey(bare, keyed int) func(bool) (int, string) {
	return func(withKey bool) (int, string) {
		if withKey {
			return keyed, ""
		}
		return bare, ""
	}
}

func TestAsksForKey(t *testing.T) {
	cases := map[string]struct {
		answer  func(withKey bool) (int, string)
		limit   int64
		want    bool
		wantErr bool
	}{
		"401 then 200 with the key":     {answer: statusByKey(401, 200), want: true},
		"403 then 200 with the key":     {answer: statusByKey(403, 200), want: true},
		"200 without the key":           {answer: statusByKey(200, 200)},
		"401 both times":                {answer: statusByKey(401, 401)},
		"401 then 404 with the key":     {answer: statusByKey(401, 404)},
		"401 then 500 with the key":     {answer: statusByKey(401, 500)},
		"404 without the key":           {answer: statusByKey(404, 200)},
		"500 without the key":           {answer: statusByKey(500, 200)},
		"the keyed answer over a limit": {answer: func(k bool) (int, string) { return map[bool]int{false: 401, true: 200}[k], strings.Repeat("x", 64) }, limit: 16, wantErr: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ts := httptest.NewServer(&keyServer{answer: tc.answer})
			defer ts.Close()
			limit := tc.limit
			if limit == 0 {
				limit = 1 << 10
			}
			ep := endpointOf(t, ts, NewSecret("test-key-1"))
			got, err := AsksForKey(context.Background(), NewClient(5*time.Second), ep, "/v1/models", limit)
			if tc.wantErr {
				if err == nil {
					t.Fatal("AsksForKey: no error, want one")
				}
				return
			}
			if err != nil {
				t.Fatalf("AsksForKey: %v", err)
			}
			if got != tc.want {
				t.Errorf("AsksForKey = %v, want %v", got, tc.want)
			}
		})
	}
}

// A server that answers 200 without the key must not get the key at all.
func TestAsksForKeyNeverSendsTheKeyWithoutARefusal(t *testing.T) {
	srv := &keyServer{answer: statusByKey(200, 200)}
	ts := httptest.NewServer(srv)
	defer ts.Close()
	ep := endpointOf(t, ts, NewSecret("test-key-2"))
	if _, err := AsksForKey(context.Background(), NewClient(5*time.Second), ep, "/v1/models", 1<<10); err != nil {
		t.Fatalf("AsksForKey: %v", err)
	}
	if _, keyed := srv.requests(); keyed != 0 {
		t.Errorf("%d requests carried the key, want none", keyed)
	}
}

func TestAsksForKeyRefusesAnEmptyOrMaskedKey(t *testing.T) {
	srv := &keyServer{answer: statusByKey(401, 200)}
	ts := httptest.NewServer(srv)
	defer ts.Close()
	for name, key := range map[string]Secret{
		"empty":  {},
		"masked": NewSecret(Mask),
	} {
		t.Run(name, func(t *testing.T) {
			ep := endpointOf(t, ts, key)
			if _, err := AsksForKey(context.Background(), NewClient(5*time.Second), ep, "/v1/models", 1<<10); err == nil {
				t.Error("AsksForKey with no key: no error, want one")
			}
		})
	}
	if total, _ := srv.requests(); total != 0 {
		t.Errorf("%d requests went out for an empty or masked key, want none", total)
	}
}

func TestAsksForKeyWithNoListener(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	ep := endpointOf(t, ts, NewSecret("test-key-3"))
	ts.Close()
	if _, err := AsksForKey(context.Background(), NewClient(2*time.Second), ep, "/v1/models", 1<<10); err == nil {
		t.Error("AsksForKey with no listener: no error, want one")
	}
}
