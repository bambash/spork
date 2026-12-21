package fetch

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/crypto/blake2b"
)

// testSigner signs the way the minisign tool does. The package only checks
// signatures, so the tests bring their own signer to make signatures that
// are wrong in one chosen way.
type testSigner struct {
	private ed25519.PrivateKey
	keyID   uint64
}

func newTestSigner(t *testing.T) testSigner {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("make a key: %v", err)
	}
	var id [8]byte
	_, _ = rand.Read(id[:])
	return testSigner{private: private, keyID: binary.LittleEndian.Uint64(id[:])}
}

// newFixedTestSigner makes a signer from fixed bytes. A test that depends on
// the base64 text of the key ID or of a signature uses it, so that the text
// is the same on every run.
func newFixedTestSigner(seed byte, keyID uint64) testSigner {
	private := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
	return testSigner{private: private, keyID: keyID}
}

// rawKey returns the bytes of the public key: the algorithm, the key ID and
// the Ed25519 key.
func (s testSigner) rawKey() []byte {
	raw := binary.LittleEndian.AppendUint64([]byte("Ed"), s.keyID)
	return append(raw, s.private.Public().(ed25519.PublicKey)...)
}

// publicKey returns the public key as a caller pins it.
func (s testSigner) publicKey() string {
	return base64.StdEncoding.EncodeToString(s.rawKey())
}

// signatureParts are the parts of a signature file.
type signatureParts struct {
	algorithm string
	keyID     uint64
	signature []byte
	untrusted string
	trusted   string
	global    []byte
}

// prehashed signs the BLAKE2b-512 hash of message, as the minisign tool
// does today.
func (s testSigner) prehashed(message []byte, trustedComment string) signatureParts {
	digest := blake2b.Sum512(message)
	return s.partsOf("ED", digest[:], trustedComment)
}

// legacy signs the message itself, as the minisign tool did before.
func (s testSigner) legacy(message []byte, trustedComment string) signatureParts {
	return s.partsOf("Ed", message, trustedComment)
}

func (s testSigner) partsOf(algorithm string, signed []byte, trustedComment string) signatureParts {
	signature := ed25519.Sign(s.private, signed)
	return signatureParts{
		algorithm: algorithm,
		keyID:     s.keyID,
		signature: signature,
		untrusted: "signature from a test key",
		trusted:   trustedComment,
		global:    ed25519.Sign(s.private, slicesConcat(signature, []byte(trustedComment))),
	}
}

func slicesConcat(a, b []byte) []byte {
	return append(bytes.Clone(a), b...)
}

// signatureLine returns the base64 text of the second line.
func (p signatureParts) signatureLine() string {
	raw := binary.LittleEndian.AppendUint64([]byte(p.algorithm), p.keyID)
	return base64.StdEncoding.EncodeToString(append(raw, p.signature...))
}

// lines returns the four lines of the signature file, without line ends.
func (p signatureParts) lines() []string {
	return []string{
		untrustedCommentPrefix + p.untrusted,
		p.signatureLine(),
		trustedCommentPrefix + p.trusted,
		base64.StdEncoding.EncodeToString(p.global),
	}
}

// text returns the signature file.
func (p signatureParts) text() []byte {
	return []byte(strings.Join(p.lines(), "\n") + "\n")
}

// with returns the signature file of a changed copy of p.
func (p signatureParts) with(change func(p *signatureParts)) []byte {
	p.signature = bytes.Clone(p.signature)
	p.global = bytes.Clone(p.global)
	change(&p)
	return p.text()
}

// mustRefuseSignature fails the test unless VerifyMinisign refuses the
// signature with ErrBadSignature and returns no comment.
func mustRefuseSignature(t *testing.T, key string, message, signature []byte) {
	t.Helper()
	comment, err := VerifyMinisign(key, message, signature)
	if !errors.Is(err, ErrBadSignature) {
		t.Errorf("VerifyMinisign returned %v, want ErrBadSignature", err)
	}
	if comment != "" {
		t.Errorf("VerifyMinisign returned the comment %q of a signature that it refused", comment)
	}
}

