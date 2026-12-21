package tlscert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// t0 is the fixed time of the tests.
var t0 = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

// testAuthority makes an authority at the time.
func testAuthority(t *testing.T, now time.Time) *Authority {
	t.Helper()
	a, err := newAuthority(now, rand.Reader)
	if err != nil {
		t.Fatalf("newAuthority: %v", err)
	}
	return a
}

// issueFor issues a leaf for the addresses from the authority, with its key in
// a temporary file.
func issueFor(t *testing.T, a *Authority, addrs ...netip.Addr) *tls.Certificate {
	t.Helper()
	cert, err := a.issueLeaf(addrs, filepath.Join(t.TempDir(), "workbench.key"), t0, rand.Reader)
	if err != nil {
		t.Fatalf("issueLeaf: %v", err)
	}
	return cert
}

// rootsOf returns a pool with the certificate of the authority only.
func rootsOf(a *Authority) *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(a.cert)
	return pool
}

// verifyWith verifies a leaf against the roots, for a name and a purpose, at the
// fixed time. An empty name skips the name check of the verifier; the name
// constraints of the authority still apply to every name of the leaf.
func verifyWith(leaf *x509.Certificate, roots *x509.CertPool, name string, usage x509.ExtKeyUsage) error {
	_, err := leaf.Verify(x509.VerifyOptions{
		DNSName:     name,
		Roots:       roots,
		CurrentTime: t0,
		KeyUsages:   []x509.ExtKeyUsage{usage},
	})
	return err
}

// verifyFor verifies a leaf for server authentication.
func verifyFor(leaf *x509.Certificate, roots *x509.CertPool, name string) error {
	return verifyWith(leaf, roots, name, x509.ExtKeyUsageServerAuth)
}

// signRaw signs a leaf by hand with the authority, with the default fields of a
// workbench certificate. The mutate function changes them. The key is returned
// so that a test can write the leaf to the files.
func signRaw(t *testing.T, a *Authority, mutate func(*x509.Certificate)) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sn, err := serial(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: sn,
		Subject:      pkix.Name{CommonName: "Spork workbench"},
		NotBefore:    t0.Add(-backdate),
		NotAfter:     t0.Add(leafLife),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	mutate(tmpl)
	der, err := a.sign(tmpl, &key.PublicKey, rand.Reader)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return leaf, key
}

// requireNameError checks that a verification failed because the authority does
// not vouch for the name.
func requireNameError(t *testing.T, err error) {
	t.Helper()
	var inv x509.CertificateInvalidError
	if !errors.As(err, &inv) || inv.Reason != x509.CANotAuthorizedForThisName {
		t.Fatalf("verify: err = %v, want a name constraint error", err)
	}
}

func TestTheAuthorityHasTheRightFields(t *testing.T) {
	a := testAuthority(t, t0)
	c := a.cert

	if !c.IsCA || !c.BasicConstraintsValid {
		t.Errorf("IsCA = %v, BasicConstraintsValid = %v, want both true", c.IsCA, c.BasicConstraintsValid)
	}
	if c.MaxPathLen != 0 || !c.MaxPathLenZero {
		t.Errorf("MaxPathLen = %d, MaxPathLenZero = %v, want 0 and true", c.MaxPathLen, c.MaxPathLenZero)
	}
	if c.KeyUsage != x509.KeyUsageCertSign|x509.KeyUsageCRLSign {
		t.Errorf("KeyUsage = %v, want CertSign and CRLSign", c.KeyUsage)
	}
	if !slices.Equal(c.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}) {
		t.Errorf("ExtKeyUsage = %v, want ServerAuth only", c.ExtKeyUsage)
	}
	pub, ok := c.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		t.Errorf("the key is not ECDSA P-256")
	}
	if c.SignatureAlgorithm != x509.ECDSAWithSHA256 {
		t.Errorf("SignatureAlgorithm = %v, want ECDSA with SHA-256", c.SignatureAlgorithm)
	}
	if !c.NotBefore.Equal(t0.Add(-backdate)) || !c.NotAfter.Equal(t0.Add(authorityLife)) {
		t.Errorf("validity = %v to %v, want one hour before t0 to ten years after", c.NotBefore, c.NotAfter)
	}
	if c.Subject.CommonName != "Spork local authority" || !slices.Equal(c.Subject.Organization, []string{"Spork"}) {
		t.Errorf("subject = %v, want CN Spork local authority and O Spork", c.Subject)
	}
	if !c.PermittedDNSDomainsCritical {
		t.Errorf("PermittedDNSDomainsCritical = false, want true")
	}
	if !slices.Equal(c.PermittedDNSDomains, []string{"invalid"}) {
		t.Errorf("PermittedDNSDomains = %v, want [invalid]", c.PermittedDNSDomains)
	}
	var ranges []string
	for _, n := range c.PermittedIPRanges {
		ranges = append(ranges, n.String())
	}
	want := []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16", "127.0.0.0/8"}
	if !slices.Equal(ranges, want) {
		t.Errorf("PermittedIPRanges = %v, want %v", ranges, want)
	}
	var excluded []string
	for _, n := range c.ExcludedIPRanges {
		excluded = append(excluded, n.String())
	}
	if !slices.Equal(excluded, []string{"::/0"}) {
		t.Errorf("ExcludedIPRanges = %v, want [::/0]", excluded)
	}
	if !slices.Equal(c.PermittedEmailAddresses, []string{"invalid"}) {
		t.Errorf("PermittedEmailAddresses = %v, want [invalid]", c.PermittedEmailAddresses)
	}
	if len(c.ExcludedDNSDomains) != 0 || len(c.ExcludedEmailAddresses) != 0 || len(c.PermittedURIDomains) != 0 || len(c.ExcludedURIDomains) != 0 {
		t.Errorf("the authority has a URI or an excluded name constraint")
	}
}

