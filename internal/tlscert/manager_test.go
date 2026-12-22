package tlscert

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/config/configtest"
)

// clock is the time of a test. Its now method is the Now option.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

// machine holds the addresses that a test gives the machine.
type machine struct{ addrs []netip.Addr }

func (m *machine) read() ([]netip.Addr, error) { return m.addrs, nil }

// testFiles returns the files of the certificates in a new home folder.
func testFiles(t *testing.T) Files {
	t.Helper()
	l := config.Layout{Home: configtest.Home(t)}
	if err := l.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	return FilesOf(l)
}

// testOptions returns the options of a test. The log goes to logs.
func testOptions(files Files, c *clock, mc *machine, logs *slog.Logger) Options {
	return Options{Files: files, Addrs: mc.read, Now: c.now, Log: logs}
}

// quietLog returns a logger that writes nowhere.
func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// openAt opens the manager of the files at the time of the clock.
func openAt(t *testing.T, files Files, c *clock, mc *machine) *Manager {
	t.Helper()
	m, err := Open(testOptions(files, c, mc, quietLog()))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return m
}

// leafOf returns the certificate that a handshake without a local address gets.
func leafOf(t *testing.T, m *Manager) *tls.Certificate {
	t.Helper()
	cert, err := m.GetCertificate(nil)
	if err != nil {
		t.Fatalf("GetCertificate: %v", err)
	}
	return cert
}

// fakeConn reports a local address, as the connection of a handshake does.
type fakeConn struct {
	net.Conn
	local net.Addr
}

func (c fakeConn) LocalAddr() net.Addr { return c.local }