func TestVerifyMinisign(t *testing.T) {
	message := []byte("pear-engine 1.4.0 manifest\n")
	const comment = "timestamp:1900000000\tfile:manifest.json"
	signer := newTestSigner(t)
	key := signer.publicKey()
	parts := signer.prehashed(message, comment)
	signature := parts.text()

	good := []struct {
		name      string
		key       string
		message   []byte
		signature []byte
		comment   string
	}{
		{"the key as one line", key, message, signature, comment},
		{"the key file with its comment line", "untrusted comment: minisign public key 0123456789ABCDEF\n" + key + "\n", message, signature, comment},
		{"the key file with Windows line ends", "untrusted comment: minisign public key\r\n" + key + "\r\n", message, signature, comment},
		{"the key with space around it", "  " + key + " \r\n", message, signature, comment},
		{"a signature file with Windows line ends", key, message, bytes.ReplaceAll(signature, []byte("\n"), []byte("\r\n")), comment},
		{"a signature file without the last line end", key, message, bytes.TrimSuffix(signature, []byte("\n")), comment},
		{"an empty message", key, nil, signer.prehashed(nil, comment).text(), comment},
		{"an empty trusted comment", key, message, signer.prehashed(message, "").text(), ""},
		{"a trusted comment with space at its end", key, message, signer.prehashed(message, "file:manifest.json  ").text(), "file:manifest.json  "},
		{"a trusted comment with text that is not ASCII", key, message, signer.prehashed(message, "größe 12 MB 梨").text(), "größe 12 MB 梨"},
		{"another untrusted comment", key, message, parts.with(func(p *signatureParts) { p.untrusted = "anyone can change this line" }), comment},
		{"an empty untrusted comment", key, message, parts.with(func(p *signatureParts) { p.untrusted = "" }), comment},
	}
	for _, tt := range good {
		t.Run(tt.name, func(t *testing.T) {
			got, err := VerifyMinisign(tt.key, tt.message, tt.signature)
			if err != nil {
				t.Fatalf("VerifyMinisign: %v", err)
			}
			if got != tt.comment {
				t.Errorf("trusted comment = %q, want %q", got, tt.comment)
			}
		})
	}

	other := newTestSigner(t)
	bad := []struct {
		name      string
		message   []byte
		signature []byte
	}{
		{"a signature made with another key", message, other.prehashed(message, comment).text()},
		{"the ID of another key on a good signature", message, parts.with(func(p *signatureParts) { p.keyID = other.keyID })},
		{"the ID of the pinned key on the signature of another key", message,
			other.prehashed(message, comment).with(func(p *signatureParts) { p.keyID = signer.keyID })},
		{"one byte of the message changed", []byte("pear-engine 1.4.1 manifest\n"), signature},
		{"one byte added to the message", append(bytes.Clone(message), '\n'), signature},
		{"an empty message in place of the message", nil, signature},
		{"the hash of the message in place of the message", hashOf(message), signature},
		{"the trusted comment changed", message, parts.with(func(p *signatureParts) { p.trusted = "timestamp:1900000000\tfile:another.json" })},
		{"the trusted comment removed", message, parts.with(func(p *signatureParts) { p.trusted = "" })},
		{"a space added to the trusted comment", message, parts.with(func(p *signatureParts) { p.trusted += " " })},
		{"the trusted comment of another signature of the key", message, parts.with(func(p *signatureParts) {
			older := signer.prehashed([]byte("pear-engine 1.3.0 manifest\n"), "file:older.json")
			p.trusted, p.global = older.trusted, older.global
		})},
		// The signature is a real one of the message, and the tool of
		// today still accepts it. The refusal is the choice of this
		// package.
		{"a legacy signature without the hash", message, signer.legacy(message, comment).text()},
		{"a legacy signature of the hash", hashOf(message), signer.legacy(hashOf(message), comment).text()},
		{"a prehashed signature marked as legacy", message, parts.with(func(p *signatureParts) { p.algorithm = "Ed" })},
		{"a legacy signature marked as prehashed", message, signer.legacy(message, comment).with(func(p *signatureParts) { p.algorithm = "ED" })},
		{"the algorithm in lower case", message, parts.with(func(p *signatureParts) { p.algorithm = "ed" })},
		{"an unknown algorithm", message, parts.with(func(p *signatureParts) { p.algorithm = "ZZ" })},
		{"a signature of another algorithm and length", message, parts.with(func(p *signatureParts) {
			p.algorithm, p.signature = "SL", make([]byte, 7856)
		})},
		{"a signature that is one byte short", message, parts.with(func(p *signatureParts) { p.signature = p.signature[:63] })},
		{"a signature that is one byte long", message, parts.with(func(p *signatureParts) { p.signature = append(p.signature, 0) })},
		{"a signature line with the header only", message, parts.with(func(p *signatureParts) { p.signature = nil })},
		{"a second signature that is one byte short", message, parts.with(func(p *signatureParts) { p.global = p.global[:63] })},
		{"a second signature that is one byte long", message, parts.with(func(p *signatureParts) { p.global = append(p.global, 0) })},
		{"an empty second signature", message, parts.with(func(p *signatureParts) { p.global = nil })},
		{"the first signature in place of the second", message, parts.with(func(p *signatureParts) { p.global = p.signature })},
		{"nothing", message, nil},
		{"text that is no signature", message, []byte("pear-engine 1.4.0 manifest\n")},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			mustRefuseSignature(t, key, tt.message, tt.signature)
		})
	}

	// The error for a signature of another key names both keys, so that a
	// reader can tell a publisher with a new key from a changed file.
	_, err := VerifyMinisign(key, message, other.prehashed(message, comment).text())
	for _, id := range []uint64{signer.keyID, other.keyID} {
		if want := fmt.Sprintf("%016X", id); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("the error %q does not name the key %s", err, want)
		}
	}
}

