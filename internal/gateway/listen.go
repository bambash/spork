package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

const (
	// retryEvery and retryFor are the retry of a bind that finds its address
	// in use. Windows can keep an address with exclusive use taken for a
	// short time after the listener that held it has closed.
	retryEvery = 50 * time.Millisecond
	retryFor   = time.Second
	// anyPortTries is how many times a bind with port 0 starts again when
	// the port that the system chose is taken on the second address.
	anyPortTries = 5
)

// The two loopback addresses that the gateway holds.
const (
	loopback4 = "127.0.0.1"
	loopback6 = "::1"
)

// ListenOptions are the parts of Listen that a test replaces, and the LAN
// switch.
type ListenOptions struct {
	// Clock takes the waiting between two tries. Nil means the system clock.
	Clock Clock
	// Logger takes the note that the machine has no IPv6 loopback address.
	// Nil means slog.Default.
	Logger *slog.Logger
	// LAN allows a host that other machines can reach: one address of the
	// machine, or 0.0.0.0 for every address. It is gateway.lan. Without it
	// the host must be a loopback address.
	LAN bool
}

// Listen binds the gateway port on loopback and returns every listener that
// it bound. It is ListenWith without LAN.
//
// On loopback the gateway holds both loopback addresses with the port,
// whichever of the two the host names, because a client set up with
// localhost can pick either, and no other program may answer for it. Each
// bind asks for exclusive use of the address.
//
// When another program holds one of the two addresses, Listen closes what it
// holds and returns an error with the code port_in_use. A machine without an
// IPv6 loopback address gets the IPv4 listener alone. With port 0 the system
// chooses the port, and both listeners get the same one. The first listener
// is always the one on 127.0.0.1.
func Listen(host string, port int) ([]net.Listener, error) {
	return ListenWith(ListenOptions{}, host, port)
}

// ListenWith is Listen with its clock, its logger and the LAN switch passed
// in. With LAN, 0.0.0.0 binds every IPv4 address and [::1] with the port, so
// the rule for localhost still holds, and any other address that is not
// loopback is bound alone. A host with a zone is always refused.
func ListenWith(opts ListenOptions, host string, port int) ([]net.Listener, error) {
	b := &binder{clock: opts.Clock, log: opts.Logger, lan: opts.LAN, bind: bindExclusive}
	if b.clock == nil {
		b.clock = systemClock{}
	}
	if b.log == nil {
		b.log = slog.Default()
	}
	return b.listen(context.Background(), host, port)
}

// bindExclusive makes one listener that holds its address with exclusive
// use. It names the address family in the network: with the network "tcp"
// and the address 0.0.0.0, Go opens one socket for both families, and that
// socket holds [::1] with the port too.
func bindExclusive(ctx context.Context, address string) (net.Listener, error) {
	lc := net.ListenConfig{Control: winsys.ControlExclusive}
	return lc.Listen(ctx, networkOf(address), address)
}

// networkOf returns the network of a listener for an address of the form
// host:port: "tcp6" for an IPv6 host and "tcp4" for an IPv4 host. For a
// host that is not an IP address it returns "tcp", and the listen call
// reports what is wrong with the address.
func networkOf(address string) string {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return "tcp"
	}
	ip, err := netip.ParseAddr(host)
	switch {
	case err != nil:
		return "tcp"
	case ip.Unmap().Is4():
		return "tcp4"
	default:
		return "tcp6"
	}
}

// binder is the work of Listen, with the bind call as a field so that a
// test can fail it.
type binder struct {
	clock Clock
	log   *slog.Logger
	// lan allows a host that is not loopback.
	lan  bool
	bind func(ctx context.Context, address string) (net.Listener, error)
}

func (b *binder) listen(ctx context.Context, host string, port int) ([]net.Listener, error) {
	addr, err := netip.ParseAddr(host)
	if err != nil || addr.Zone() != "" {
		return nil, &Error{
			Code: CodeHostRefused,
			Message: "The gateway host " + strconv.Quote(host) + " is not an IP address without a zone. " +
				"Set gateway.host to 127.0.0.1, to 0.0.0.0 or to an IP address of this machine.",
		}
	}
	addr = addr.Unmap()
	if !addr.IsLoopback() && !b.lan {
		return nil, &Error{
			Code: CodeHostRefused,
			Message: "The gateway host " + addr.String() + " is an address that other machines can reach, and gateway.lan is false. " +
				"Set gateway.lan to true, or set gateway.host to 127.0.0.1.",
		}
	}
	if port < 0 || port > 65535 {
		return nil, &Error{
			Code:    CodePortInvalid,
			Message: "The gateway port " + strconv.Itoa(port) + " is not a port from 0 to 65535. Set gateway.port to a free port.",
		}
	}
	switch {
	case addr.IsLoopback():
		return b.listenWithIPv6Loopback(ctx, loopback4, port)
	case addr == netip.IPv4Unspecified():
		// Every IPv4 address takes 127.0.0.1 too. [::1] keeps another
		// program from answering for localhost.
		return b.listenWithIPv6Loopback(ctx, addr.String(), port)
	default:
		return b.listenOne(ctx, addr.String(), port)
	}
}

