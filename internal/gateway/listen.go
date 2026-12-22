package gateway

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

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
	// Holders finds the program that holds an address that is in use, for
	// the message. Nil means PortTable{}, the tables of the system.
	Holders PortHolders
}

// Listen binds the gateway port on loopback and returns every listener that
// it bound. It is ListenWith without LAN.
//
// On loopback the gateway holds both loopback addresses with the port,
// whichever of the two the host names, because a client set up with
// localhost can pick either, and no other program may answer for it. Each
// bind asks for exclusive use of the address. Another loopback address, such
// as 127.0.0.2, gets the code gateway_host_refused, with or without LAN, and
// nothing is bound.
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
	b := &binder{clock: opts.Clock, log: opts.Logger, lan: opts.LAN, holders: opts.Holders, bind: bindExclusive}
	if b.clock == nil {
		b.clock = systemClock{}
	}
	if b.log == nil {
		b.log = slog.Default()
	}
	if b.holders == nil {
		b.holders = PortTable{}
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
	lan bool
	// holders names the program that holds an address. Nil looks up nothing.
	holders PortHolders
	bind    func(ctx context.Context, address string) (net.Listener, error)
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
	// The gateway holds 127.0.0.1 and [::1] only. Another loopback address
	// would be bound as if it were 127.0.0.1, so the host is refused.
	if addr.IsLoopback() && addr.String() != loopback4 && addr.String() != loopback6 {
		return nil, &Error{
			Code: CodeHostRefused,
			Message: "The gateway host " + addr.String() + " is a loopback address that the gateway does not hold. " +
				"Set gateway.host to 127.0.0.1.",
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
		return nil, b.bindFailure(ctx, first, port, err)
	}
	two, err := b.bindRetry(ctx, address(loopback6, port))
	if err != nil {
		if addressMissing(err) {
			b.noIPv6(err)
			return []net.Listener{one}, nil
		}
		_ = one.Close()
		return nil, b.bindFailure(ctx, loopback6, port, err)
	}
	return []net.Listener{one, two}, nil
}

// listenOne binds one address that is not loopback. Programs on this machine
// reach the gateway under that address too.
func (b *binder) listenOne(ctx context.Context, ip string, port int) ([]net.Listener, error) {
	l, err := b.bindRetry(ctx, address(ip, port))
	if err != nil {
		return nil, b.bindFailure(ctx, ip, port, err)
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
			return nil, b.bindFailure(ctx, first, 0, err)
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
			return nil, b.bindFailure(ctx, loopback6, port, err)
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

// bindFailure turns the error of a bind into an error with a code. When the
// address is in use, it names the program that holds it, if the system says.
func (b *binder) bindFailure(ctx context.Context, ip string, port int, err error) error {
	where := address(ip, port)
	if addressInUse(err) {
		message := "Another program holds " + where + ". Close that program, or set gateway.port to a free port."
		if addr, perr := netip.ParseAddr(ip); perr == nil && port != 0 {
			err = HeldBy(ctx, b.holders, addr, port, err)
		}
		var held *PortHeld
		if errors.As(err, &held) {
			who, todo := HolderWords(held.Holders, "gateway.port")
			message = "The address " + where + " " + HolderUse(held.Holders) + " " + who + ". " + todo
		}
		return &Error{Code: CodePortInUse, Message: message, Err: err}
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

// PortHolder is a program that listens on a TCP port.
type PortHolder struct {
	// PID is the process ID.
	PID uint32
	// Image is the file name of the program without its folder, as the
	// process snapshot gives it. It is empty when it is not known.
	Image string
	// Self is true when the holder is this process.
	Self bool
	// Likely is true when the holder matches the address only through the
	// IPv6 wildcard [::]. The table does not say whether that socket also
	// takes IPv4, so the message says "probably".
	Likely bool
}

// PortHolders finds the programs whose listening sockets make a bind of
// addr with the port fail. Tests pass a fake.
type PortHolders interface {
	Holders(ctx context.Context, addr netip.Addr, port int) ([]PortHolder, error)
}

// PortTable is the PortHolders of the system. It reads the table of the
// listening TCP sockets and the process snapshot. It opens no process and
// needs no administrator rights. Where the system has no such tables it
// returns winsys.ErrUnsupported.
type PortTable struct {
	// Listeners lists the listening sockets. Nil means winsys.TCPListeners.
	Listeners func() ([]winsys.TCPListener, error)
	// Processes lists the processes. Nil means winsys.Processes.
	Processes func() ([]winsys.ProcessEntry, error)
	// SelfPID is the ID of this process. Zero means os.Getpid.
	SelfPID uint32
}

// Holders returns the holders of addr with the port: those on the same
// address first, then those on an address of every interface, each by
// process ID. A holder that the snapshot does not list, or a failed
// snapshot, gives an empty Image. A port that nobody holds gives nil. A port
// outside 1 to 65535 gives nil without a read of the tables.
func (t PortTable) Holders(ctx context.Context, addr netip.Addr, port int) ([]PortHolder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if port < 1 || port > 65535 {
		return nil, nil
	}
	listeners, processes, self := t.Listeners, t.Processes, t.SelfPID
	if listeners == nil {
		listeners = winsys.TCPListeners
	}
	if processes == nil {
		processes = winsys.Processes
	}
	if self == 0 {
		self = uint32(os.Getpid())
	}
	rows, err := listeners()
	if err != nil {
		return nil, fmt.Errorf("find the holder of port %d: %w", port, err)
	}
	addr = addr.Unmap()
	type match struct {
		rank   int
		likely bool
	}
	matches := map[uint32]match{}
	for _, row := range rows {
		rank, likely, ok := blocks(row, addr, port)
		if !ok || row.PID == 0 {
			continue
		}
		old, seen := matches[row.PID]
		switch {
		case !seen || rank < old.rank:
			matches[row.PID] = match{rank, likely}
		case rank == old.rank && !likely:
			// A certain match of the same rank outranks a likely one.
			matches[row.PID] = match{rank, false}
		}
	}
	if len(matches) == 0 {
		return nil, nil
	}
	images := map[uint32]string{}
	if procs, err := processes(); err == nil {
		for _, p := range procs {
			images[p.PID] = imageName(p.Exe)
		}
	}
	out := make([]PortHolder, 0, len(matches))
	for pid, m := range matches {
		out = append(out, PortHolder{PID: pid, Image: images[pid], Self: pid == self, Likely: m.likely})
	}
	slices.SortFunc(out, func(a, b PortHolder) int {
		if c := cmp.Compare(matches[a.PID].rank, matches[b.PID].rank); c != 0 {
			return c
		}
		return cmp.Compare(a.PID, b.PID)
	})
	return out, nil
}

// blocks reports whether a listening socket makes a bind of addr with the
// port fail. It ranks the socket: 0 for the same address, 1 for an overlap
// through an address of every interface. A [::] socket can take IPv4 too, so
// it counts for every address. For an IPv4 address the table does not say
// whether [::] takes it, so that match is likely, not certain. A 0.0.0.0
// socket counts for IPv4 only, and that match is certain.
func blocks(row winsys.TCPListener, addr netip.Addr, port int) (rank int, likely, ok bool) {
	if int(row.Port) != port {
		return 0, false, false
	}
	a := row.Address.Unmap()
	switch {
	case a == addr:
		return 0, false, true
	case a.IsUnspecified() && a.Is6():
		return 1, addr.Is4(), true
	case a.IsUnspecified() && addr.Is4():
		return 1, false, true
	case addr.IsUnspecified() && a.Is4() == addr.Is4():
		return 1, false, true
	}
	return 0, false, false
}

// imageName keeps the file name of a program and drops any folder, so no
// path reaches a message. A name with a control character gives "".
func imageName(exe string) string {
	name := strings.TrimSpace(exe[strings.LastIndexAny(exe, `\/:`)+1:])
	if strings.ContainsFunc(name, unicode.IsControl) {
		return ""
	}
	return name
}

// PortHeld wraps the error of a bind with the programs that hold its
// address. It is the cause of a port_in_use error when the system names
// them.
type PortHeld struct {
	// Holders is never empty. The first is the likeliest holder.
	Holders []PortHolder
	// Err is the error of the bind.
	Err error
}

// Error returns the error of the bind.
func (e *PortHeld) Error() string { return e.Err.Error() }

// Unwrap returns the error of the bind.
func (e *PortHeld) Unwrap() error { return e.Err }

// HeldBy asks holders who holds addr with the port and wraps err in a
// *PortHeld when the answer names a program. A nil holders, a failed lookup
// and an empty answer return err unchanged: a failed lookup never replaces
// the error of the bind.
func HeldBy(ctx context.Context, holders PortHolders, addr netip.Addr, port int, err error) error {
	if holders == nil {
		return err
	}
	found, lookupErr := holders.Holders(ctx, addr, port)
	if lookupErr != nil || len(found) == 0 {
		return err
	}
	return &PortHeld{Holders: found, Err: err}
}

// systemPID is the process ID of the System process of Windows. Windows does
// not let a user stop it, so a message does not tell the user to stop it.
const systemPID = 4

// HolderUse returns the verb of a message that names the holders of an
// address. It is "is in use, probably by" when the first holder is only a
// likely match, and "is in use by" otherwise. It returns "" for no holder.
func HolderUse(holders []PortHolder) string {
	switch {
	case len(holders) == 0:
		return ""
	case holders[0].Likely:
		return "is in use, probably by"
	}
	return "is in use by"
}

// HolderWords returns the words of a message that name the holders of a
// port, and the sentence that says what to do, with setting as the key of
// the setting that moves the port. Both are empty for no holder.
//
// The first holder is named. The count of other programs leaves out this
// process: a holder that is this process is never counted, so a message
// never says "1 other program" for it.
func HolderWords(holders []PortHolder, setting string) (who, todo string) {
	if len(holders) == 0 {
		return "", ""
	}
	first := holders[0]
	others := 0
	for _, h := range holders[1:] {
		if !h.Self {
			others++
		}
	}
	stop := "Stop that program"
	if others > 0 {
		stop = "Stop those programs"
	}
	switch {
	case first.Self:
		who = "this Spork daemon"
		todo = "Set " + setting + " to a port that no other listener of this daemon uses."
	case first.PID == systemPID:
		who = fmt.Sprintf("Windows (the System process, process ID %d)", first.PID)
		todo = "Set " + setting + " to another port."
	case first.Image != "":
		who = fmt.Sprintf("%s (process ID %d)", first.Image, first.PID)
		todo = stop + ", or set " + setting + " to another port."
	default:
		who = fmt.Sprintf("a program with process ID %d", first.PID)
		todo = stop + ", or set " + setting + " to another port."
	}
	switch {
	case others == 1:
		who += " and 1 other program"
	case others > 1:
		who += fmt.Sprintf(" and %d other programs", others)
	}
	return who, todo
}