func hashOf(message []byte) []byte {
	digest := blake2b.Sum512(message)
	return digest[:]
}

// One changed bit anywhere in what is signed, or in a signature, or in the
// key, must end the proof.
func TestVerifyMinisignRefusesOneChangedBit(t *testing.T) {
	message := []byte("pear-engine 1.4.0 manifest\n")
	const comment = "timestamp:1900000000\tfile:manifest.json"
	signer := newTestSigner(t)
	key := signer.publicKey()
	parts := signer.prehashed(message, comment)
	if _, err := VerifyMinisign(key, message, parts.text()); err != nil {
		t.Fatalf("the unchanged signature: %v", err)
	}

	for i := range message {
		for bit := range 8 {
			changed := bytes.Clone(message)
			changed[i] ^= 1 << bit
			if _, err := VerifyMinisign(key, changed, parts.text()); !errors.Is(err, ErrBadSignature) {
				t.Fatalf("bit %d of byte %d of the message: VerifyMinisign returned %v", bit, i, err)
			}
		}
	}
	for i := range parts.signature {
		for bit := range 8 {
			changed := parts.with(func(p *signatureParts) { p.signature[i] ^= 1 << bit })
			if _, err := VerifyMinisign(key, message, changed); !errors.Is(err, ErrBadSignature) {
				t.Fatalf("bit %d of byte %d of the signature: VerifyMinisign returned %v", bit, i, err)
			}
		}
	}
	for i := range parts.global {
		for bit := range 8 {
			changed := parts.with(func(p *signatureParts) { p.global[i] ^= 1 << bit })
			if _, err := VerifyMinisign(key, message, changed); !errors.Is(err, ErrBadSignature) {
				t.Fatalf("bit %d of byte %d of the second signature: VerifyMinisign returned %v", bit, i, err)
			}
		}
	}
	for i := range len(comment) {
		for bit := range 8 {
			raw := []byte(comment)
			raw[i] ^= 1 << bit
			if raw[i] == '\n' || raw[i] == '\r' {
				// A line end in the comment makes another file, which
				// the cases for the form of the file cover.
				continue
			}
			changed := parts.with(func(p *signatureParts) { p.trusted = string(raw) })
			if _, err := VerifyMinisign(key, message, changed); !errors.Is(err, ErrBadSignature) {
				t.Fatalf("bit %d of byte %d of the trusted comment: VerifyMinisign returned %v", bit, i, err)
			}
		}
	}
	for bit := range 64 {
		changed := parts.with(func(p *signatureParts) { p.keyID ^= 1 << bit })
		if _, err := VerifyMinisign(key, message, changed); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("bit %d of the key ID in the signature: VerifyMinisign returned %v", bit, err)
		}
	}

	// A changed bit in the algorithm of the pinned key makes a key that
	// cannot be used. Every other changed bit makes another key.
	rawKey := signer.rawKey()
	for i := range rawKey {
		for bit := range 8 {
			changed := bytes.Clone(rawKey)
			changed[i] ^= 1 << bit
			got, err := VerifyMinisign(base64.StdEncoding.EncodeToString(changed), message, parts.text())
			if err == nil || got != "" {
				t.Fatalf("bit %d of byte %d of the key: VerifyMinisign returned %q, %v", bit, i, got, err)
			}
			if inChain := errors.Is(err, ErrBadSignature); inChain != (i >= 2) {
				t.Fatalf("bit %d of byte %d of the key: ErrBadSignature in the chain is %v: %v", bit, i, inChain, err)
			}
		}
	}
}