// helloOn returns a handshake that arrived on the local address.
func helloOn(addr string) *tls.ClientHelloInfo {
	ad, err := netip.ParseAddrPort(addr)
	if err != nil {
		panic(err)
	}
	return &tls.ClientHelloInfo{Conn: fakeConn{local: net.TCPAddrFromAddrPort(ad)}}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// appendFile adds the bytes to the end of a file.
func appendFile(t *testing.T, path string, data []byte) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// parsePKCS8 reads an ECDSA key in PKCS #8 PEM.
func parsePKCS8(t *testing.T, path string) *ecdsa.PrivateKey {
	t.Helper()
	block, _ := pem.Decode(readFile(t, path))
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return k.(*ecdsa.PrivateKey)
}

// writeLeafFiles signs a leaf with the authority of the manager and writes its
// certificate and key to the files. The leaf names 127.0.0.1 and the mutate
// function changes it.
func writeLeafFiles(t *testing.T, files Files, m *Manager, mutate func(*x509.Certificate)) {
	t.Helper()
	leaf, key := signRaw(t, m.authority, func(c *x509.Certificate) {
		c.IPAddresses = []net.IP{net.ParseIP("127.0.0.1").To4()}
		mutate(c)
	})
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files.Key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files.Cert, certPEM(leaf.Raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOpenMakesTheAuthorityOnceAndKeepsIt(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	mc := &machine{}
	m1 := openAt(t, files, c, mc)
	if !m1.Created() || m1.Outcome() != (Outcome{State: AuthorityFirst}) {
		t.Errorf("first Open: Outcome = %+v, Created = %v, want first and true", m1.Outcome(), m1.Created())
	}
	fp1 := m1.Info().AuthorityFingerprint

	m2 := openAt(t, files, c, mc)
	if m2.Created() || m2.Outcome() != (Outcome{State: AuthorityKept}) {
		t.Errorf("second Open: Outcome = %+v, Created = %v, want kept and false", m2.Outcome(), m2.Created())
	}
	if fp2 := m2.Info().AuthorityFingerprint; fp2 != fp1 {
		t.Errorf("authority fingerprint changed: %s, then %s", fp1, fp2)
	}
}

func TestTheLeafIsIssuedAtOpenForTheMachine(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	mc := &machine{addrs: []netip.Addr{
		netip.MustParseAddr("192.168.1.20"),
		netip.MustParseAddr("203.0.113.7"),
	}}
	m := openAt(t, files, c, mc)
	leaf := leafOf(t, m).Leaf
	var got []string
	for _, ip := range leaf.IPAddresses {
		got = append(got, ip.String())
	}
	want := []string{"127.0.0.1", "192.168.1.20"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("IP SANs = %v, want %v", got, want)
	}
	if !leaf.NotAfter.Equal(t0.Add(leafLife)) {
		t.Errorf("leaf NotAfter = %v, want 397 days after t0", leaf.NotAfter)
	}
	if err := verifyFor(leaf, rootsOf(m.authority), "192.168.1.20"); err != nil {
		t.Errorf("verify for the private address: %v", err)
	}
}

func TestOpenKeepsAUsableLeaf(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	mc := &machine{addrs: []netip.Addr{netip.MustParseAddr("192.168.1.20")}}
	fp := openAt(t, files, c, mc).Info().Fingerprint
	beforeFile := readFile(t, files.Cert)

	c.t = t0.Add(time.Hour)
	m := openAt(t, files, c, mc)
	if got := m.Info().Fingerprint; got != fp {
		t.Errorf("the usable leaf was issued again: %s, then %s", fp, got)
	}
	if string(readFile(t, files.Cert)) != string(beforeFile) {
		t.Errorf("the certificate file changed on a start with a usable leaf")
	}
}

func TestOpenIssuesAgainForAnAddressSetThatChanged(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	mc := &machine{addrs: []netip.Addr{netip.MustParseAddr("192.168.1.20")}}
	fp := openAt(t, files, c, mc).Info().Fingerprint

	mc.addrs = []netip.Addr{netip.MustParseAddr("10.0.0.5")}
	m := openAt(t, files, c, mc)
	if got := m.Info().Fingerprint; got == fp {
		t.Fatalf("the leaf was kept although the machine has other addresses now")
	}
	if !slicesContainsAddr(leafOf(t, m).Leaf.IPAddresses, "10.0.0.5") {
		t.Errorf("the new leaf does not name 10.0.0.5")
	}
}

func TestANewAddressIssuesTheLeafAgain(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	mc := &machine{}
	m := openAt(t, files, c, mc)
	before := leafOf(t, m)
	beforeFile := readFile(t, files.Cert)

	c.t = t0.Add(time.Minute)
	after, err := m.GetCertificate(helloOn("192.168.7.9:443"))
	if err != nil {
		t.Fatal(err)
	}
	if after == before {
		t.Fatalf("the leaf was not issued again for a new address")
	}
	if !slicesContainsAddr(after.Leaf.IPAddresses, "192.168.7.9") {
		t.Errorf("the new leaf does not name 192.168.7.9: %v", after.Leaf.IPAddresses)
	}
	if string(readFile(t, files.Cert)) == string(beforeFile) {
		t.Errorf("the certificate file did not change")
	}
}

func TestAKnownAddressKeepsTheLeaf(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	mc := &machine{addrs: []netip.Addr{netip.MustParseAddr("192.168.1.20")}}
	m := openAt(t, files, c, mc)
	before := leafOf(t, m)
	beforeFile := readFile(t, files.Cert)

	c.t = t0.Add(time.Minute)
	after, err := m.GetCertificate(helloOn("192.168.1.20:443"))
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("the leaf was issued again for an address it already names")
	}
	if string(readFile(t, files.Cert)) != string(beforeFile) {
		t.Errorf("the certificate file changed")
	}
}

func TestALeafNearItsEndIsIssuedAgain(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	m := openAt(t, files, c, &machine{})
	before := leafOf(t, m)

	c.t = before.Leaf.NotAfter.Add(-29 * 24 * time.Hour)
	after, err := m.GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}
	if after == before {
		t.Errorf("a leaf 29 days from its end was not issued again")
	}
}

func TestIssuesWaitBetweenTries(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	m := openAt(t, files, c, &machine{})

	c.t = t0.Add(time.Minute)
	first, err := m.GetCertificate(helloOn("192.168.7.9:443"))
	if err != nil {
		t.Fatal(err)
	}
	if !slicesContainsAddr(first.Leaf.IPAddresses, "192.168.7.9") {
		t.Fatalf("the first new address is not named")
	}

	c.t = c.t.Add(5 * time.Second)
	second, err := m.GetCertificate(helloOn("192.168.7.10:443"))
	if err != nil {
		t.Fatal(err)
	}
	if second != first {
		t.Errorf("a second issue came within %v", reissueGap)
	}
	if slicesContainsAddr(second.Leaf.IPAddresses, "192.168.7.10") {
		t.Errorf("the leaf names an address it was not issued for")
	}

	c.t = c.t.Add(reissueGap)
	third, err := m.GetCertificate(helloOn("192.168.7.10:443"))
	if err != nil {
		t.Fatal(err)
	}
	if !slicesContainsAddr(third.Leaf.IPAddresses, "192.168.7.10") {
		t.Errorf("the leaf does not name the address after the gap")
	}
}

func TestHandshakesDuringAReissueGetACertificate(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	mc := &machine{}
	m := openAt(t, files, c, mc)

	// The values are set before the goroutines start: the test reads them
	// from the goroutines, and the manager reads them under its own lock.
	mc.addrs = []netip.Addr{netip.MustParseAddr("192.168.7.9")}
	c.t = t0.Add(time.Minute)

	const handshakes = 64
	var wg sync.WaitGroup
	results := make(chan *tls.Certificate, handshakes)
	for range handshakes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cert, err := m.GetCertificate(helloOn("192.168.7.9:443"))
			if err != nil {
				t.Errorf("GetCertificate: %v", err)
			}
			results <- cert
		}()
	}
	wg.Wait()
	close(results)
	for cert := range results {
		if cert == nil || cert.Leaf == nil {
			t.Errorf("a handshake got no certificate")
		}
	}
	if !slicesContainsAddr(leafOf(t, m).Leaf.IPAddresses, "192.168.7.9") {
		t.Errorf("after the handshakes the leaf does not name the new address")
	}
}

