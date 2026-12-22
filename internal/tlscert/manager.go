package tlscert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/store"
)

const (
	// reissueGap is the shortest time between two issues of the leaf.
	reissueGap = 10 * time.Second
	// addrCacheLife is how long the addresses of the machine are kept.
	addrCacheLife = 5 * time.Second
)

// AuthorityState says how the authority of a manager came to be.
type AuthorityState string

const (
	// AuthorityKept is the state when the files held a usable authority, and Open kept it.
	AuthorityKept AuthorityState = "kept"
	// AuthorityFirst is the state when Open made the authority, because there were no files.
	AuthorityFirst AuthorityState = "first"
	// AuthorityReplaced is the state when Open made a new authority in place of a file set that
	// was not usable. Outcome.Reason says why.
	AuthorityReplaced AuthorityState = "replaced"
)

// Outcome says how the authority came to be.
type Outcome struct {
	State AuthorityState
	// Reason is set when State is AuthorityReplaced, and empty otherwise.
	Reason Reason
}

// Options are what Open takes. A nil Addrs names only 127.0.0.1. A nil Now is
// time.Now, a nil Rand is crypto/rand.Reader, and a nil Log is slog.Default.
type Options struct {
	Files Files
	// Addrs returns the addresses of the machine. The daemon passes the same
	// function as the Host allow-list.
	Addrs func() ([]netip.Addr, error)
	// Further are the addresses that the leaf names beside those of the
	// machine: the further addresses of network.addresses. Only a private
	// IPv4 address that Permitted accepts is named.
	Further []netip.Addr
	Now     func() time.Time
	Rand    io.Reader
	Log     *slog.Logger
}

// Info describes the certificates for the workbench, the API and the command
// line. It holds no key, and no file content: its PEM is encoded again from the
// parsed certificate.
type Info struct {
	Fingerprint          string
	AuthorityFingerprint string
	AuthorityPEM         []byte
	NotAfter             time.Time
	Addresses            []netip.Addr
}

// Manager holds the authority and the leaf, and issues the leaf again when the
// machine has a new address or the leaf nears its end. Its String and GoString
// print no key.
type Manager struct {
	files     Files
	addrs     func() ([]netip.Addr, error)
	further   []netip.Addr
	now       func() time.Time
	rand      io.Reader
	log       *slog.Logger
	authority *Authority
	outcome   Outcome

	// issueMu allows one issue at a time. A handshake that finds it taken gets
	// the current leaf and does not wait. It guards the address cache and the
	// key and file writes of an issue.
	issueMu sync.Mutex
	// mu guards the leaf and the time of the last issue. It is held only to read
	// or to swap, never for a key, a file or an address lookup.
	mu        sync.Mutex
	leaf      *tls.Certificate // a pointer: a formatter prints its address only
	lastIssue time.Time
	addrsAt   time.Time
	machine   []netip.Addr
}

// String prints no key.
func (m *Manager) String() string { return "tlscert.Manager(keys redacted)" }

// GoString prints no key.
func (m *Manager) GoString() string { return m.String() }

// Open reads the authority, or makes it when it is missing or unusable, and
// makes sure the leaf fits the machine now. Outcome and Created say what
// happened to the authority.
func Open(opts Options) (*Manager, error) {
	m := newManager(opts)
	now := m.now()

	a, outcome, err := m.loadOrMakeAuthority(now)
	if err != nil {
		return nil, err
	}
	m.authority = a
	m.outcome = outcome

	m.logPublicAddresses()
	want := m.wanted(now)
	leaf, err := m.loadLeaf(want, now)
	if err != nil {
		return nil, err
	}
	if leaf != nil {
		m.leaf = leaf
		return m, nil
	}
	if err := m.issue(want, now); err != nil {
		return nil, err
	}
	return m, nil
}

func newManager(opts Options) *Manager {
	m := &Manager{
		files:   opts.Files,
		addrs:   opts.Addrs,
		further: opts.Further,
		now:     opts.Now,
		rand:    opts.Rand,
		log:     opts.Log,
	}
	if m.now == nil {
		m.now = time.Now
	}
	if m.rand == nil {
		m.rand = rand.Reader
	}
	if m.log == nil {
		m.log = slog.Default()
	}
	return m
}

// Created reports whether Open made the authority, for the first time or in
// place of a file set that was not usable.
func (m *Manager) Created() bool { return m.outcome.State != AuthorityKept }

// Outcome says how the authority came to be.
func (m *Manager) Outcome() Outcome { return m.outcome }

// Info describes the certificates now.
func (m *Manager) Info() Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	info := Info{
		AuthorityFingerprint: Fingerprint(m.authority.der),
		AuthorityPEM:         certPEM(m.authority.der),
	}
	if m.leaf != nil {
		info.Fingerprint = Fingerprint(m.leaf.Certificate[0])
		info.NotAfter = m.leaf.Leaf.NotAfter
		info.Addresses = leafAddresses(m.leaf.Leaf)
	}
	return info
}

