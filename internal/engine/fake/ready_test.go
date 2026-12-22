package fake

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// TestChecksKey asks the route of the key question, the model list. An engine
// that refuses a request without the key answers true. One that takes every
// request does not.
func TestChecksKey(t *testing.T) {
	const key = "test-key-checks"
	cases := map[string]struct {
		needsKey bool
		want     bool
	}{
		"refuses a request without the key": {needsKey: true, want: true},
		"ignores the key":                   {needsKey: false, want: false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RequestURI() != "/v1/models" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if tc.needsKey && r.Header.Get("Authorization") != "Bearer "+key {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()
			ep := engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(key)}
			got, err := New(AdapterOptions{}).ChecksKey(t.Context(), ep)
			if err != nil {
				t.Fatalf("ChecksKey: %v", err)
			}
			if got != tc.want {
				t.Errorf("ChecksKey = %v, want %v", got, tc.want)
			}
		})
	}
}
