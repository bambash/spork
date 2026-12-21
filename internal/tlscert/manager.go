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

// Options are what Open takes. A nil Addrs names only 127.0.0.1. A nil Now is
// time.Now, a nil Rand is crypto/rand.Reader, and a nil Log is
// slog.Default.
type Options struct {
	Files Files
	// Addrs returns the addresses of the machine. The daemon passes the same
	// function as the Host allow-list.
	Addrs func() ([]netip.Addr, error)
	Now   func() time.Time
	Rand  io.Reader
	Log   *slog.Logger
}

// Info describes the certificates for the workbench, the API and the command
// line. It holds no key.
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
	files Files
	addrs func() ([]netip.Addr, error)
	now   func() time.Time
	rand  io.Reader
	log   *slog.Logger

	authority *Authority
	created   bool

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
// makes sure the leaf fits the machine now. Created reports whether this call
// made the authority.
func Open(opts Options) (*Manager, error) {
	m := newManager(opts)
	now := m.now()

	a, err := m.loadOrMakeAuthority(now)
	if err != nil {
		return nil, err
	}
	m.authority = a

	m.logPublicAddresses()
	want := m.wanted(now)
	leaf, err := m.loadLeaf(want, now)
	if err != nil {
		return nil, err
	}
	if leaf == nil {
		m.mu.Lock()
		err = m.issueLocked(want, now)
		m.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return m, nil
	}
	m.leaf = leaf
	return m, nil
}

func newManager(opts Options) *Manager {
	m := &Manager{
		files: opts.Files,
		addrs: opts.Addrs,
		now:   opts.Now,
		rand:  opts.Rand,
		log:   opts.Log,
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

// Created reports whether Open made the authority.
func (m *Manager) Created() bool { return m.created }

// Info describes the certificates now.
func (m *Manager) Info() Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	info := Info{
		AuthorityFingerprint: Fingerprint(m.authority.der),
		AuthorityPEM:         pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: m.authority.der}),
	}
	if m.leaf != nil {
		info.Fingerprint = Fingerprint(m.leaf.Certificate[0])
		info.NotAfter = m.leaf.Leaf.NotAfter
		info.Addresses = leafAddresses(m.leaf.Leaf)
	}
	return info
}

// Read reads the authority and the leaf without making or changing anything. It
// returns an error that wraps fs.ErrNotExist when there is no authority. The
// leaf fields stay empty when there is no leaf. The command line uses it.
func Read(files Files) (Info, error) {
	caPEM, err := readPEMFile(files.CA, false)
	if err != nil {
		return Info{}, err
	}
	block, _ := pem.Decode(caPEM)
	if block == nil || block.Type != "CERTIFICATE" {
		return Info{}, fmt.Errorf("%w: the authority file is not a certificate", errUnusable)
	}
	if _, err := parseAuthority(block.Bytes); err != nil {
		return Info{}, err
	}
	info := Info{
		AuthorityFingerprint: Fingerprint(block.Bytes),
		AuthorityPEM:         caPEM,
	}
	leafPEM, err := readPEMFile(files.Cert, false)
	if errors.Is(err, fs.ErrNotExist) {
		return info, nil
	}
	if err != nil {
		return Info{}, err
	}
	leafBlock, _ := pem.Decode(leafPEM)
	if leafBlock == nil || leafBlock.Type != "CERTIFICATE" {
		return Info{}, fmt.Errorf("%w: the workbench certificate file is not a certificate", errUnusable)
	}
	leaf, err := x509.ParseCertificate(leafBlock.Bytes)
	if err != nil {
		return Info{}, fmt.Errorf("%w: the workbench certificate does not parse", errUnusable)
	}
	info.Fingerprint = Fingerprint(leafBlock.Bytes)
	info.NotAfter = leaf.NotAfter
	info.Addresses = leafAddresses(leaf)
	return info, nil
}

// loadOrMakeAuthority returns the authority of the files. It makes a new one
// when both files are missing, and when one of them is missing or unusable, or
// the authority ends within the life of a leaf. A replacement is logged as a
// warning, because the devices that trusted the old authority must trust the
// new one. A file that is refused stops Open with its error.
func (m *Manager) loadOrMakeAuthority(now time.Time) (*Authority, error) {
	a, err := loadAuthority(m.files, now)
	switch {
	case err == nil:
		return a, nil
	case errors.Is(err, fs.ErrNotExist):
		m.log.Info("made the certificate authority of Spork")
	case errors.Is(err, errUnusable):
		m.log.Warn("the certificate authority of Spork is replaced; devices that trusted the old authority must trust the new one", slog.String("reason", err.Error()))
	default:
		return nil, err
	}
	a, err = newAuthority(now, m.rand)
	if err != nil {
		return nil, err
	}
	if err := a.saveKey(m.files.CAKey); err != nil {
		return nil, err
	}
	if err := writeFile(m.files.CA, pemBlock("CERTIFICATE", a.der)); err != nil {
		return nil, err
	}
	m.created = true
	return a, nil
}

