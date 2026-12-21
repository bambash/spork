package daemon

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// tlsHandshakeRecord is the first byte of every TLS connection: the type
	// of a handshake record.
	tlsHandshakeRecord = 0x16
	// sniffWait is the longest time that a connection may wait for its first
	// byte and for its TLS handshake. A client that sends nothing is closed
	// at this time.
	sniffWait = 5 * time.Second
	// maxSniffing is the number of connections that may wait for their first
	// byte at once. A connection that comes past it is closed at once, so a
	// flood of silent clients cannot hold every goroutine of the daemon.
	maxSniffing = 256
)

// splitListener serves TLS and plain HTTP on one port. Accept returns at once;
// the first Read of a connection reads one byte and chooses. A client that
// sends nothing holds only its own connection, and only until sniffWait.
type splitListener struct {
	net.Listener
	config *tls.Config
	// headerWait is the read deadline of a connection after its sniff: the
	// header timeout of the http.Server. Zero means no deadline.
	headerWait time.Duration
	// waiting counts the connections that wait for their first byte.
	waiting *atomic.Int32
}

// newSplitListener wraps a listener. headerWait is the header timeout of the
// http.Server that serves the listener.
func newSplitListener(ln net.Listener, config *tls.Config, headerWait time.Duration) net.Listener {
	return &splitListener{Listener: ln, config: config, headerWait: headerWait, waiting: new(atomic.Int32)}
}

// Accept returns the next connection. A connection past maxSniffing waiting
// connections is closed, and the next one is taken.
func (l *splitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if l.waiting.Load() >= maxSniffing {
			_ = c.Close()
			continue
		}
		l.waiting.Add(1)
		return &splitConn{Conn: c, config: l.config, headerWait: l.headerWait, waiting: l.waiting}, nil
	}
}

// splitConn is one connection of a splitListener. The embedded Conn is the
// TCP connection: the addresses and the deadlines come from it.
type splitConn struct {
	net.Conn
	config     *tls.Config
	headerWait time.Duration
	waiting    *atomic.Int32

	once  sync.Once // choose
	left  sync.Once // the count of waiting connections
	inner net.Conn  // set by choose: a *tls.Conn or a *prefixConn
	err   error
	// tlsConn is set when the connection serves TLS. Close and OverTLS read
	// it from other goroutines.
	tlsConn atomic.Pointer[tls.Conn]
}

// leave takes the connection out of the count of waiting connections.
func (c *splitConn) leave() {
	c.left.Do(func() { c.waiting.Add(-1) })
}

// choose reads the first byte and sets the connection up. The http.Server
// reads from one goroutine, so choose runs in that goroutine. A TLS handshake
// runs here too, under sniffWait, so a failed handshake is an error of the
// first Read.
func (c *splitConn) choose() {
	c.once.Do(func() {
		defer c.leave()
		if err := c.SetReadDeadline(time.Now().Add(sniffWait)); err != nil {
			c.err = err
			return
		}
		var first [1]byte
		if _, err := io.ReadFull(c.Conn, first[:]); err != nil {
			c.err = err
			return
		}
		rest := &prefixConn{Conn: c.Conn, first: first[0], pending: true}
		if first[0] == tlsHandshakeRecord {
			t := tls.Server(rest, c.config)
			// The read deadline of the connection bounds the handshake, and the
			// context ends it when the connection is closed in the meantime.
			ctx, cancel := context.WithTimeout(context.Background(), sniffWait)
			err := t.HandshakeContext(ctx)
			cancel()
			if err != nil {
				c.err = err
				return
			}
			c.tlsConn.Store(t)
			c.inner = t
		} else {
			c.inner = rest
		}
		// The sniff deadline is replaced by the header timeout, so the
		// request that follows keeps a limit, as a server without the split has.
		c.err = c.SetReadDeadline(c.afterSniff())
	})
}

// afterSniff returns the read deadline that a connection has after its sniff.
func (c *splitConn) afterSniff() time.Time {
	if c.headerWait <= 0 {
		return time.Time{}
	}
	return time.Now().Add(c.headerWait)
}

func (c *splitConn) Read(b []byte) (int, error) {
	c.choose()
	if c.err != nil {
		return 0, c.err
	}
	return c.inner.Read(b)
}

func (c *splitConn) Write(b []byte) (int, error) {
	c.choose()
	if c.err != nil {
		return 0, c.err
	}
	return c.inner.Write(b)
}

// Close closes the TLS connection when there is one, which sends the close
// alert, and the TCP connection otherwise. It does not wait for choose, so a
// shutdown ends a client that sent nothing.
func (c *splitConn) Close() error {
	c.leave()
	if t := c.tlsConn.Load(); t != nil {
		return t.Close()
	}
	return c.Conn.Close()
}

// OverTLS reports whether the connection serves TLS. httpguard.OverTLS asks
// it through the context of the request.
func (c *splitConn) OverTLS() bool { return c.tlsConn.Load() != nil }

// prefixConn gives back the byte that choose read, then reads on.
type prefixConn struct {
	net.Conn
	first   byte
	pending bool
}

func (p *prefixConn) Read(b []byte) (int, error) {
	if p.pending {
		if len(b) == 0 {
			return 0, nil
		}
		b[0] = p.first
		p.pending = false
		return 1, nil
	}
	return p.Conn.Read(b)
}