// listenWithIPv6Loopback binds first, which is 127.0.0.1 or 0.0.0.0, and
// [::1] with the same port. When another program holds [::1], it closes the
// first listener. A machine without IPv6 gets the first listener alone.
func (b *binder) listenWithIPv6Loopback(ctx context.Context, first string, port int) ([]net.Listener, error) {
	if port == 0 {
		return b.listenAnyPort(ctx, first)
	}
	one, err := b.bindRetry(ctx, address(first, port))
	if err != nil {
		return nil, bindFailure(first, port, err)
	}
	two, err := b.bindRetry(ctx, address(loopback6, port))
	if err != nil {
		if addressMissing(err) {
			b.noIPv6(err)
			return []net.Listener{one}, nil
		}
		_ = one.Close()
		return nil, bindFailure(loopback6, port, err)
	}
	return []net.Listener{one, two}, nil
}

// listenOne binds one address that is not loopback. Programs on this machine
// reach the gateway under that address too.
func (b *binder) listenOne(ctx context.Context, ip string, port int) ([]net.Listener, error) {
	l, err := b.bindRetry(ctx, address(ip, port))
	if err != nil {
		return nil, bindFailure(ip, port, err)
	}
	return []net.Listener{l}, nil
}

// listenAnyPort lets the system choose a port on first and then binds
// [::1] with it. When another program holds that port on [::1], it starts
// again with a new port.
func (b *binder) listenAnyPort(ctx context.Context, first string) ([]net.Listener, error) {
	for range anyPortTries {
		one, err := b.bind(ctx, address(first, 0))
		if err != nil {
			return nil, bindFailure(first, 0, err)
		}
		port := one.Addr().(*net.TCPAddr).Port
		two, err := b.bind(ctx, address(loopback6, port))
		switch {
		case err == nil:
			return []net.Listener{one, two}, nil
		case addressMissing(err):
			b.noIPv6(err)
			return []net.Listener{one}, nil
		case addressInUse(err):
			_ = one.Close()
		default:
			_ = one.Close()
			return nil, bindFailure(loopback6, port, err)
		}
	}
	return nil, &Error{
		Code:    CodePortInUse,
		Message: "Spork found no port that is free on both " + first + " and [::1]. Close the program that holds them, or set gateway.port.",
	}
}

// bindRetry binds an address. When the address is in use it tries again
// every 50 ms for up to a second.
func (b *binder) bindRetry(ctx context.Context, address string) (net.Listener, error) {
	deadline := b.clock.Now().Add(retryFor)
	for {
		l, err := b.bind(ctx, address)
		if err == nil || !addressInUse(err) || !b.clock.Now().Before(deadline) {
			return l, err
		}
		if err := b.clock.Sleep(ctx, retryEvery); err != nil {
			return nil, err
		}
	}
}

func (b *binder) noIPv6(err error) {
	b.log.Info("this machine has no IPv6 loopback address, so the gateway holds 127.0.0.1 only",
		"reason", fmt.Sprint(err))
}

func address(ip string, port int) string {
	return net.JoinHostPort(ip, strconv.Itoa(port))
}

// bindFailure turns the error of a bind into an error with a code.
func bindFailure(ip string, port int, err error) error {
	where := address(ip, port)
	if addressInUse(err) {
		return &Error{
			Code:    CodePortInUse,
			Message: "Another program holds " + where + ". Close that program, or set gateway.port to a free port.",
			Err:     err,
		}
	}
	if addressMissing(err) {
		// The callers handle the missing IPv6 loopback before they get here,
		// so this is an address that the machine does not hold.
		return &Error{
			Code: CodeHostRefused,
			Message: "The gateway host " + ip + " is not an address of this machine. " +
				"Set gateway.host to 127.0.0.1, to 0.0.0.0 or to an IP address that this machine has.",
			Err: err,
		}
	}
	return fmt.Errorf("bind the gateway to %s: %w", where, err)
}
