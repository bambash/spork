package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"time"

	"spork/internal/winsys"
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

// ListenOptions are the parts of Listen that a test replaces.
type ListenOptions struct {
	// Clock takes the waiting between two tries. Nil means the system clock.
	Clock Clock
	// Logger takes the note that the machine has no IPv6 loopback address.
	// Nil means slog.Default.
	Logger *slog.Logger
}

// Listen binds the gateway port on loopback and returns every listener that
// it bound.
//
// Only a loopback IP address is accepted as the host: LAN mode is another
// feature. On loopback the gateway holds both loopback addresses with the
// port, whichever of the two the host names, because a client set up with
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

// ListenWith is Listen with its clock and logger passed in.
func ListenWith(opts ListenOptions, host string, port int) ([]net.Listener, error) {
	b := &binder{clock: opts.Clock, log: opts.Logger, bind: bindExclusive}
	if b.clock == nil {
		b.clock = systemClock{}
	}
	if b.log == nil {
		b.log = slog.Default()
	}
	return b.listen(context.Background(), host, port)
}

// bindExclusive makes one listener that holds its address with exclusive
// use.
func bindExclusive(ctx context.Context, address string) (net.Listener, error) {
	lc := net.ListenConfig{Control: winsys.ControlExclusive}
	return lc.Listen(ctx, "tcp", address)
}

// binder is the work of Listen, with the bind call as a field so that a
// test can fail it.
type binder struct {
	clock Clock
	log   *slog.Logger
	bind  func(ctx context.Context, address string) (net.Listener, error)
}

func (b *binder) listen(ctx context.Context, host string, port int) ([]net.Listener, error) {
	addr, err := netip.ParseAddr(host)
	if err != nil || addr.Zone() != "" || !addr.Unmap().IsLoopback() {
		return nil, &Error{
			Code: CodeHostRefused,
			Message: "The gateway can bind a loopback address only: 127.0.0.1 or ::1. " +
				"Set gateway.host to 127.0.0.1.",
		}
	}
	if port < 0 || port > 65535 {
		return nil, &Error{
			Code:    CodePortInvalid,
			Message: "The gateway port " + strconv.Itoa(port) + " is not a port from 0 to 65535. Set gateway.port to a free port.",
		}
	}
	if port == 0 {
		return b.listenAnyPort(ctx)
	}

	first, err := b.bindRetry(ctx, address(loopback4, port))
	if err != nil {
		return nil, bindFailure(loopback4, port, err)
	}
	second, err := b.bindRetry(ctx, address(loopback6, port))
	if err != nil {
		if addressMissing(err) {
			b.noIPv6(err)
			return []net.Listener{first}, nil
		}
		_ = first.Close()
		return nil, bindFailure(loopback6, port, err)
	}
	return []net.Listener{first, second}, nil
}

// listenAnyPort lets the system choose a port on 127.0.0.1 and then binds
// [::1] with it. When another program holds that port on [::1], it starts
// again with a new port.
func (b *binder) listenAnyPort(ctx context.Context) ([]net.Listener, error) {
	for range anyPortTries {
		first, err := b.bind(ctx, address(loopback4, 0))
		if err != nil {
			return nil, bindFailure(loopback4, 0, err)
		}
		port := first.Addr().(*net.TCPAddr).Port
		second, err := b.bind(ctx, address(loopback6, port))
		switch {
		case err == nil:
			return []net.Listener{first, second}, nil
		case addressMissing(err):
			b.noIPv6(err)
			return []net.Listener{first}, nil
		case addressInUse(err):
			_ = first.Close()
		default:
			_ = first.Close()
			return nil, bindFailure(loopback6, port, err)
		}
	}
	return nil, &Error{
		Code:    CodePortInUse,
		Message: "Spork found no port that is free on both 127.0.0.1 and [::1]. Close the program that holds them, or set gateway.port.",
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
	return fmt.Errorf("bind the gateway to %s: %w", where, err)
}
