package httpguard

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// tlsConn is a connection that says it serves TLS.
type tlsConn struct {
	net.Conn
	tls bool
}

func (c tlsConn) OverTLS() bool { return c.tls }

func TestOverTLS(t *testing.T) {
	tests := []struct {
		name string
		req  func() *http.Request
		want bool
	}{
		{
			name: "the server made a TLS connection",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/", nil)
				r.TLS = &tls.ConnectionState{HandshakeComplete: true}
				return r
			},
			want: true,
		},
		{
			name: "the connection serves TLS",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/", nil)
				ctx := ConnContext(context.Background(), tlsConn{tls: true})
				return r.WithContext(ctx)
			},
			want: true,
		},
		{
			name: "the connection serves plain HTTP",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/", nil)
				ctx := ConnContext(context.Background(), tlsConn{tls: false})
				return r.WithContext(ctx)
			},
			want: false,
		},
		{
			name: "neither is set",
			req: func() *http.Request {
				return httptest.NewRequest(http.MethodGet, "/", nil)
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := OverTLS(tt.req()); got != tt.want {
				t.Errorf("OverTLS = %v, want %v", got, tt.want)
			}
		})
	}
}
