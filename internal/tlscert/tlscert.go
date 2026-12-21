// Package tlscert makes and reads the certificate authority of Spork and the
// certificate of the workbench. It issues the workbench certificate again when
// the machine has a new address or the certificate nears its end.
//
// The package imports config and store and nothing else from Spork. The
// addresses of the machine and the clock come in as functions.
package tlscert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/bambash/spork/internal/store"
)

const (
	authorityLife = 10 * 365 * 24 * time.Hour
	leafLife      = 397 * 24 * time.Hour
	// renewBefore is how long before its end a certificate is made again.
	renewBefore = 30 * 24 * time.Hour
	// backdate covers a clock of a device that is a little behind.
	backdate = time.Hour
)

// fileMode lets only the owner read a file of this package. On Windows,
// store.WriteFileAtomic makes such a file owner only.
const fileMode = 0o600

// maxPEMFile is more than a certificate or a key of this package ever takes.
const maxPEMFile = 64 << 10

// errUnusable marks a file that exists and must be replaced or made again.
// Its wrappers never quote the file.
var errUnusable = errors.New("the file is not usable")

// permittedRanges are the only addresses that the authority may vouch for. A
// device that trusts the authority then trusts it for no site of the internet,
// also when somebody copies its key.
func permittedRanges() []*net.IPNet {
	cidrs := []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16", "127.0.0.0/8"}
	out := make([]*net.IPNet, len(cidrs))
	for i, c := range cidrs {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic(err)
		}
		out[i] = n
	}
	return out
}

// Permitted reports whether the authority may name the address.
func Permitted(a netip.Addr) bool {
	a = a.Unmap()
	if !a.Is4() {
		return false
	}
	for _, n := range permittedRanges() {
		if n.Contains(a.AsSlice()) {
			return true
		}
	}
	return false
}

// Authority is the certificate authority of Spork. Its key is held by the
// closures, not in a field, and its String and GoString print no key.
type Authority struct {
	cert *x509.Certificate
	der  []byte
	// sign issues a certificate from a template for a public key.
	sign func(template *x509.Certificate, pub any, random io.Reader) ([]byte, error)
	// saveKey writes the key to a file, in PEM, with the owner-only mode.
	saveKey func(path string) error
}

// String prints no key.
func (a *Authority) String() string { return "tlscert.Authority(key redacted)" }

// GoString prints no key.
func (a *Authority) GoString() string { return a.String() }

func serial(random io.Reader) (*big.Int, error) {
	n, err := rand.Int(random, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, fmt.Errorf("make a serial number: %w", err)
	}
	return n.Add(n, big.NewInt(1)), nil
}

// newAuthority makes a new authority.
func newAuthority(now time.Time, random io.Reader) (*Authority, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), random)
	if err != nil {
		return nil, fmt.Errorf("make the key of the authority: %w", err)
	}
	sn, err := serial(random)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          sn,
		Subject:               pkix.Name{CommonName: "Spork local authority", Organization: []string{"Spork"}},
		NotBefore:             now.Add(-backdate),
		NotAfter:              now.Add(authorityLife),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		// RFC 5280 asks for a critical extension. The DNS constraint
		// "invalid" leaves no real host name inside it.
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         []string{"invalid"},
		PermittedIPRanges:           permittedRanges(),
	}
	der, err := x509.CreateCertificate(random, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("make the certificate of the authority: %w", err)
	}
	return authorityOf(der, key)
}

// parseAuthority parses the certificate of an authority and checks what the
// authority must be: a certificate authority with an ECDSA P-256 key and the
// name constraints of this package. It does not check the time. A failure
// wraps errUnusable.
func parseAuthority(der []byte) (*x509.Certificate, error) {
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("%w: the certificate does not parse", errUnusable)
	}
	if !cert.IsCA || cert.KeyUsage&x509.KeyUsageCertSign == 0 {
		return nil, fmt.Errorf("%w: it is not a certificate authority", errUnusable)
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, fmt.Errorf("%w: its key is not ECDSA P-256", errUnusable)
	}
	if !cert.PermittedDNSDomainsCritical || !slices.Equal(cert.PermittedDNSDomains, []string{"invalid"}) || !sameRanges(cert.PermittedIPRanges, permittedRanges()) {
		return nil, fmt.Errorf("%w: it lacks the name constraints", errUnusable)
	}
	return cert, nil
}

// sameRanges reports whether both lists hold the same networks.
func sameRanges(got, want []*net.IPNet) bool {
	if len(got) != len(want) {
		return false
	}
	for _, w := range want {
		found := false
		for _, g := range got {
			if g.String() == w.String() {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// authorityOf builds an Authority from its certificate and its key, and checks
// that they belong together.
func authorityOf(der []byte, key *ecdsa.PrivateKey) (*Authority, error) {
	cert, err := parseAuthority(der)
	if err != nil {
		return nil, err
	}
	if !key.PublicKey.Equal(cert.PublicKey) {
		return nil, fmt.Errorf("%w: its key does not belong to the certificate", errUnusable)
	}
	return &Authority{
		cert: cert,
		der:  der,
		sign: func(template *x509.Certificate, pub any, random io.Reader) ([]byte, error) {
			return x509.CreateCertificate(random, template, cert, pub, key)
		},
		saveKey: func(path string) error {
			keyDER, err := x509.MarshalPKCS8PrivateKey(key)
			if err != nil {
				return fmt.Errorf("write the key of the authority: %w", err)
			}
			data := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
			if err := store.WriteFileAtomic(path, data, fileMode); err != nil {
				return fmt.Errorf("write the key of the authority: %w", err)
			}
			return nil
		},
	}, nil
}

// issueLeaf makes a leaf for the addresses, signed by the authority, and writes
// its key to keyPath. The addresses must be Permitted. The returned certificate
// is the leaf, then the authority, which is what the TLS config sends. No key
// bytes leave this function.
func (a *Authority) issueLeaf(addrs []netip.Addr, keyPath string, now time.Time, random io.Reader) (*tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), random)
	if err != nil {
		return nil, fmt.Errorf("make the key of the workbench certificate: %w", err)
	}
	sn, err := serial(random)
	if err != nil {
		return nil, err
	}
	notAfter := now.Add(leafLife)
	if a.cert.NotAfter.Before(notAfter) {
		notAfter = a.cert.NotAfter
	}
	ips := make([]net.IP, len(addrs))
	for i, ip := range addrs {
		ips[i] = ip.AsSlice()
	}
	tmpl := &x509.Certificate{
		SerialNumber:          sn,
		Subject:               pkix.Name{CommonName: "Spork workbench"},
		NotBefore:             now.Add(-backdate),
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           ips,
	}
	der, err := a.sign(tmpl, &key.PublicKey, random)
	if err != nil {
		return nil, fmt.Errorf("sign the workbench certificate: %w", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("read the workbench certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("write the key of the workbench certificate: %w", err)
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	if err := store.WriteFileAtomic(keyPath, data, fileMode); err != nil {
		return nil, fmt.Errorf("write the key of the workbench certificate: %w", err)
	}
	return &tls.Certificate{Certificate: [][]byte{der, a.der}, PrivateKey: key, Leaf: leaf}, nil
}

// chainPEM encodes the workbench certificate and the authority in PEM.
func chainPEM(chain [][]byte) []byte {
	var out []byte
	for _, der := range chain {
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	return out
}

// Fingerprint returns the SHA-256 fingerprint of a certificate as the browsers
// show it: upper-case hex pairs joined by colons.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}
