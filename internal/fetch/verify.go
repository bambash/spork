package fetch

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/crypto/blake2b"
)

const (
	untrustedCommentPrefix = "untrusted comment: "
	trustedCommentPrefix   = "trusted comment: "

	// A key and a signature both start with two algorithm bytes and the
	// eight bytes of the key ID.
	minisignHeaderSize    = 2 + 8
	minisignKeySize       = minisignHeaderSize + ed25519.PublicKeySize
	minisignSignatureSize = minisignHeaderSize + ed25519.SignatureSize
)

// VerifyMinisign checks that signature is a minisign signature of message,
// made with the secret half of publicKey. It returns the trusted comment of
// the signature.
//
// publicKey is the pinned key: the base64 line of a minisign public key
// file, or the whole file with its comment line. signature is the content
// of a .minisig file.
//
// One form is accepted: an Ed25519 key, and a signature over the
// BLAKE2b-512 hash of the message, which is what the minisign tool writes
// for an Ed25519 key. The legacy kind without the hash is refused, and so
// is every other algorithm. A signature file has four lines: the untrusted
// comment, the signature, the trusted comment, and a second signature over
// the first one and the trusted comment. A line ends with a line feed, or
// with a carriage return and a line feed. The base64 text is the standard
// form with padding. Anything else is refused, and so is text after the
// fourth line.
//
// The trusted comment is text that the publisher signed. It is returned
// only when both signatures hold. A signature proves who signed a file. It
// does not prove that the file is the current one: a mirror can serve an
// old manifest with its old and valid signature. So the caller must compare
// the version that the manifest names with the version that it asked for.
//
// Every error that means "this signature does not prove this message" is in
// the chain of ErrBadSignature: a signature made with another key, a
// changed message, a changed trusted comment, text that is not a signature,
// and a signature of a kind that is not accepted. The error for a public
// key that cannot be used is not in that chain: it means that the caller
// pinned a wrong key.
func VerifyMinisign(publicKey string, message, signature []byte) (trustedComment string, err error) {
	keyID, key, err := parseMinisignKey(publicKey)
	if err != nil {
		return "", fmt.Errorf("read the minisign public key: %w", err)
	}
	sig, err := parseMinisignSignature(string(signature))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrBadSignature, err)
	}
	if sig.keyID != keyID {
		return "", fmt.Errorf("%w: it was made with the key %016X and the pinned key is %016X", ErrBadSignature, sig.keyID, keyID)
	}
	digest := blake2b.Sum512(message)
	if !ed25519.Verify(key, digest[:], sig.signature) {
		return "", fmt.Errorf("%w: it is not the signature of this message", ErrBadSignature)
	}
	// The second signature covers the first one, so a trusted comment
	// cannot move to the signature of another message.
	global := make([]byte, 0, len(sig.signature)+len(sig.trustedComment))
	global = append(global, sig.signature...)
	global = append(global, sig.trustedComment...)
	if !ed25519.Verify(key, global, sig.global) {
		return "", fmt.Errorf("%w: the trusted comment is not the signed one", ErrBadSignature)
	}
	return sig.trustedComment, nil
}

// parseMinisignKey reads an Ed25519 public key in the form of the minisign
// tool: the base64 line, or the file with its comment line before it.
func parseMinisignKey(text string) (keyID uint64, key ed25519.PublicKey, err error) {
	line := strings.TrimSpace(text)
	if rest, ok := strings.CutPrefix(line, untrustedCommentPrefix); ok {
		_, line, ok = strings.Cut(rest, "\n")
		if !ok {
			return 0, nil, errors.New("the key line is missing after the comment line")
		}
		line = strings.TrimSpace(line)
	}
	raw, err := decodeStrict(line)
	if err != nil {
		return 0, nil, err
	}
	switch {
	case len(raw) != minisignKeySize:
		return 0, nil, fmt.Errorf("the key has %d bytes, want %d", len(raw), minisignKeySize)
	case raw[0] != 'E' || raw[1] != 'd':
		return 0, nil, errors.New("the key is not an Ed25519 key")
	}
	return binary.LittleEndian.Uint64(raw[2:minisignHeaderSize]), ed25519.PublicKey(raw[minisignHeaderSize:]), nil
}

// minisignSignature holds the parts of a signature file.
type minisignSignature struct {
	keyID          uint64
	signature      []byte // of the BLAKE2b-512 hash of the message
	trustedComment string
	global         []byte // the signature of signature and trustedComment
}