// loadAuthority reads the authority. Both files missing gives an error that
// wraps fs.ErrNotExist. One file missing, a file that does not parse, a key
// that does not match, a key that is not P-256, a certificate that is not an
// authority or lacks the name constraints, or an authority that ends within the
// life of a leaf gives an error that wraps errUnusable. A refused file gives
// another error.
func loadAuthority(files Files, now time.Time) (*Authority, error) {
	certPEM, certErr := readPEMFile(files.CA, false)
	keyPEM, keyErr := readPEMFile(files.CAKey, true)
	if errors.Is(certErr, fs.ErrNotExist) && errors.Is(keyErr, fs.ErrNotExist) {
		return nil, certErr
	}
	for _, err := range []error{certErr, keyErr} {
		if err != nil && !replaceable(err) {
			return nil, err
		}
	}
	if certErr != nil {
		return nil, fmt.Errorf("%w: %s", errUnusable, certErr.Error())
	}
	if keyErr != nil {
		return nil, fmt.Errorf("%w: %s", errUnusable, keyErr.Error())
	}
	certBlock, _ := pem.Decode(certPEM)
	if certBlock == nil || certBlock.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("%w: the authority file is not a certificate", errUnusable)
	}
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil || keyBlock.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("%w: the authority key is not a PKCS #8 key", errUnusable)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%w: the authority key does not parse", errUnusable)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, fmt.Errorf("%w: the authority key is not ECDSA P-256", errUnusable)
	}
	a, err := authorityOf(certBlock.Bytes, key)
	if err != nil {
		return nil, err
	}
	if now.Add(leafLife).After(a.cert.NotAfter) {
		return nil, fmt.Errorf("%w: the authority ends within the life of a leaf", errUnusable)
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

// signedBy reports whether the authority signed the leaf.
func signedBy(leaf, authority *x509.Certificate) bool {
	return leaf.CheckSignatureFrom(authority) == nil
}

// parseLeaf reads a certificate and its key. It reports false when they do not
// parse or do not match.
func parseLeaf(certPEM, keyPEM []byte) (*tls.Certificate, *x509.Certificate, bool) {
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

// logPublicAddresses logs once that the machine has addresses the authority
// does not name. It does not log the addresses.
func (m *Manager) logPublicAddresses() {
	if m.addrs == nil {
		return
	}
	addrs, err := m.addrs()
	if err != nil {
		m.log.Warn("the addresses of the machine could not be read", slog.String("error", err.Error()))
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
// the private IPv4 addresses of the machine. The caller holds no lock when it
// is Open; GetCertificate calls it with the lock.
func (m *Manager) wanted(now time.Time) []netip.Addr {
	if m.addrsAt.IsZero() || now.Sub(m.addrsAt) >= addrCacheLife {
		m.addrsAt = now
		m.machine = m.readMachine()
	}
	want := []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1})}
	want = append(want, m.machine...)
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
		m.log.Warn("the addresses of the machine could not be read; the workbench certificate names only 127.0.0.1", slog.String("error", err.Error()))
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

// fits reports whether the leaf is valid for the time, is not near its end and
// names every wanted address.
func fits(leaf *x509.Certificate, want []netip.Addr, now time.Time) bool {
	if leaf == nil || !now.Add(renewBefore).Before(leaf.NotAfter) {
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

// issueLocked makes a leaf for the addresses, writes its key and then its
// chain, and makes it the leaf. A failed write keeps the new leaf in memory and
// returns the error. The caller holds the lock, or is Open.
func (m *Manager) issueLocked(want []netip.Addr, now time.Time) error {
	leaf, err := m.authority.issueLeaf(want, m.files.Key, now, m.rand)
	if err != nil {
		return err
	}
	m.leaf = leaf
	if err := writeFile(m.files.Cert, chainPEM(leaf.Certificate)); err != nil {
		return err
	}
	return nil
}

// GetCertificate returns the leaf. A connection to an address that the leaf does
// not name, or a leaf near its end, makes a new leaf first. The local address of
// the connection is an address that the listener holds, so it belongs to the
// machine. No value that the client sends enters a certificate.
func (m *Manager) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	want := m.wanted(now)
	if local, ok := localAddr(hello); ok && Permitted(local) && !slices.Contains(want, local) {
		want = append(want, local)
		slices.SortFunc(want, netip.Addr.Compare)
	}
	if fits(m.leaf.Leaf, want, now) || now.Sub(m.lastIssue) < reissueGap {
		return m.leaf, nil
	}
	m.lastIssue = now
	if err := m.issueLocked(want, now); err != nil {
		m.log.Warn("the workbench certificate could not be issued again; the old one stays", slog.String("error", err.Error()))
	}
	return m.leaf, nil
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

// writeFile writes a file of this package, owner only, in one step.
func writeFile(path string, data []byte) error {
	if err := store.WriteFileAtomic(path, data, fileMode); err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return nil
}

// pemBlock encodes one PEM block.
func pemBlock(typ string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der})
}