// FileError says that one certificate file of Spork cannot be read. Name is its
// base name, such as "ca.pem", and Err is the cause. Err never holds the
// content of the file. Read returns a FileError for each file it reads, so a
// caller names the file that failed.
type FileError struct {
	Name string
	Err  error
}

func (e *FileError) Error() string { return e.Name + ": " + e.Err.Error() }

// Unwrap returns the cause, so errors.Is sees fs.ErrNotExist and the reasons.
func (e *FileError) Unwrap() error { return e.Err }

// fileErr wraps err with the base name of path.
func fileErr(path string, err error) error {
	return &FileError{Name: filepath.Base(path), Err: err}
}

// Read reads the authority and the leaf without making or changing anything. It
// returns an error that wraps fs.ErrNotExist when there is no authority. The
// leaf fields stay empty when there is no leaf. The command line uses it. An
// unusable file gives a *FileError that names it.
func Read(files Files) (Info, error) {
	caFile, err := readPEMFile(files.CA, false)
	if err != nil {
		return Info{}, fileErr(files.CA, err)
	}
	caDER, err := decodeOne(caFile, "CERTIFICATE")
	if err != nil {
		return Info{}, fileErr(files.CA, err)
	}
	if _, err := parseAuthority(caDER); err != nil {
		return Info{}, fileErr(files.CA, err)
	}
	info := Info{
		AuthorityFingerprint: Fingerprint(caDER),
		AuthorityPEM:         certPEM(caDER),
	}
	leafFile, err := readPEMFile(files.Cert, false)
	if errors.Is(err, fs.ErrNotExist) {
		return info, nil
	}
	if err != nil {
		return Info{}, fileErr(files.Cert, err)
	}
	leafDER, err := decodeOne(leafFile, "CERTIFICATE")
	if err != nil {
		return Info{}, fileErr(files.Cert, err)
	}
	leaf, err := x509.ParseCertificate(leafDER)
	if err != nil {
		return Info{}, fileErr(files.Cert, unusable(ReasonUnusable, "the workbench certificate does not parse"))
	}
	info.Fingerprint = Fingerprint(leafDER)
	info.NotAfter = leaf.NotAfter
	info.Addresses = leafAddresses(leaf)
	return info, nil
}

// loadOrMakeAuthority returns the authority of the files and how it came to be.
// It makes a new one when both files are missing, and when a file is missing or
// unusable, or the authority is not valid yet or ends within the life of a leaf.
// A replacement is logged as a warning, because the devices that trusted the old
// authority must trust the new one. A refused file stops Open with its error.
func (m *Manager) loadOrMakeAuthority(now time.Time) (*Authority, Outcome, error) {
	a, err := loadAuthority(m.files, now)
	var outcome Outcome
	switch {
	case err == nil:
		return a, Outcome{State: AuthorityKept}, nil
	case errors.Is(err, fs.ErrNotExist):
		outcome = Outcome{State: AuthorityFirst}
		m.log.Info("made the certificate authority of Spork")
	case errors.Is(err, errUnusable):
		outcome = Outcome{State: AuthorityReplaced, Reason: reasonOf(err)}
		m.log.Warn("the certificate authority of Spork is replaced; devices that trusted the old authority must trust the new one",
			slog.String("reason", string(outcome.Reason)), slog.String("detail", m.redact(err)))
	default:
		return nil, Outcome{}, err
	}
	a, err = newAuthority(now, m.rand)
	if err != nil {
		return nil, Outcome{}, err
	}
	if err := a.saveKey(m.files.CAKey); err != nil {
		return nil, Outcome{}, err
	}
	if err := writeCert(m.files.CA, certPEM(a.der)); err != nil {
		return nil, Outcome{}, err
	}
	return a, outcome, nil
}