// parseMinisignSignature reads the four lines of a signature file. It
// accepts one form only, so that no two programs can read one file in two
// ways.
func parseMinisignSignature(text string) (minisignSignature, error) {
	var lines [4]string
	for i := range lines {
		line, rest, ended := strings.Cut(text, "\n")
		switch {
		case ended:
			line = strings.TrimSuffix(line, "\r")
		case i < len(lines)-1:
			return minisignSignature{}, fmt.Errorf("the signature file has fewer than %d lines", len(lines))
		}
		lines[i], text = line, rest
	}
	if text != "" {
		return minisignSignature{}, errors.New("the signature file holds text after its last line")
	}
	if !strings.HasPrefix(lines[0], untrustedCommentPrefix) {
		return minisignSignature{}, errors.New("the first line is not an untrusted comment")
	}
	trusted, ok := strings.CutPrefix(lines[2], trustedCommentPrefix)
	if !ok {
		return minisignSignature{}, errors.New("the third line is not a trusted comment")
	}

	raw, err := decodeStrict(lines[1])
	if err != nil {
		return minisignSignature{}, fmt.Errorf("the signature line: %w", err)
	}
	switch {
	case len(raw) != minisignSignatureSize:
		return minisignSignature{}, fmt.Errorf("the signature line has %d bytes, want %d", len(raw), minisignSignatureSize)
	case raw[0] == 'E' && raw[1] == 'd':
		return minisignSignature{}, errors.New("it is a signature of the legacy kind, without a hash of the message")
	case raw[0] != 'E' || raw[1] != 'D':
		return minisignSignature{}, errors.New("it is not a prehashed Ed25519 signature")
	}
	global, err := decodeStrict(lines[3])
	if err != nil {
		return minisignSignature{}, fmt.Errorf("the last line: %w", err)
	}
	if len(global) != ed25519.SignatureSize {
		return minisignSignature{}, fmt.Errorf("the last line has %d bytes, want %d", len(global), ed25519.SignatureSize)
	}
	return minisignSignature{
		keyID:          binary.LittleEndian.Uint64(raw[2:minisignHeaderSize]),
		signature:      raw[minisignHeaderSize:],
		trustedComment: trusted,
		global:         global,
	}, nil
}

// decodeStrict decodes standard base64 with padding. The decoder of Go
// passes over line ends inside the text, so they are refused here.
func decodeStrict(text string) ([]byte, error) {
	if strings.ContainsAny(text, "\r\n") {
		return nil, errors.New("the base64 text holds a line end")
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(text)
	if err != nil {
		return nil, errors.New("the text is not standard base64 with padding")
	}
	return raw, nil
}

// ParseSHA256Sums reads a list of checksums in the form that the sha256sum
// tool writes, and returns the SHA-256 of each file name as lower-case
// hexadecimal text.
//
// A line is 64 hexadecimal digits, a space, a marker and the file name. The
// marker is a space for a file read as text and "*" for a file read as
// binary data. A line that starts with a backslash holds a name in which
// the tool wrote a backslash as "\\", a line feed as "\n" and a carriage
// return as "\r". Empty lines are passed over. Lines can end with a
// carriage return.
//
// Any other line is an error, and so is a name with two different sums: a
// list that is half understood must not decide what is installed.
func ParseSHA256Sums(text string) (map[string]string, error) {
	sums := make(map[string]string)
	number := 0
	for line := range strings.SplitSeq(strings.TrimPrefix(text, "\ufeff"), "\n") {
		number++
		line = strings.TrimSuffix(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, sum, ok := parseSumLine(line)
		if !ok {
			return nil, fmt.Errorf("line %d of the checksum list is not a sha256sum line", number)
		}
		if old, seen := sums[name]; seen && old != sum {
			return nil, fmt.Errorf("line %d of the checksum list gives a second sum for the same file", number)
		}
		sums[name] = sum
	}
	return sums, nil
}

// parseSumLine reads one line of sha256sum.
func parseSumLine(line string) (name, sum string, ok bool) {
	line, escaped := strings.CutPrefix(line, `\`)
	const digits = sha256.Size * 2
	if len(line) < digits+3 {
		return "", "", false
	}
	sum = strings.ToLower(line[:digits])
	if !isSHA256Hex(sum) || line[digits] != ' ' || (line[digits+1] != ' ' && line[digits+1] != '*') {
		return "", "", false
	}
	name = line[digits+2:]
	if escaped {
		name, ok = unescapeName(name)
		if !ok {
			return "", "", false
		}
	}
	return name, sum, true
}

// unescapeName undoes the escapes of a file name in a line that starts with
// a backslash.
func unescapeName(name string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		if name[i] != '\\' {
			b.WriteByte(name[i])
			continue
		}
		i++
		if i == len(name) {
			return "", false
		}
		switch name[i] {
		case '\\':
			b.WriteByte('\\')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		default:
			return "", false
		}
	}
	return b.String(), true
}

// HashFile returns the SHA-256 of a file as lower-case hexadecimal text. It
// stops with the error of ctx when ctx ends.
func HashFile(ctx context.Context, path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("hash a file: %w", err)
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := copyContext(ctx, sum, file); err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
