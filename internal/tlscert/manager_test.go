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
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/config"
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
	l := config.Layout{Home: t.TempDir()}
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

// leafOf returns the certificate that the TLS handshake would send without a
// local address.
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

func TestOpenMakesTheAuthorityOnceAndKeepsIt(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	mc := &machine{}
	m1 := openAt(t, files, c, mc)
	if !m1.Created() {
		t.Errorf("first Open: Created() = false, want true")
	}
	fp1 := m1.Info().AuthorityFingerprint

	m2 := openAt(t, files, c, mc)
	if m2.Created() {
		t.Errorf("second Open: Created() = true, want false")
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

func TestAnUnusableLeafIsIssuedAgain(t *testing.T) {
	tests := []struct {
		name   string
		damage func(t *testing.T, files Files, c *clock)
	}{
		{"missing", func(t *testing.T, files Files, c *clock) {
			if err := os.Remove(files.Cert); err != nil {
				t.Fatal(err)
			}
		}},
		{"not a certificate", func(t *testing.T, files Files, c *clock) {
			if err := os.WriteFile(files.Cert, []byte("junk"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"key that does not match", func(t *testing.T, files Files, c *clock) {
			other := testAuthority(t, t0)
			if err := other.saveKey(files.Key); err != nil {
				t.Fatal(err)
			}
		}},
		{"signed by another authority", func(t *testing.T, files Files, c *clock) {
			// One issue: the key and the chain belong together, and only the
			// signature is wrong.
			other := testAuthority(t, t0)
			leaf, err := other.issueLeaf([]netip.Addr{netip.MustParseAddr("127.0.0.1")}, files.Key, t0, rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(files.Cert, chainPEM(leaf.Certificate), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"past its end", func(t *testing.T, files Files, c *clock) {
			c.t = t0.Add(leafLife + time.Hour)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := testFiles(t)
			c := &clock{t: t0}
			mc := &machine{}
			m := openAt(t, files, c, mc)
			before := m.Info()
			authorityBefore := before.AuthorityFingerprint

			tt.damage(t, files, c)
			m2 := openAt(t, files, c, mc)
			after := m2.Info()
			if after.Fingerprint == before.Fingerprint {
				t.Errorf("the leaf was kept")
			}
			if after.AuthorityFingerprint != authorityBefore || m2.Created() {
				t.Errorf("the authority changed; it must stay")
			}
		})
	}
}

// handAuthority writes an authority to the files. The mutate function changes
// the template, so a test can make an authority that Spork would not make.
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
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         []string{"invalid"},
		PermittedIPRanges:           permittedRanges(),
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
	if err := os.WriteFile(files.CA, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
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
		name  string
		setup func(t *testing.T, files Files)
	}{
		{"garbage certificate", func(t *testing.T, files Files) {
			if err := os.WriteFile(files.CA, []byte("junk"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"missing key", func(t *testing.T, files Files) {
			if err := os.Remove(files.CAKey); err != nil {
				t.Fatal(err)
			}
		}},
		{"missing certificate", func(t *testing.T, files Files) {
			if err := os.Remove(files.CA); err != nil {
				t.Fatal(err)
			}
		}},
		{"key of another authority", func(t *testing.T, files Files) {
			other := testAuthority(t, t0)
			if err := other.saveKey(files.CAKey); err != nil {
				t.Fatal(err)
			}
		}},
		{"key is not P-256", func(t *testing.T, files Files) {
			k, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			handAuthority(t, files, k, noop)
		}},
		{"not a certificate authority", func(t *testing.T, files Files) {
			handAuthority(t, files, p256(), func(c *x509.Certificate) { c.IsCA = false })
		}},
		{"lacks the name constraints", func(t *testing.T, files Files) {
			handAuthority(t, files, p256(), func(c *x509.Certificate) {
				c.PermittedIPRanges = nil
				c.PermittedDNSDomains = nil
				c.PermittedDNSDomainsCritical = false
			})
		}},
		{"ends within the life of a leaf", func(t *testing.T, files Files) {
			handAuthority(t, files, p256(), func(c *x509.Certificate) { c.NotAfter = t0.Add(300 * 24 * time.Hour) })
		}},
		{"past its end", func(t *testing.T, files Files) {
			handAuthority(t, files, p256(), func(c *x509.Certificate) { c.NotAfter = t0.Add(-24 * time.Hour) })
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
			if !m.Created() {
				t.Errorf("Created() = false, want true: the authority was not replaced")
			}
			if !strings.Contains(logs.String(), "level=WARN") {
				t.Errorf("no warning in the log: %s", logs.String())
			}
			if strings.Contains(logs.String(), "PRIVATE KEY") {
				t.Errorf("the log holds key material")
			}
			if err := verifyFor(leafOf(t, m).Leaf, rootsOf(m.authority), "127.0.0.1"); err != nil {
				t.Errorf("the new leaf does not verify: %v", err)
			}
		})
	}
}

func TestOpenRefusesAFileThatIsNotARegularFile(t *testing.T) {
	files := testFiles(t)
	if err := os.Mkdir(files.CA, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := Open(testOptions(files, &clock{t: t0}, &machine{}, quietLog()))
	if err == nil {
		t.Fatal("Open with a folder in place of the certificate: want an error")
	}
	if errors.Is(err, errUnusable) {
		t.Errorf("the file was replaced; it must be refused")
	}
	if _, statErr := os.Stat(files.CAKey); !errors.Is(statErr, fs.ErrNotExist) {
		t.Errorf("a key was written beside a refused file")
	}
}

func TestOpenRefusesASymbolicLink(t *testing.T) {
	files := testFiles(t)
	c := &clock{t: t0}
	openAt(t, files, c, &machine{})

	target := filepath.Join(t.TempDir(), "elsewhere.pem")
	if err := os.WriteFile(target, readFile(t, files.CA), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(files.CA); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, files.CA); err != nil {
		t.Skipf("symbolic links are not available: %v", err)
	}
	_, err := Open(testOptions(files, c, &machine{}, quietLog()))
	if err == nil {
		t.Fatal("Open with a symbolic link as the certificate: want an error")
	}
	if errors.Is(err, errUnusable) {
		t.Errorf("the link was replaced; it must be refused")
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
	if len(got.AuthorityPEM) == 0 || !strings.Contains(string(got.AuthorityPEM), "BEGIN CERTIFICATE") {
		t.Errorf("AuthorityPEM is not a certificate")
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

	// The keys, read from the files the test owns, in every form a formatter
	// could print.
	caKey := parsePKCS8(t, files.CAKey)
	leafKey := leafOf(t, m).PrivateKey.(*ecdsa.PrivateKey)
	var secrets []string
	for _, k := range []*ecdsa.PrivateKey{caKey, leafKey} {
		raw, err := k.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		secrets = append(secrets, fmt.Sprintf("%x", raw), new(big.Int).SetBytes(raw).String())
	}
	secrets = append(secrets, "PRIVATE KEY")

	values := []any{
		Files{},
		files,
		Info{AuthorityPEM: []byte("x")},
		m.Info(),
		Options{Files: files, Rand: rand.Reader},
		m,
		m.authority,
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

func slicesContainsAddr(ips []net.IP, want string) bool {
	for _, ip := range ips {
		if ip.String() == want {
			return true
		}
	}
	return false
}