// loadAuthority reads the authority. Both files missing gives an error that
// wraps fs.ErrNotExist. One file missing gives ReasonMissing. A file that does
// not parse, a key that does not match, a key that is not P-256, a certificate
// that is not an authority or lacks a limit, or a time that is not valid gives
// an error that wraps errUnusable. A refused file gives another error.
func loadAuthority(files Files, now time.Time) (*Authority, error) {
	certFile, certErr := readPEMFile(files.CA, false)
	keyFile, keyErr := readPEMFile(files.CAKey, true)
	if errors.Is(certErr, fs.ErrNotExist) && errors.Is(keyErr, fs.ErrNotExist) {
		return nil, certErr
	}
	for _, err := range []error{certErr, keyErr} {
		if err != nil && !replaceable(err) {
			return nil, err
		}
	}
	if errors.Is(certErr, fs.ErrNotExist) || errors.Is(keyErr, fs.ErrNotExist) {
		return nil, unusable(ReasonMissing, "one of the two authority files is missing")
	}
	if certErr != nil {
		return nil, certErr
	}
	if keyErr != nil {
		return nil, keyErr
	}
	certDER, err := decodeOne(certFile, "CERTIFICATE")
	if err != nil {
		return nil, err
	}
	keyDER, err := decodeOne(keyFile, "PRIVATE KEY")
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParsePKCS8PrivateKey(keyDER)
	if err != nil {
		return nil, unusable(ReasonUnusable, "the authority key does not parse")
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, unusable(ReasonUnusable, "the authority key is not ECDSA P-256")
	}
	a, err := authorityOf(certDER, key)
	if err != nil {
		return nil, err
	}
	if now.Before(a.cert.NotBefore) {
		return nil, unusable(ReasonValidity, "the authority is not valid yet")
	}
	if now.Add(leafLife).After(a.cert.NotAfter) {
		return nil, unusable(ReasonEnding, "the authority ends within the life of a leaf")
	}
	return a, nil
}

// loadLeaf returns the leaf of the files when it is usable for the addresses
// and the time. It returns nil, and no error, when the leaf must be issued
// again: a file is missing or unusable, the signature is not the authority's,
// or the leaf does not fit. A refused file is an error.
func (m *Manager) loadLeaf(want []netip.Addr, now time.Time) (*tls.Certificate, error) {
	certPEM, keyPEM, present, err := m.readLeafFiles()
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, nil
	}
	pair, leaf, ok := parseLeaf(certPEM, keyPEM)
	if !ok || !signedBy(leaf, m.authority.cert) || !fits(leaf, want, now) {
		return nil, nil
	}
	pair.Certificate = [][]byte{pair.Certificate[0], m.authority.der}
	return pair, nil
}

// readLeafFiles reads the files of the leaf. present is false when a file is
// missing or unusable. An error means that a file is refused.
func (m *Manager) readLeafFiles() (certPEM, keyPEM []byte, present bool, err error) {
	certPEM, err = readPEMFile(m.files.Cert, false)
	if err != nil {
		return nil, nil, false, leafFileError(err)
	}
	keyPEM, err = readPEMFile(m.files.Key, true)
	if err != nil {
		return nil, nil, false, leafFileError(err)
	}
	return certPEM, keyPEM, true, nil
}

// leafFileError keeps a refused file as an error. A missing or unusable file
// gives no error: the leaf is issued again.
func leafFileError(err error) error {
	if replaceable(err) {
		return nil
	}
	return err
}

// parseLeaf reads a certificate and its key. It reports false when they do not
// parse, are not one block each, or do not match.
func parseLeaf(certPEM, keyPEM []byte) (*tls.Certificate, *x509.Certificate, bool) {
	if _, err := decodeOne(certPEM, "CERTIFICATE"); err != nil {
		return nil, nil, false
	}
	if _, err := decodeOne(keyPEM, "PRIVATE KEY"); err != nil {
		return nil, nil, false
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, nil, false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, nil, false
	}
	pair.Leaf = leaf
	return &pair, leaf, true
}

// signedBy reports whether the authority signed the leaf.
func signedBy(leaf, authority *x509.Certificate) bool {
	return leaf.CheckSignatureFrom(authority) == nil
}

// logPublicAddresses logs once that the machine has addresses the authority
// does not name. It does not log the addresses.
func (m *Manager) logPublicAddresses() {
	if m.addrs == nil {
		return
	}
	addrs, err := m.addrs()
	if err != nil {
		m.log.Warn("the addresses of the machine could not be read", slog.String("detail", m.redact(err)))
		return
	}
	count := 0
	for _, a := range addrs {
		a = a.Unmap()
		if a.Is4() && !a.IsLoopback() && !a.IsUnspecified() && !Permitted(a) {
			count++
		}
	}
	if count > 0 {
		m.log.Info("the workbench certificate does not name the public addresses of the machine", slog.Int("count", count))
	}
}

// wanted returns the addresses that the leaf names now, sorted: 127.0.0.1 and
// the private IPv4 addresses of the machine. It is called under issueMu, or by
// Open before the manager is shared.
func (m *Manager) wanted(now time.Time) []netip.Addr {
	if m.addrsAt.IsZero() || now.Sub(m.addrsAt) >= addrCacheLife {
		m.addrsAt = now
		m.machine = m.readMachine()
	}
	want := []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1})}
	want = append(want, m.machine...)
	// A further address is named once, and never as loopback: 127.0.0.1 is
	// in the permitted ranges, so the loopback check is needed here.
	for _, a := range m.further {
		if Permitted(a) && !a.IsLoopback() && !slices.Contains(want, a) {
			want = append(want, a)
		}
	}
	slices.SortFunc(want, netip.Addr.Compare)
	return want
}