// A signature file has one form. A file in another form is refused, even
// when its signatures are those of a good file.
func TestVerifyMinisignRefusesAFileInAnotherForm(t *testing.T) {
	message := []byte("pear-engine 1.4.0 manifest\n")
	// The bytes 1 to 3 of the key ID, FB FF BF, are the base64 digits "+/+/"
	// of the signature line. So the URL form of the line always differs from
	// the standard form. A random line holds no "+" and no "/" about one time
	// in 20, and then its URL form is the good line.
	signer := newFixedTestSigner(7, 0xBFFFFB00)
	key := signer.publicKey()
	parts := signer.prehashed(message, "file:manifest.json")
	lines := parts.lines()
	join := func(lines ...string) []byte { return []byte(strings.Join(lines, "\n") + "\n") }
	if _, err := VerifyMinisign(key, message, join(lines...)); err != nil {
		t.Fatalf("the unchanged signature: %v", err)
	}
	noPadding := func(line string) string { return strings.TrimRight(line, "=") }
	// The last digit of a base64 text with padding holds bits that are no
	// part of the bytes. A decoder that is not strict passes over them.
	looseBits := func(line string) string {
		end := strings.IndexByte(line, '=')
		if end < 0 {
			t.Fatalf("the line %q has no padding", line)
		}
		const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
		digit := strings.IndexByte(alphabet, line[end-1])
		return line[:end-1] + string(alphabet[digit|1]) + line[end:]
	}
	if looseBits(lines[1]) == lines[1] || looseBits(lines[3]) == lines[3] {
		t.Fatal("the helper for loose bits changed nothing")
	}
	urlForm := func(line string) string { return strings.NewReplacer("+", "-", "/", "_").Replace(line) }
	if !strings.ContainsAny(urlForm(lines[1]), "-_") {
		t.Fatalf("the signature line %q has no digit that differs in the URL form", lines[1])
	}

	tests := []struct {
		name      string
		signature []byte
	}{
		{"no untrusted comment line", join(lines[1], lines[2], lines[3])},
		{"no signature line", join(lines[0], lines[2], lines[3])},
		{"no trusted comment line", join(lines[0], lines[1], lines[3])},
		{"no second signature line", join(lines[0], lines[1], lines[2])},
		{"the first line only", join(lines[0])},
		{"two lines", join(lines[0], lines[1])},
		{"an empty second signature line", join(lines[0], lines[1], lines[2], "")},
		{"an empty line at the start", join("", lines[0], lines[1], lines[2], lines[3])},
		{"an empty line after the first line", join(lines[0], "", lines[1], lines[2], lines[3])},
		{"an empty line at the end", join(lines[0], lines[1], lines[2], lines[3], "")},
		{"a fifth line", join(lines[0], lines[1], lines[2], lines[3], "trusted comment: another one")},
		{"a second signature file after the first", slicesConcat(join(lines...), join(lines...))},
		{"a space after the last line", []byte(strings.Join(lines, "\n") + "\n ")},
		{"a carriage return alone at the end", []byte(strings.Join(lines, "\n") + "\r")},
		{"two carriage returns before the last line feed", []byte(strings.Join(lines, "\n") + "\r\r\n")},
		{"carriage returns alone as line ends", []byte(strings.Join(lines, "\r") + "\r")},
		{"a byte order mark at the start", slicesConcat([]byte("\ufeff"), join(lines...))},
		{"a zero byte at the end", slicesConcat(join(lines...), []byte{0})},

		{"the first line without its prefix", join("signature from a test key", lines[1], lines[2], lines[3])},
		{"the first line without the space of its prefix", join("untrusted comment:x", lines[1], lines[2], lines[3])},
		{"the first line with a prefix in capitals", join("Untrusted comment: x", lines[1], lines[2], lines[3])},
		{"the third line without its prefix", join(lines[0], lines[1], "file:manifest.json", lines[3])},
		{"the third line without the space of its prefix", join(lines[0], lines[1], "trusted comment:file:manifest.json", lines[3])},
		{"the third line with the prefix of the first", join(lines[0], lines[1], "untrusted comment: file:manifest.json", lines[3])},
		{"a space before the prefix of the third line", join(lines[0], lines[1], " "+lines[2], lines[3])},

		{"a signature line without padding", join(lines[0], noPadding(lines[1]), lines[2], lines[3])},
		{"a second signature line without padding", join(lines[0], lines[1], lines[2], noPadding(lines[3]))},
		{"a signature line with loose bits", join(lines[0], looseBits(lines[1]), lines[2], lines[3])},
		{"a second signature line with loose bits", join(lines[0], lines[1], lines[2], looseBits(lines[3]))},
		{"a signature line in the URL form of base64", join(lines[0], urlForm(lines[1]), lines[2], lines[3])},
		{"a space at the end of the signature line", join(lines[0], lines[1]+" ", lines[2], lines[3])},
		{"a space at the start of the signature line", join(lines[0], " "+lines[1], lines[2], lines[3])},
		{"a space at the end of the second signature line", join(lines[0], lines[1], lines[2], lines[3]+" ")},
		{"a carriage return inside the signature line", join(lines[0], lines[1][:40]+"\r"+lines[1][40:], lines[2], lines[3])},
		{"a carriage return inside the second signature line", join(lines[0], lines[1], lines[2], lines[3][:40]+"\r"+lines[3][40:])},
		{"a line feed inside the signature line", join(lines[0], lines[1][:40], lines[1][40:], lines[2], lines[3])},
		{"a line feed inside the second signature line", join(lines[0], lines[1], lines[2], lines[3][:40], lines[3][40:])},
		{"a signature line that is not base64", join(lines[0], "!!"+lines[1][2:], lines[2], lines[3])},
		{"a second signature line that is not base64", join(lines[0], lines[1], lines[2], "!!"+lines[3][2:])},
		{"the two signature lines in the other order", join(lines[0], lines[3], lines[2], lines[1])},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mustRefuseSignature(t, key, message, tt.signature)
		})
	}
}