func TestTheLeafNamesThePrivateAddressesOfTheMachine(t *testing.T) {
	a := testAuthority(t, t0)
	addrs := []netip.Addr{
		netip.MustParseAddr("192.168.1.20"),
		netip.MustParseAddr("10.0.0.5"),
		netip.MustParseAddr("203.0.113.7"),
		netip.MustParseAddr("::1"),
	}
	// The manager filters the addresses before it issues: the test does the
	// same here, so it checks the rule of the names, not of the filter.
	var private []netip.Addr
	for _, ad := range addrs {
		if Permitted(ad) {
			private = append(private, ad)
		}
	}
	private = append(private, netip.MustParseAddr("127.0.0.1"))
	slices.SortFunc(private, netip.Addr.Compare)

	cert := issueFor(t, a, private...)
	leaf := cert.Leaf

	var got []string
	for _, ip := range leaf.IPAddresses {
		got = append(got, ip.String())
	}
	want := []string{"10.0.0.5", "127.0.0.1", "192.168.1.20"}
	if !slices.Equal(got, want) {
		t.Errorf("IP SANs = %v, want %v", got, want)
	}
	if len(leaf.DNSNames) != 0 {
		t.Errorf("DNS names = %v, want none", leaf.DNSNames)
	}
	if !slices.Equal(leaf.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}) {
		t.Errorf("ExtKeyUsage = %v, want ServerAuth", leaf.ExtKeyUsage)
	}
	if leaf.IsCA {
		t.Errorf("the leaf is a CA")
	}
	if !leaf.NotAfter.Equal(t0.Add(leafLife)) {
		t.Errorf("NotAfter = %v, want %v (397 days)", leaf.NotAfter, t0.Add(leafLife))
	}
	if leaf.KeyUsage != x509.KeyUsageDigitalSignature {
		t.Errorf("KeyUsage = %v, want DigitalSignature", leaf.KeyUsage)
	}
	if pub, ok := leaf.PublicKey.(*ecdsa.PublicKey); !ok || pub.Curve != elliptic.P256() {
		t.Errorf("the leaf key is not ECDSA P-256")
	}

	roots := rootsOf(a)
	for _, ip := range []string{"10.0.0.5", "192.168.1.20", "127.0.0.1"} {
		if err := verifyFor(leaf, roots, ip); err != nil {
			t.Errorf("verify for %s: %v", ip, err)
		}
	}
	if err := verifyFor(leaf, roots, "203.0.113.7"); err == nil {
		t.Errorf("verify for an address the leaf does not name: want an error")
	}
}

func TestALeafForAPublicAddressDoesNotVerify(t *testing.T) {
	a := testAuthority(t, t0)
	leaf, _ := signRaw(t, a, func(c *x509.Certificate) {
		c.IPAddresses = []net.IP{net.ParseIP("203.0.113.7").To4()}
	})
	requireNameError(t, verifyFor(leaf, rootsOf(a), "203.0.113.7"))
}

func TestALeafForAHostNameDoesNotVerify(t *testing.T) {
	a := testAuthority(t, t0)
	leaf, _ := signRaw(t, a, func(c *x509.Certificate) {
		c.DNSNames = []string{"example.com"}
	})
	requireNameError(t, verifyFor(leaf, rootsOf(a), "example.com"))
}

