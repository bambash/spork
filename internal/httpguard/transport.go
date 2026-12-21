package httpguard

import (
	"context"
	"net"
	"net/http"
)

// connKey is the key of the connection in the context of a request.
type connKey struct{}

// ConnContext is the ConnContext of an http.Server whose listener can hand
// out connections that serve TLS without being a *tls.Conn. It puts the
// connection in the context of each request.
func ConnContext(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, connKey{}, c)
}

// OverTLS reports whether the request came over TLS: the server made the TLS
// connection itself (r.TLS), or the connection says so.
func OverTLS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	c, ok := r.Context().Value(connKey{}).(interface{ OverTLS() bool })
	return ok && c.OverTLS()
}