// A key that cannot be used is the mistake of the caller, not a bad
// signature.
func TestVerifyMinisignRefusesAKeyThatCannotBeUsed(t *testing.T) {
	message := []byte("pear-engine 1.4.0 manifest\n")
	signer := newTestSigner(t)
	key := signer.publicKey()
	signature := signer.prehashed(message, "file:manifest.json").text()
	withAlgorithm := func(algorithm string) string {
		raw := signer.rawKey()
		copy(raw, algorithm)
		return base64.StdEncoding.EncodeToString(raw)
	}
	encode := base64.StdEncoding.EncodeToString

	tests := []struct {
		name string
		key  string
	}{
		{"no key", ""},
		{"a key that is not base64", "this is not a key!"},
		{"a key that is one byte short", encode(signer.rawKey()[:41])},
		{"a key that is one byte long", encode(append(signer.rawKey(), 0))},
		{"the Ed25519 key without the header", encode(signer.rawKey()[10:])},
		{"a key with the algorithm of a prehashed signature", withAlgorithm("ED")},
		{"a key of another algorithm", withAlgorithm("SL")},
		{"a key of an unknown algorithm", withAlgorithm("ZZ")},
		{"a key in the URL form of base64", base64.URLEncoding.EncodeToString(slicesConcat(signer.rawKey()[:39], []byte{0xfb, 0xff, 0xfe}))},
		{"a key with a line end inside", key[:20] + "\n" + key[20:]},
		{"a key with a space inside", key[:20] + " " + key[20:]},
		{"a key twice", key + key},
		{"two key lines", key + "\n" + key},
		{"a comment line without a key line", "untrusted comment: minisign public key"},
		{"a comment line and an empty line", "untrusted comment: minisign public key\n\n"},
		{"a key line before the comment line", key + "\nuntrusted comment: minisign public key\n"},
		{"a signature file in place of the key", string(signature)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			comment, err := VerifyMinisign(tt.key, message, signature)
			if err == nil || errors.Is(err, ErrBadSignature) {
				t.Errorf("VerifyMinisign returned %v, want an error that is not ErrBadSignature", err)
			}
			if comment != "" {
				t.Errorf("VerifyMinisign returned the comment %q with an error", comment)
			}
		})
	}
}

// megabyte returns the message of the vector of that name.
func megabyte() []byte {
	message := make([]byte, 1<<20)
	for i := range message {
		message[i] = byte(i % 251)
	}
	return message
}

// minisignVector is a signature that another program made.
type minisignVector struct {
	file    string // in testdata/minisign
	message []byte
	comment string
}

// minisignVectors returns the signatures in testdata/minisign and their
// key. Another implementation of minisign made them, with a key that was
// made for the purpose and was not kept. So these tests do not depend on
// the signer of this file.
func minisignVectors(t testing.TB) (key string, vectors []minisignVector) {
	t.Helper()
	manifest := []byte("pear-engine 1.4.2\n")
	return readVector(t, "throwaway.pub"), []minisignVector{
		{"empty-message.minisig", nil, "timestamp:1766102400\tfile:empty.bin"},
		{"one-byte.minisig", []byte("a"), "timestamp:1766102400\tfile:one-byte.bin"},
		{"megabyte.minisig", megabyte(), "timestamp:1766102400\tfile:megabyte.bin"},
		{"comment-with-text.minisig", manifest, "pear-engine 1.4.2 for Windows on Arm  größe: 12 MB ✓ 梨"},
		{"comment-empty.minisig", manifest, ""},
	}
}

