package daemon

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/netip"
	"sync"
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
	// maxSniffingRemote is the number of connections from other machines that
	// may wait for their first byte at once.
	maxSniffingRemote = 256
	// maxSniffingPerAddress is the number of connections from one address of
	// another machine that may wait at once. One device cannot take the whole
	// of maxSniffingRemote.
	maxSniffingPerAddress = 16
	// maxSniffingLoopback is the number of connections from this machine that
	// may wait at once. Loopback has its own bound, so no other machine can
	// refuse them.
	maxSniffingLoopback = 64
)

// splitOptions are the timings and the bounds of a splitListener. The daemon
// takes the defaults; a test gives short times.
type splitOptions struct {
	// SniffWait is the wait for the first byte and the TLS handshake.
	SniffWait time.Duration
	// HeaderWait is the read deadline of a connection after its sniff: the
	// header timeout of the http.Server. Zero means no deadline.
	HeaderWait time.Duration
	// MaxRemote, MaxPerAddress and MaxLoopback bound the connections that wait
	// for a first byte: in total from other machines, per address of another
	// machine, and from this machine.
	MaxRemote, MaxPerAddress, MaxLoopback int
}

// defaultSplitOptions are the options of the daemon.
func defaultSplitOptions(headerWait time.Duration) splitOptions {
	return splitOptions{
		SniffWait:     sniffWait,
		HeaderWait:    headerWait,
		MaxRemote:     maxSniffingRemote,
		MaxPerAddress: maxSniffingPerAddress,
		MaxLoopback:   maxSniffingLoopback,
	}
}

// splitListener serves TLS and plain HTTP on one port. Accept returns at once;
// the first Read of a connection reads one byte and chooses. A client that
// sends nothing holds only its own connection, and only until SniffWait.
//
// The connections that wait for a first byte are counted per address. A
// connection past its bound is closed at once; the bounds of this machine and
// of the other machines are apart, so a device on the network cannot refuse
// this machine.
type splitListener struct {
	net.Listener
	config *tls.Config
	opts   splitOptions

	mu       sync.Mutex
	remote   int            // waiting connections from other machines
	perAddr  map[string]int // waiting connections per address of another machine
	loopback int            // waiting connections from this machine
}

// newSplitListener wraps a listener with the options.
func newSplitListener(ln net.Listener, config *tls.Config, opts splitOptions) *splitListener {
	return &splitListener{Listener: ln, config: config, opts: opts, perAddr: map[string]int{}}
}

// Accept returns the next connection that the bounds let wait. A connection
// past a bound is closed, and the next one is taken.
func (l *splitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		key, loopback := peerKey(c)
		if !l.take(key, loopback) {
			_ = c.Close()
			continue
		}
		return &splitConn{
			Conn:    c,
			config:  l.config,
			opts:    l.opts,
			release: func() { l.give(key, loopback) },
		}, nil
	}
}

// peerKey returns the key of the address of a connection, and whether it is
// loopback. Every address of this machine's loopback is one key.
func peerKey(c net.Conn) (string, bool) {
	addr := c.RemoteAddr()
	if addr == nil {
		return "unknown", false
	}
	ap, err := netip.ParseAddrPort(addr.String())
	if err != nil {
		return addr.String(), false
	}
	ip := ap.Addr().Unmap()
	if ip.IsLoopback() {
		return "loopback", true
	}
	return ip.String(), false
}

// take counts a connection that starts to wait, and reports false when a bound
// is full. Only the connections that were taken are given back.
func (l *splitListener) take(key string, loopback bool) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if loopback {
		if l.loopback >= l.opts.MaxLoopback {
			return false
		}
		l.loopback++
		return true
	}
	if l.remote >= l.opts.MaxRemote || l.perAddr[key] >= l.opts.MaxPerAddress {
		return false
	}
	l.remote++
	l.perAddr[key]++
	return true
}

// give takes back a connection that stopped waiting. An address with no
// connection waiting has no entry.
func (l *splitListener) give(key string, loopback bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if loopback {
		l.loopback--
		return
	}
	l.remote--
	if l.perAddr[key]--; l.perAddr[key] <= 0 {
		delete(l.perAddr, key)
	}
}

// waiting returns how many connections wait for a first byte, from this
// machine and from the others, and how many addresses have one.
func (l *splitListener) waiting() (loopback, remote, addresses int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.loopback, l.remote, len(l.perAddr)
}

// splitConn is one connection of a splitListener. The embedded Conn is the TCP
// connection: the addresses and the deadlines come from it.
type splitConn struct {
	net.Conn
	config *tls.Config
	opts   splitOptions
	// release gives the slot of the connection back. leave calls it once.
	release func()

	once  sync.Once // choose
	left  sync.Once // release
	inner net.Conn  // set by choose: a *tls.Conn or a *prefixConn
	err   error
	// tlsConn is set when the connection serves TLS. Close and OverTLS read
	// it from other goroutines.
	tlsConn tlsSlot
}

// tlsSlot holds the TLS connection of a splitConn, once it is set.
type tlsSlot struct {
	mu sync.Mutex
	t  *tls.Conn
}

func (s *tlsSlot) set(t *tls.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.t = t
}

func (s *tlsSlot) get() *tls.Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.t
}

// leave gives the slot of the connection back, once.
func (c *splitConn) leave() {
	c.left.Do(c.release)
}

// choose reads the first byte and sets the connection up. The http.Server
// reads from one goroutine, so choose runs in that goroutine. A TLS handshake
// runs here too, under SniffWait, so a failed handshake is an error of the
// first Read.
func (c *splitConn) choose() {
	c.once.Do(func() {
		defer c.leave()
		if err := c.SetReadDeadline(time.Now().Add(c.opts.SniffWait)); err != nil {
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
			ctx, cancel := context.WithTimeout(context.Background(), c.opts.SniffWait)
			err := t.HandshakeContext(ctx)
			cancel()
			if err != nil {
				c.err = err
				return
			}
			c.tlsConn.set(t)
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
	if c.opts.HeaderWait <= 0 {
		return time.Time{}
	}
	return time.Now().Add(c.opts.HeaderWait)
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
// alert, and the TCP connection otherwise. It gives the slot back. It does not
// wait for choose, so a shutdown ends a client that sent nothing.
func (c *splitConn) Close() error {
	c.leave()
	if t := c.tlsConn.get(); t != nil {
		return t.Close()
	}
	return c.Conn.Close()
}

// OverTLS reports whether the connection serves TLS. httpguard.OverTLS asks
// it through the context of the request.
func (c *splitConn) OverTLS() bool { return c.tlsConn.get() != nil }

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
