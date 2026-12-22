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

// fileMode lets only the owner read a certificate file of this package. A key
// file is written with store.WriteSecretFile, which takes no mode.
const fileMode = 0o600

// maxPEMFile is the largest file that this package reads. A certificate or a
// key of this package is far smaller.
const maxPEMFile = 64 << 10

// Reason says why the authority of Spork was replaced. The list is fixed.
type Reason string

const (
	// ReasonMissing is the reason when one of the two authority files is missing.
	ReasonMissing Reason = "missing"
	// ReasonUnusable is the reason when a file does not parse, holds more than one block or
	// text after it, or is open to other users.
	ReasonUnusable Reason = "unusable"
	// ReasonMismatch is the reason when the key does not belong to the certificate.
	ReasonMismatch Reason = "mismatch"
	// ReasonLimits is the reason when the certificate lacks one of the limits of the authority.
	ReasonLimits Reason = "limits"
	// ReasonEnding is the reason when the authority has ended, or ends within the life of a leaf.
	ReasonEnding Reason = "ending"
	// ReasonValidity is the reason when the authority is not valid yet.
	ReasonValidity Reason = "validity"
)

// errUnusable marks a file that exists and must be replaced or made again.
var errUnusable = errors.New("the file is not usable")

// unusableError is errUnusable with the reason that the caller reports. Its
// message never quotes the file.
type unusableError struct {
	reason Reason
	msg    string
}

func (e *unusableError) Error() string { return e.msg }

// Is makes errors.Is(err, errUnusable) true.
func (e *unusableError) Is(target error) bool { return target == errUnusable }

// unusable returns an unusable error with a reason.
func unusable(reason Reason, format string, args ...any) error {
	return &unusableError{reason: reason, msg: errUnusable.Error() + ": " + fmt.Sprintf(format, args...)}
}

// reasonOf returns the reason of an unusable error, or "" for another error.
func reasonOf(err error) Reason {
	var u *unusableError
	if errors.As(err, &u) {
		return u.reason
	}
	return ""
}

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

// ipv6Excluded is the whole IPv6 space. The authority excludes it, so no IPv6
// address is inside the authority.
func ipv6Excluded() []*net.IPNet {
	_, n, err := net.ParseCIDR("::/0")
	if err != nil {
		panic(err)
	}
	return []*net.IPNet{n}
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
	// saveKey writes the key to a file, in PEM, that only the owner can open.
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
		// The purpose limit: a device that trusts the authority trusts it for
		// server authentication only.
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		// RFC 5280 asks for a critical extension. The DNS constraint
		// "invalid" leaves no real host name inside it.
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         []string{"invalid"},
		PermittedIPRanges:           permittedRanges(),
		// The IPv6 limit: the exclusion covers the whole IPv6 space.
		ExcludedIPRanges: ipv6Excluded(),
		// The mail limit: no real mail domain is inside the authority. The
		// authority adds no URI constraint. The purpose limit covers URIs, and
		// a name type that a device does not know in a critical extension can
		// make the device refuse the authority.
		PermittedEmailAddresses: []string{"invalid"},
	}
	der, err := x509.CreateCertificate(random, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("make the certificate of the authority: %w", err)
	}
	return authorityOf(der, key)
}

// parseAuthority parses the certificate of an authority and checks what the
// authority must be: a certificate authority with an ECDSA P-256 key, and the
// limits of this package. It does not check the time.
func parseAuthority(der []byte) (*x509.Certificate, error) {
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, unusable(ReasonUnusable, "the certificate does not parse")
	}
	if !cert.IsCA || cert.KeyUsage&x509.KeyUsageCertSign == 0 {
		return nil, unusable(ReasonUnusable, "it is not a certificate authority")
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, unusable(ReasonUnusable, "its key is not ECDSA P-256")
	}
	if err := checkLimits(cert); err != nil {
		return nil, err
	}
	return cert, nil
}

// checkLimits checks the purpose limit and the name limits. It names the limit
// that is missing.
func checkLimits(c *x509.Certificate) error {
	switch {
	case !slices.Equal(c.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}):
		return unusable(ReasonLimits, "it lacks the purpose limit (server authentication only)")
	case !c.PermittedDNSDomainsCritical || !slices.Equal(c.PermittedDNSDomains, []string{"invalid"}):
		return unusable(ReasonLimits, "it lacks the DNS limit")
	case !sameRanges(c.PermittedIPRanges, permittedRanges()):
		return unusable(ReasonLimits, "it lacks the IPv4 limit")
	case !sameRanges(c.ExcludedIPRanges, ipv6Excluded()):
		return unusable(ReasonLimits, "it lacks the IPv6 limit")
	case !slices.Equal(c.PermittedEmailAddresses, []string{"invalid"}):
		return unusable(ReasonLimits, "it lacks the mail limit")
	}
	return nil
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
		return nil, unusable(ReasonMismatch, "its key does not belong to the certificate")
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
			if err := store.WriteSecretFile(path, data); err != nil {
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
	if err := store.WriteSecretFile(keyPath, data); err != nil {
		return nil, fmt.Errorf("write the key of the workbench certificate: %w", err)
	}
	return &tls.Certificate{Certificate: [][]byte{der, a.der}, PrivateKey: key, Leaf: leaf}, nil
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