func TestAUnusableLeafIsIssuedAgain(t *testing.T) {
	tests := []struct {
		name   string
		damage func(t *testing.T, files Files, m *Manager, c *clock)
	}{
		{"missing", func(t *testing.T, files Files, _ *Manager, _ *clock) {
			if err := os.Remove(files.Cert); err != nil {
				t.Fatal(err)
			}
		}},
		{"not a certificate", func(t *testing.T, files Files, _ *Manager, _ *clock) {
			if err := os.WriteFile(files.Cert, []byte("junk"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"key that does not match", func(t *testing.T, files Files, _ *Manager, _ *clock) {
			other := testAuthority(t, t0)
			if err := other.saveKey(files.Key); err != nil {
				t.Fatal(err)
			}
		}},
		{"signed by another authority", func(t *testing.T, files Files, _ *Manager, _ *clock) {
			// One issue: the key and the chain belong together, and only the
			// signature is wrong.
			other := testAuthority(t, t0)
			leaf, err := other.issueLeaf([]netip.Addr{netip.MustParseAddr("127.0.0.1")}, files.Key, t0, rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(files.Cert, certPEM(leaf.Certificate[0]), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"past its end", func(t *testing.T, files Files, _ *Manager, c *clock) {
			c.t = t0.Add(leafLife + time.Hour)
		}},
		{"a second certificate block", func(t *testing.T, files Files, _ *Manager, _ *clock) {
			appendFile(t, files.Cert, readFile(t, files.Cert))
		}},
		{"a key block after the certificate", func(t *testing.T, files Files, _ *Manager, _ *clock) {
			appendFile(t, files.Cert, readFile(t, files.Key))
		}},
		{"a certificate that is a CA", func(t *testing.T, files Files, m *Manager, _ *clock) {
			writeLeafFiles(t, files, m, func(c *x509.Certificate) {
				c.IsCA = true
				c.BasicConstraintsValid = true
				c.KeyUsage = x509.KeyUsageCertSign
			})
		}},
		{"not valid yet", func(t *testing.T, files Files, m *Manager, _ *clock) {
			writeLeafFiles(t, files, m, func(c *x509.Certificate) {
				c.NotBefore = t0.Add(time.Hour)
			})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := testFiles(t)
			c := &clock{t: t0}
			mc := &machine{}
			m := openAt(t, files, c, mc)
			before := m.Info()

			tt.damage(t, files, m, c)
			m2 := openAt(t, files, c, mc)
			after := m2.Info()
			if after.Fingerprint == before.Fingerprint {
				t.Errorf("the leaf was kept")
			}
			if after.AuthorityFingerprint != before.AuthorityFingerprint || m2.Created() {
				t.Errorf("the authority changed; it must stay")
			}
		})
	}
}

// handAuthority writes an authority to the files. It has every limit that
// Spork sets. The mutate function changes the template, so a test can make an
// authority that Spork would not make.
func handAuthority(t *testing.T, files Files, key crypto.Signer, mutate func(*x509.Certificate)) {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber:                big.NewInt(42),
		Subject:                     pkix.Name{CommonName: "Spork local authority"},
		NotBefore:                   t0.Add(-time.Hour),
		NotAfter:                    t0.Add(authorityLife),
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid:       true,
		IsCA:                        true,
		ExtKeyUsage:                 []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         []string{"invalid"},
		PermittedIPRanges:           permittedRanges(),
		ExcludedIPRanges:            ipv6Excluded(),
		PermittedEmailAddresses:     []string{"invalid"},
	}
	mutate(tmpl)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files.CA, certPEM(der), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files.CAKey, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestABrokenAuthorityIsReplaced(t *testing.T) {
	p256 := func() crypto.Signer {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	noop := func(*x509.Certificate) {}
	tests := []struct {
		name   string
		reason Reason
		setup  func(t *testing.T, files Files)
	}{
		{"garbage certificate", ReasonUnusable, func(t *testing.T, files Files) {
			if err := os.WriteFile(files.CA, []byte("junk"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"second certificate block", ReasonUnusable, func(t *testing.T, files Files) {
			appendFile(t, files.CA, readFile(t, files.CA))
		}},
		{"key block after the certificate", ReasonUnusable, func(t *testing.T, files Files) {
			appendFile(t, files.CA, readFile(t, files.CAKey))
		}},
		{"text after the certificate", ReasonUnusable, func(t *testing.T, files Files) {
			appendFile(t, files.CA, []byte("trailing text\n"))
		}},
		{"missing key", ReasonMissing, func(t *testing.T, files Files) {
			if err := os.Remove(files.CAKey); err != nil {
				t.Fatal(err)
			}
		}},
		{"missing certificate", ReasonMissing, func(t *testing.T, files Files) {
			if err := os.Remove(files.CA); err != nil {
				t.Fatal(err)
			}
		}},
		{"key of another authority", ReasonMismatch, func(t *testing.T, files Files) {
			other := testAuthority(t, t0)
			if err := other.saveKey(files.CAKey); err != nil {
				t.Fatal(err)
			}
		}},
		{"key is not P-256", ReasonUnusable, func(t *testing.T, files Files) {
			k, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			handAuthority(t, files, k, noop)
		}},
		{"not a certificate authority", ReasonUnusable, func(t *testing.T, files Files) {
			handAuthority(t, files, p256(), func(c *x509.Certificate) { c.IsCA = false })
		}},
		{"lacks the name constraints", ReasonLimits, func(t *testing.T, files Files) {
			handAuthority(t, files, p256(), func(c *x509.Certificate) {
				c.PermittedIPRanges = nil
				c.PermittedDNSDomains = nil
				c.PermittedDNSDomainsCritical = false
			})
		}},
		{"lacks the purpose limit", ReasonLimits, func(t *testing.T, files Files) {
			handAuthority(t, files, p256(), func(c *x509.Certificate) { c.ExtKeyUsage = nil })
		}},
		{"lacks the IPv6 limit", ReasonLimits, func(t *testing.T, files Files) {
			handAuthority(t, files, p256(), func(c *x509.Certificate) { c.ExcludedIPRanges = nil })
		}},
		{"lacks the mail limit", ReasonLimits, func(t *testing.T, files Files) {
			handAuthority(t, files, p256(), func(c *x509.Certificate) { c.PermittedEmailAddresses = nil })
		}},
		{"ends within the life of a leaf", ReasonEnding, func(t *testing.T, files Files) {
			handAuthority(t, files, p256(), func(c *x509.Certificate) { c.NotAfter = t0.Add(300 * 24 * time.Hour) })
		}},
		{"past its end", ReasonEnding, func(t *testing.T, files Files) {
			handAuthority(t, files, p256(), func(c *x509.Certificate) { c.NotAfter = t0.Add(-24 * time.Hour) })
		}},
		{"not valid yet", ReasonValidity, func(t *testing.T, files Files) {
			handAuthority(t, files, p256(), func(c *x509.Certificate) { c.NotBefore = t0.Add(time.Hour) })
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := testFiles(t)
			c := &clock{t: t0}
			openAt(t, files, c, &machine{})
			tt.setup(t, files)

			var logs bytes.Buffer
			m, err := Open(testOptions(files, c, &machine{}, slog.New(slog.NewTextHandler(&logs, nil))))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if got := m.Outcome(); got != (Outcome{State: AuthorityReplaced, Reason: tt.reason}) {
				t.Errorf("Outcome = %+v, want replaced for %s", got, tt.reason)
			}
			if !m.Created() {
				t.Errorf("Created() = false, want true: the authority was not replaced")
			}
			if !strings.Contains(logs.String(), "level=WARN") {
				t.Errorf("no warning in the log: %s", logs.String())
			}
			if strings.Contains(logs.String(), "PRIVATE KEY") {
				t.Errorf("the log holds key material")
			}
			if strings.Contains(logs.String(), filepath.Dir(files.CA)) {
				t.Errorf("the log holds the path of the run folder")
			}
			if err := verifyFor(leafOf(t, m).Leaf, rootsOf(m.authority), "127.0.0.1"); err != nil {
				t.Errorf("the new leaf does not verify: %v", err)
			}
		})
	}
}

func TestATrailingNewlineIsFine(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	mc := &machine{}
	m := openAt(t, files, c, mc)
	before := m.Info()
	for _, path := range []string{files.CA, files.CAKey, files.Cert, files.Key} {
		appendFile(t, path, []byte("\n\n"))
	}
	m2 := openAt(t, files, c, mc)
	if m2.Outcome() != (Outcome{State: AuthorityKept}) {
		t.Errorf("Outcome = %+v, want kept", m2.Outcome())
	}
	if got := m2.Info(); got.Fingerprint != before.Fingerprint || got.AuthorityFingerprint != before.AuthorityFingerprint {
		t.Errorf("a trailing newline changed a certificate")
	}
}

func TestReadRefusesAFileWithMoreThanOneBlock(t *testing.T) {
	tests := []struct {
		name string
		file func(files Files) string
		data func(t *testing.T, files Files) []byte
	}{
		{"authority", func(f Files) string { return f.CA }, func(t *testing.T, f Files) []byte { return readFile(t, f.CAKey) }},
		{"workbench certificate", func(f Files) string { return f.Cert }, func(t *testing.T, f Files) []byte { return readFile(t, f.Cert) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := testFiles(t)
			openAt(t, files, &clock{t: t0}, &machine{})
			appendFile(t, tt.file(files), tt.data(t, files))
			if _, err := Read(files); err == nil {
				t.Errorf("Read with a second block: want an error")
			}
		})
	}
}

func TestTheCertificateFileSizeIsCapped(t *testing.T) {
	dir := t.TempDir()
	exact := filepath.Join(dir, "exact.pem")
	if err := os.WriteFile(exact, bytes.Repeat([]byte("x"), maxPEMFile), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readPEMFile(exact, false); err != nil {
		t.Errorf("a file of %d bytes: %v", maxPEMFile, err)
	}
	over := filepath.Join(dir, "over.pem")
	if err := os.WriteFile(over, bytes.Repeat([]byte("x"), maxPEMFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readPEMFile(over, false); !errors.Is(err, errUnusable) {
		t.Errorf("a file of %d bytes: err = %v, want unusable", maxPEMFile+1, err)
	}
}

func TestAnOversizedLeafFileIsIssuedAgain(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	before := openAt(t, files, c, &machine{}).Info().Fingerprint
	if err := os.WriteFile(files.Cert, bytes.Repeat([]byte("x"), maxPEMFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if after := openAt(t, files, c, &machine{}).Info().Fingerprint; after == before {
		t.Errorf("the leaf was kept for an oversized file")
	}
}

func TestReadMakesNothing(t *testing.T) {
	files := testFiles(t)
	_, err := Read(files)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Read on an empty folder: err = %v, want fs.ErrNotExist", err)
	}
	entries, err := os.ReadDir(filepath.Dir(files.CA))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("Read made %d files", len(entries))
	}
}

func TestReadReturnsWhatOpenMade(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	m := openAt(t, files, c, &machine{addrs: []netip.Addr{netip.MustParseAddr("10.0.0.5")}})
	want := m.Info()

	got, err := Read(files)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got.AuthorityFingerprint != want.AuthorityFingerprint || got.Fingerprint != want.Fingerprint {
		t.Errorf("Read = %s and %s, want %s and %s", got.AuthorityFingerprint, got.Fingerprint, want.AuthorityFingerprint, want.Fingerprint)
	}
	if !got.NotAfter.Equal(want.NotAfter) {
		t.Errorf("NotAfter = %v, want %v", got.NotAfter, want.NotAfter)
	}
	block, _ := pem.Decode(got.AuthorityPEM)
	if block == nil || Fingerprint(block.Bytes) != want.AuthorityFingerprint {
		t.Errorf("AuthorityPEM does not hold the authority")
	}
}

func TestAFilePathIsNotLogged(t *testing.T) {
	files := testFiles(t)
	m := newManager(Options{Files: files})
	got := m.redact(fmt.Errorf("read %s: %w", filepath.Join(filepath.Dir(files.CA), "ca.pem"), fs.ErrNotExist))
	if strings.Contains(got, filepath.Dir(files.CA)) {
		t.Errorf("the redacted message still holds the folder: %q", got)
	}
}

func TestTheTLSConfigServesTLS13Only(t *testing.T) {
	files := testFiles(t)
	m := openAt(t, files, &clock{t: t0}, &machine{})

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "ok")
	})}
	go func() { _ = srv.Serve(tls.NewListener(ln, m.TLSConfig())) }()
	t.Cleanup(func() { _ = srv.Close() })

	url := "https://" + ln.Addr().String() + "/"
	get := func(cfg *tls.Config) (*http.Response, error) {
		client := &http.Client{
			Timeout:   10 * time.Second,
			Transport: &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true},
		}
		return client.Get(url)
	}

	resp, err := get(&tls.Config{RootCAs: rootsOf(m.authority), MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatalf("TLS 1.3 client: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", resp.StatusCode)
	}
	if resp.TLS == nil || resp.TLS.Version != tls.VersionTLS13 {
		t.Errorf("the connection is not TLS 1.3")
	}
	if resp.ProtoMajor != 1 || resp.ProtoMinor != 1 {
		t.Errorf("protocol = HTTP/%d.%d, want HTTP/1.1", resp.ProtoMajor, resp.ProtoMinor)
	}

	if resp, err := get(&tls.Config{RootCAs: rootsOf(m.authority), MaxVersion: tls.VersionTLS12}); err == nil {
		resp.Body.Close()
		t.Errorf("a TLS 1.2 client connected")
	}
	if resp, err := get(&tls.Config{RootCAs: x509.NewCertPool()}); err == nil {
		resp.Body.Close()
		t.Errorf("a client without the authority connected")
	}
}

func TestAPrintedManagerHoldsNoKey(t *testing.T) {
	files := testFiles(t)
	m := openAt(t, files, &clock{t: t0}, &machine{})

	// The keys of the authority and of the leaf, as the file holds them and as
	// the handshake holds them, in every form a formatter could print.
	caKey := parsePKCS8(t, files.CAKey)
	leafKey := leafOf(t, m).PrivateKey.(*ecdsa.PrivateKey)
	var secrets []string
	for _, k := range []*ecdsa.PrivateKey{caKey, leafKey} {
		raw, err := k.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			t.Fatal(err)
		}
		secrets = append(secrets,
			fmt.Sprintf("%x", raw),
			new(big.Int).SetBytes(raw).String(),
			hex.EncodeToString(der),
			base64.StdEncoding.EncodeToString(der),
			"PRIVATE KEY",
		)
	}

	values := []any{
		Files{},
		files,
		&files,
		Info{AuthorityPEM: []byte("x")},
		m.Info(),
		&Info{},
		Options{Files: files, Rand: rand.Reader},
		m,
		reflect.ValueOf(m).Elem().Interface(),
		m.authority,
		m.Outcome(),
	}
	verbs := []string{"%v", "%+v", "%#v", "%s"}
	for _, v := range values {
		for _, verb := range verbs {
			out := fmt.Sprintf(verb, v)
			for _, s := range secrets {
				if strings.Contains(out, s) {
					t.Errorf("%T with %s holds key material", v, verb)
				}
			}
		}
	}
}

func slicesContainsAddr(ips []net.IP, want string) bool {
	for _, ip := range ips {
		if ip.String() == want {
			return true
		}
	}
	return false
}

// TestReadNamesTheUnusableFile checks that Read names the file that it cannot
// use, by its base name, and does not quote its content.
func TestReadNamesTheUnusableFile(t *testing.T) {
	dir := t.TempDir()
	files := Files{CA: filepath.Join(dir, "ca.pem"), CAKey: filepath.Join(dir, "ca.key"), Cert: filepath.Join(dir, "workbench.pem"), Key: filepath.Join(dir, "workbench.key")}
	if err := os.WriteFile(files.CA, []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Read(files)
	var fe *FileError
	if !errors.As(err, &fe) || fe.Name != "ca.pem" {
		t.Fatalf("Read error = %v, want a FileError for ca.pem", err)
	}
	if strings.Contains(err.Error(), "junk") || strings.Contains(err.Error(), dir) {
		t.Errorf("error = %q, want no content and no folder", err)
	}
	if err := os.Remove(files.CA); err != nil {
		t.Fatal(err)
	}
	_, err = Read(files)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing authority: error = %v, want fs.ErrNotExist", err)
	}
}

// openWithFurther opens the manager of the files with the further addresses.
func openWithFurther(t *testing.T, files Files, c *clock, mc *machine, further ...netip.Addr) *Manager {
	t.Helper()
	opts := testOptions(files, c, mc, quietLog())
	opts.Further = further
	m, err := Open(opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return m
}

// A further address is named by the leaf, and a reopen keeps the leaf until
// the set of addresses changes. The authority stays in both cases.
func TestTheLeafNamesAFurtherAddress(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	mc := &machine{addrs: []netip.Addr{netip.MustParseAddr("192.168.1.20")}}
	further := netip.MustParseAddr("192.168.1.30")

	m := openWithFurther(t, files, c, mc, further)
	leaf := leafOf(t, m)
	if !slicesContainsAddr(leaf.Leaf.IPAddresses, "192.168.1.30") {
		t.Fatalf("the leaf does not name the further address: %v", leaf.Leaf.IPAddresses)
	}
	if err := verifyFor(leaf.Leaf, rootsOf(m.authority), "192.168.1.30"); err != nil {
		t.Errorf("a device that trusts the authority does not accept the leaf for the further address: %v", err)
	}
	fp, authority := m.Info().Fingerprint, m.Info().AuthorityFingerprint

	again := openWithFurther(t, files, c, mc, further)
	if got := again.Info().Fingerprint; got != fp {
		t.Errorf("a reopen without a change issued the leaf again")
	}

	changed := openWithFurther(t, files, c, mc, netip.MustParseAddr("192.168.1.31"))
	if got := changed.Info().Fingerprint; got == fp {
		t.Errorf("a new further address did not issue the leaf again")
	}
	if got := changed.Info().AuthorityFingerprint; got != authority {
		t.Errorf("a new further address replaced the authority")
	}
	if !slicesContainsAddr(leafOf(t, changed).Leaf.IPAddresses, "192.168.1.31") {
		t.Errorf("the new leaf does not name 192.168.1.31")
	}
}

// The ranges of network.addresses and of the certificate are the same, less
// loopback: a further address that the certificate may name is accepted, and
// every other address is refused.
func TestNetworkAddressesMatchTheRanges(t *testing.T) {
	candidates := []string{
		"9.255.255.255", "10.0.0.0", "10.255.255.255", "11.0.0.0",
		"172.15.255.255", "172.16.0.0", "172.31.255.255", "172.32.0.0",
		"192.167.255.255", "192.168.0.0", "192.168.255.255", "192.169.0.0",
		"100.63.255.255", "100.64.0.0", "100.127.255.255", "100.128.0.0",
		"169.253.255.255", "169.254.0.0", "169.254.255.255", "169.255.0.0",
		"127.0.0.1", "127.255.255.255", "128.0.0.1", "0.0.0.0",
	}
	for _, text := range candidates {
		addr := netip.MustParseAddr(text)
		accepted := len(config.Network{Addresses: []string{text}}.Addrs()) == 1
		want := Permitted(addr) && !addr.IsLoopback()
		if accepted != want {
			t.Errorf("%s: network.addresses accepts it = %v, want %v (Permitted = %v)", text, accepted, want, Permitted(addr))
		}
	}
}