func TestALeafForAnIPv6AddressDoesNotVerify(t *testing.T) {
	a := testAuthority(t, t0)
	for _, addr := range []string{"fd00::1", "2001:db8::1"} {
		t.Run(addr, func(t *testing.T) {
			leaf, _ := signRaw(t, a, func(c *x509.Certificate) {
				c.IPAddresses = []net.IP{net.ParseIP(addr)}
			})
			requireNameError(t, verifyFor(leaf, rootsOf(a), addr))
		})
	}
}

func TestALeafWithAnEmailAddressDoesNotVerify(t *testing.T) {
	a := testAuthority(t, t0)
	leaf, _ := signRaw(t, a, func(c *x509.Certificate) {
		c.EmailAddresses = []string{"someone@example.com"}
	})
	requireNameError(t, verifyWith(leaf, rootsOf(a), "", x509.ExtKeyUsageServerAuth))
}

func TestALeafForAnotherPurposeDoesNotVerify(t *testing.T) {
	a := testAuthority(t, t0)
	roots := rootsOf(a)
	for _, usage := range []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageCodeSigning} {
		t.Run(usage.String(), func(t *testing.T) {
			leaf, _ := signRaw(t, a, func(c *x509.Certificate) {
				c.ExtKeyUsage = []x509.ExtKeyUsage{usage}
				c.IPAddresses = []net.IP{net.ParseIP("192.168.1.20").To4()}
			})
			err := verifyWith(leaf, roots, "192.168.1.20", usage)
			var inv x509.CertificateInvalidError
			if !errors.As(err, &inv) || inv.Reason != x509.IncompatibleUsage {
				t.Errorf("verify for %v: err = %v, want an incompatible usage error", usage, err)
			}
		})
	}
}

func TestAServerLeafForAPrivateAddressVerifies(t *testing.T) {
	a := testAuthority(t, t0)
	leaf, _ := signRaw(t, a, func(c *x509.Certificate) {
		c.IPAddresses = []net.IP{net.ParseIP("192.168.1.20").To4(), net.ParseIP("127.0.0.1").To4()}
	})
	roots := rootsOf(a)
	for _, ip := range []string{"192.168.1.20", "127.0.0.1"} {
		if err := verifyFor(leaf, roots, ip); err != nil {
			t.Errorf("verify for %s: %v", ip, err)
		}
	}
}

func TestALeafOfAnotherAuthorityDoesNotVerify(t *testing.T) {
	ours := testAuthority(t, t0)
	other := testAuthority(t, t0)
	cert := issueFor(t, other, netip.MustParseAddr("192.168.1.20"))
	err := verifyFor(cert.Leaf, rootsOf(ours), "192.168.1.20")
	var unknown x509.UnknownAuthorityError
	if !errors.As(err, &unknown) {
		t.Errorf("verify against another authority: err = %v, want an unknown authority error", err)
	}
}

func TestFingerprintFormat(t *testing.T) {
	// The SHA-256 of "abc", from FIPS 180-4, in the form of the browsers.
	const abc = "BA:78:16:BF:8F:01:CF:EA:41:41:40:DE:5D:AE:22:23:B0:03:61:A3:96:17:7A:9C:B4:10:FF:61:F2:00:15:AD"
	if got := Fingerprint([]byte("abc")); got != abc {
		t.Errorf("Fingerprint(abc) = %s, want %s", got, abc)
	}

	a := testAuthority(t, t0)
	sum := sha256.Sum256(a.der)
	upper := strings.ToUpper(hex.EncodeToString(sum[:]))
	var pairs []string
	for i := 0; i < len(upper); i += 2 {
		pairs = append(pairs, upper[i:i+2])
	}
	want := strings.Join(pairs, ":")
	got := Fingerprint(a.der)
	if got != want {
		t.Errorf("Fingerprint of the certificate = %s, want %s", got, want)
	}
	if len(got) != 95 {
		t.Errorf("len = %d, want 95", len(got))
	}
}

func TestSerialNumbersArePositiveAndRandom(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		n, err := serial(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		if n.Sign() <= 0 {
			t.Fatalf("serial %v is not positive", n)
		}
		if n.BitLen() < 64 {
			// 128 random bits make this a one in 2^64 case.
			t.Errorf("serial %v has fewer than 64 bits", n)
		}
		if seen[n.String()] {
			t.Errorf("serial %v repeats", n)
		}
		seen[n.String()] = true
	}
}

func TestRedactionNamesTheRunFolderOnly(t *testing.T) {
	files := Files{CA: filepath.Join(t.TempDir(), "run", "ca.pem")}
	m := newManager(Options{Files: files})
	err := errors.New("write " + files.CA + ": denied")
	got := m.redact(err)
	if strings.Contains(got, filepath.Dir(files.CA)) || !strings.Contains(got, "<run>") {
		t.Errorf("redact = %q, want the run folder replaced", got)
	}
}