func readVector(t testing.TB, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "minisign", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestVerifyMinisignWithSignaturesOfAnotherProgram(t *testing.T) {
	key, vectors := minisignVectors(t)
	for _, v := range vectors {
		t.Run(v.file, func(t *testing.T) {
			signature := readVector(t, v.file)
			forms := map[string]string{
				"as it is":                  signature,
				"with Windows line ends":    strings.ReplaceAll(signature, "\n", "\r\n"),
				"without the last line end": strings.TrimSuffix(signature, "\n"),
			}
			for name, form := range forms {
				got, err := VerifyMinisign(key, v.message, []byte(form))
				if err != nil {
					t.Errorf("%s: VerifyMinisign: %v", name, err)
				}
				if got != v.comment {
					t.Errorf("%s: trusted comment = %q, want %q", name, got, v.comment)
				}
			}
			mustRefuseSignature(t, key, append(bytes.Clone(v.message), 0), []byte(signature))
			// The untrusted comment holds the same words, so the line end
			// is part of what is replaced.
			mustRefuseSignature(t, key, v.message, []byte(strings.Replace(signature, "\n"+trustedCommentPrefix, "\n"+trustedCommentPrefix+"x", 1)))
			for _, w := range vectors {
				if !bytes.Equal(w.message, v.message) {
					mustRefuseSignature(t, key, w.message, []byte(signature))
				}
			}
		})
	}
}

// The key and the two signatures come from the test data of a minisign
// module for Go. Its notes say that the reference tool, written in C, made
// them. So this test does not depend on the code that it checks.
func TestVerifyMinisignWithSignaturesOfTheReferenceTool(t *testing.T) {
	const key = "RWRQhGcHOBlzw4CoKyugkk4ioDfoxlXxC9LBx+VNhJ3w9w+cAxgvPsuo"
	const comment = "timestamp:1614549543\tfile:message.txt"
	message := []byte("Hello World!\n")
	prehashed := []byte("untrusted comment: signature from minisign secret key\n" +
		"RURQhGcHOBlzw4q035KIzBRdnJgkuOWjaxWgPp7rti/qpNXSf8ojSpa4BolLJ7aRQeOUK5Rswa5sR39YHQSAjXhsYNlHpdVSgwA=\n" +
		"trusted comment: timestamp:1614549543\tfile:message.txt\n" +
		"I+D/xVgPxp5x2ARh34Cq7qV1Hc8HmmaVhgkRGxN6uP1yQuEzsrMKnnelV3U9+LTOjzzQGopqYJU1lqE1+eHoDA==\n")
	legacy := []byte("untrusted comment: signature from minisign secret key\n" +
		"RWRQhGcHOBlzw321qoSS2cn5jm3cTt51JnBjG9sasg9/14QfMpk5lPEqLR0wfo3QoIQearzmV2z5quOBpQuCWmvzMisyiPI1vQE=\n" +
		"trusted comment: timestamp:1614549543\tfile:message.txt\n" +
		"vTFxY3urCGHQBFE1xlLmB2I2H8TnYrlEV7zarUxusis51fZtMApQ117K+mqkuSQvaF638ITqP1aFS/Or3GnODA==\n")

	got, err := VerifyMinisign(key, message, prehashed)
	if err != nil {
		t.Errorf("the prehashed signature: %v", err)
	}
	if got != comment {
		t.Errorf("trusted comment = %q, want %q", got, comment)
	}
	mustRefuseSignature(t, key, []byte("Hello World?\n"), prehashed)
	mustRefuseSignature(t, key, message, bytes.Replace(prehashed, []byte("file:message.txt"), []byte("file:massage.txt"), 1))
	mustRefuseSignature(t, key, message, legacy)
}

// The parser must refuse every text but a signature file of the one form,
// and it must never give out a comment that is not the signed one.
func FuzzVerifyMinisign(f *testing.F) {
	key, vectors := minisignVectors(f)
	type signed struct{ signature, comment, second string }
	// The lines that count, for each message that has a signature.
	known := make(map[string][]signed)
	for _, v := range vectors {
		if len(v.message) > 1000 {
			// A megabyte in each input makes the search slow.
			continue
		}
		text := readVector(f, v.file)
		lines := strings.Split(text, "\n")
		known[string(v.message)] = append(known[string(v.message)], signed{lines[1], v.comment, lines[3]})
		f.Add([]byte(text), v.message)
		f.Add([]byte(strings.ReplaceAll(text, "\n", "\r\n")), v.message)
		f.Add([]byte(strings.Join(lines[1:], "\n")), v.message)
		f.Add([]byte(text+text), v.message)
	}
	f.Add([]byte(nil), []byte(nil))
	f.Add([]byte("untrusted comment: \n\ntrusted comment: \n\n"), []byte("a"))

	f.Fuzz(func(t *testing.T, signature, message []byte) {
		comment, err := VerifyMinisign(key, message, signature)
		if err != nil {
			if comment != "" {
				t.Fatalf("VerifyMinisign returned the comment %q with the error %v", comment, err)
			}
			return
		}
		// An accepted file holds the lines of a real signature of this
		// message. Only the untrusted comment and the line ends are free.
		lines := strings.Split(strings.ReplaceAll(string(signature), "\r\n", "\n"), "\n")
		for _, s := range known[string(message)] {
			if len(lines) >= 4 && lines[1] == s.signature && lines[2] == trustedCommentPrefix+s.comment && lines[3] == s.second && comment == s.comment {
				return
			}
		}
		t.Fatalf("VerifyMinisign accepted a file that no signer made, with the comment %q:\n%q", comment, signature)
	})
}

func TestParseSHA256Sums(t *testing.T) {
	a := strings.Repeat("a1", 32)
	b := strings.Repeat("b2", 32)
	good := []struct {
		name string
		text string
		want map[string]string
	}{
		{"nothing", "", map[string]string{}},
		{"a text marker", a + "  pear-engine.zip\n", map[string]string{"pear-engine.zip": a}},
		{"a binary marker", a + " *pear-engine.zip\n", map[string]string{"pear-engine.zip": a}},
		{"two files", a + "  pear-engine.zip\n" + b + " *pear-engine.tar\n",
			map[string]string{"pear-engine.zip": a, "pear-engine.tar": b}},
		{"no line end after the last line", a + "  pear-engine.zip", map[string]string{"pear-engine.zip": a}},
		{"Windows line ends", a + "  pear-engine.zip\r\n" + b + " *pear.gguf\r\n",
			map[string]string{"pear-engine.zip": a, "pear.gguf": b}},
		{"empty lines", "\n" + a + "  pear-engine.zip\n\n  \n", map[string]string{"pear-engine.zip": a}},
		{"a byte order mark", "\ufeff" + a + "  pear-engine.zip\n", map[string]string{"pear-engine.zip": a}},
		{"capital letters in the sum", strings.ToUpper(a) + "  pear-engine.zip\n", map[string]string{"pear-engine.zip": a}},
		{"a name with spaces", a + "  pear engine  final.zip\n", map[string]string{"pear engine  final.zip": a}},
		{"a name that starts with a space", a + "   pear.zip\n", map[string]string{" pear.zip": a}},
		{"a name that starts with a star", a + " **pear.zip\n", map[string]string{"*pear.zip": a}},
		{"a name with a folder", a + "  windows-arm64/pear-engine.zip\n", map[string]string{"windows-arm64/pear-engine.zip": a}},
		{"the same line twice", a + "  pear.zip\n" + a + " *pear.zip\n", map[string]string{"pear.zip": a}},
		{"an escaped backslash", `\` + a + `  pear\\engine.zip` + "\n", map[string]string{`pear\engine.zip`: a}},
		{"an escaped line feed", `\` + a + `  pear\nengine.zip` + "\n", map[string]string{"pear\nengine.zip": a}},
		{"an escaped carriage return", `\` + a + `  pear\rengine.zip` + "\n", map[string]string{"pear\rengine.zip": a}},
		{"a backslash in a line that is not escaped", a + `  pear\nengine.zip` + "\n", map[string]string{`pear\nengine.zip`: a}},
	}
	for _, tt := range good {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseSHA256Sums(tt.text)
			if err != nil {
				t.Fatalf("ParseSHA256Sums: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseSHA256Sums = %q, want %q", got, tt.want)
			}
		})
	}

	bad := []struct {
		name     string
		text     string
		wantLine string
	}{
		{"a sum that is too short", a[:63] + "  pear.zip\n", "line 1"},
		{"a sum that is too long", a + "a  pear.zip\n", "line 1"},
		{"a sum that is not hexadecimal", strings.Repeat("g", 64) + "  pear.zip\n", "line 1"},
		{"one space and no marker", a + " pear.zip\n", "line 1"},
		{"a tab in place of the space", a + "\t pear.zip\n", "line 1"},
		{"no name", a + "  \n", "line 1"},
		{"only a sum", a + "\n", "line 1"},
		{"the form of another tool", "SHA256 (pear.zip) = " + a + "\n", "line 1"},
		{"a comment", a + "  pear.zip\n# made by a build\n", "line 2"},
		{"a line of another list", a + "  pear.zip\n\n" + strings.Repeat("c3", 20) + "  pear.zip\n", "line 3"},
		{"an escape that does not exist", `\` + a + `  pear\tengine.zip` + "\n", "line 1"},
		{"a backslash at the end of an escaped name", `\` + a + `  pear.zip\` + "\n", "line 1"},
		{"two sums for one file", a + "  pear.zip\n" + b + "  pear.zip\n", "line 2"},
		{"a byte order mark in the middle", a + "  pear.zip\n\ufeff" + b + "  other.zip\n", "line 2"},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseSHA256Sums(tt.text)
			if err == nil {
				t.Fatalf("ParseSHA256Sums = %q, want an error", got)
			}
			if got != nil {
				t.Errorf("ParseSHA256Sums returned %q with its error, want nothing", got)
			}
			if !strings.Contains(err.Error(), tt.wantLine) {
				t.Errorf("the error %q does not name %s", err, tt.wantLine)
			}
		})
	}
}

// formatSums writes sums in the form of sha256sum, with the escapes that
// the tool uses.
func formatSums(sums map[string]string) string {
	var b strings.Builder
	for name, sum := range sums {
		escaped := strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\r", `\r`).Replace(name)
		if escaped != name {
			b.WriteByte('\\')
		}
		b.WriteString(sum + "  " + escaped + "\n")
	}
	return b.String()
}

func FuzzParseSHA256Sums(f *testing.F) {
	a := strings.Repeat("a1", 32)
	f.Add("")
	f.Add(a + "  pear-engine.zip\n")
	f.Add(a + " *pear-engine.zip\r\n\r\n")
	f.Add(`\` + a + `  pear\\engine\n.zip` + "\n")
	f.Add("\ufeff" + strings.ToUpper(a) + "  pear.zip")
	f.Add(a + "  one\n" + a + "  one\n" + strings.Repeat("0", 64) + " *two")
	f.Add("SHA256 (pear.zip) = " + a)
	f.Add(`\` + a + `  \`)
	f.Fuzz(func(t *testing.T, text string) {
		sums, err := ParseSHA256Sums(text)
		if err != nil {
			if sums != nil {
				t.Fatalf("a result came with the error %v", err)
			}
			return
		}
		for name, sum := range sums {
			if name == "" {
				t.Fatalf("an empty file name in %q", sums)
			}
			if !isSHA256Hex(sum) {
				t.Fatalf("the sum %q of %q is not 64 lower-case hexadecimal digits", sum, name)
			}
		}
		// What the parser understood, written again, reads the same.
		again, err := ParseSHA256Sums(formatSums(sums))
		if err != nil {
			t.Fatalf("the result %q cannot be read again: %v", sums, err)
		}
		if !reflect.DeepEqual(again, sums) {
			t.Fatalf("read again: %q, want %q", again, sums)
		}
	})
}

func TestHashFile(t *testing.T) {
	dir := t.TempDir()

	t.Run("a file", func(t *testing.T) {
		data := testData(700_000, 40)
		path := filepath.Join(dir, "pear.gguf")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := HashFile(context.Background(), path)
		if err != nil {
			t.Fatalf("HashFile: %v", err)
		}
		if got != sumOf(data) {
			t.Errorf("HashFile = %s, want %s", got, sumOf(data))
		}
	})

	t.Run("an empty file", func(t *testing.T) {
		path := filepath.Join(dir, "empty")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := HashFile(context.Background(), path)
		if err != nil {
			t.Fatalf("HashFile: %v", err)
		}
		if want := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"; got != want {
			t.Errorf("HashFile = %s, want %s", got, want)
		}
	})

	t.Run("no file", func(t *testing.T) {
		if _, err := HashFile(context.Background(), filepath.Join(dir, "missing")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("HashFile returned %v, want an error for a missing file", err)
		}
	})

	t.Run("a context that ended", func(t *testing.T) {
		path := filepath.Join(dir, "pear.bin")
		if err := os.WriteFile(path, testData(10_000, 41), 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := HashFile(ctx, path); !errors.Is(err, context.Canceled) {
			t.Errorf("HashFile returned %v, want context.Canceled", err)
		}
	})
}

// The manifest, its signature and the key are those of the Basalt release
// v0.8.0, as its publisher serves them under
// https://github.com/jesdga95/basalt/releases/download/v0.8.0/. No code of
// Spork made them.
func TestVerifyMinisignWithAPublishedRelease(t *testing.T) {
	read := func(name string) []byte {
		raw, err := os.ReadFile(filepath.Join("testdata", "published", name))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	key := string(read("basalt.pub"))
	manifest := read("basalt-v0.8.0-release.json")
	signature := read("basalt-v0.8.0-release.json.minisig")

	comment, err := VerifyMinisign(key, manifest, signature)
	if err != nil {
		t.Fatalf("VerifyMinisign: %v", err)
	}
	if comment != "basalt v0.8.0" {
		t.Errorf("trusted comment = %q, want %q", comment, "basalt v0.8.0")
	}

	changed := bytes.Clone(manifest)
	changed[len(changed)/2] ^= 0x01
	mustRefuseSignature(t, key, changed, signature)

	// Change one character of the signature line to another base64 character.
	// The line still decodes, and the signature bytes differ.
	changedSig := bytes.Clone(signature)
	at := bytes.IndexByte(changedSig, '\n') + 1 + 40
	if changedSig[at] == 'A' {
		changedSig[at] = 'B'
	} else {
		changedSig[at] = 'A'
	}
	mustRefuseSignature(t, key, manifest, changedSig)
}