// readMachine returns the private IPv4 addresses of the machine, without a
// repeat.
func (m *Manager) readMachine() []netip.Addr {
	if m.addrs == nil {
		return nil
	}
	addrs, err := m.addrs()
	if err != nil {
		m.log.Warn("the addresses of the machine could not be read; the workbench certificate names only 127.0.0.1", slog.String("detail", m.redact(err)))
		return nil
	}
	var out []netip.Addr
	for _, a := range addrs {
		a = a.Unmap()
		if !a.IsValid() || !a.Is4() || a.IsLoopback() || a.IsUnspecified() || !Permitted(a) || slices.Contains(out, a) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// fits reports whether the leaf is valid for the time, is not near its end, is
// not a certificate authority, and names every wanted address.
func fits(leaf *x509.Certificate, want []netip.Addr, now time.Time) bool {
	if leaf == nil || leaf.IsCA || now.Before(leaf.NotBefore) || !now.Add(renewBefore).Before(leaf.NotAfter) {
		return false
	}
	have := leafAddresses(leaf)
	for _, w := range want {
		if !slices.Contains(have, w) {
			return false
		}
	}
	return true
}

// leafAddresses returns the IPv4 addresses that a certificate names.
func leafAddresses(leaf *x509.Certificate) []netip.Addr {
	var out []netip.Addr
	for _, ip := range leaf.IPAddresses {
		if a, ok := netip.AddrFromSlice(ip); ok {
			out = append(out, a.Unmap())
		}
	}
	return out
}

// issue makes a leaf for the addresses, writes its key, and makes the leaf the
// one that handshakes get. A failed write keeps the new leaf in memory and
// returns the error. The caller holds issueMu, or is Open.
func (m *Manager) issue(want []netip.Addr, now time.Time) error {
	leaf, err := m.authority.issueLeaf(want, m.files.Key, now, m.rand)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.leaf = leaf
	m.mu.Unlock()
	return writeCert(m.files.Cert, certPEM(leaf.Certificate[0]))
}

// GetCertificate returns the leaf. A connection to an address that the leaf does
// not name, or a leaf near its end, makes a new leaf first. The new leaf is made
// by one handshake at a time, and the others get the leaf that is current. The
// local address of the connection is an address that the listener holds, so it
// belongs to the machine. No value that the client sends enters a certificate.
func (m *Manager) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if m.issueMu.TryLock() {
		m.reissueIfNeeded(hello)
		m.issueMu.Unlock()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.leaf, nil
}

// reissueIfNeeded makes a new leaf when the current one does not fit, and the
// gap since the last issue has passed. The caller holds issueMu.
func (m *Manager) reissueIfNeeded(hello *tls.ClientHelloInfo) {
	now := m.now()
	want := m.wanted(now)
	if local, ok := localAddr(hello); ok && Permitted(local) && !slices.Contains(want, local) {
		want = append(want, local)
		slices.SortFunc(want, netip.Addr.Compare)
	}
	m.mu.Lock()
	cur, last := m.leaf, m.lastIssue
	m.mu.Unlock()
	if fits(cur.Leaf, want, now) || now.Sub(last) < reissueGap {
		return
	}
	m.mu.Lock()
	m.lastIssue = now
	m.mu.Unlock()
	if err := m.issue(want, now); err != nil {
		m.log.Warn("the workbench certificate could not be issued again; the old one stays", slog.String("detail", m.redact(err)))
	}
}

// redact returns the text of an error with the run folder named by a word, so
// a log line has no folder of the machine.
func (m *Manager) redact(err error) string {
	return strings.ReplaceAll(err.Error(), filepath.Dir(m.files.CA), "<run>")
}

// localAddr returns the local address of the connection of a handshake, as an
// IPv4 address.
func localAddr(hello *tls.ClientHelloInfo) (netip.Addr, bool) {
	if hello == nil || hello.Conn == nil || hello.Conn.LocalAddr() == nil {
		return netip.Addr{}, false
	}
	ap, err := netip.ParseAddrPort(hello.Conn.LocalAddr().String())
	if err != nil {
		return netip.Addr{}, false
	}
	return ap.Addr().Unmap(), true
}

// TLSConfig is the TLS config of a listener of Spork. HTTP/2 is not offered: the
// server does not see a *tls.Conn behind the split listener, and nothing of the
// workbench needs it.
func (m *Manager) TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion:     tls.VersionTLS13,
		NextProtos:     []string{"http/1.1"},
		GetCertificate: m.GetCertificate,
	}
}

// writeCert writes a certificate file, owner only, in one step. A certificate
// is public. Never pass a key to it.
func writeCert(path string, data []byte) error {
	if err := store.WriteFileAtomic(path, data, fileMode); err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return nil
}

// certPEM encodes a certificate in PEM.
func certPEM(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
