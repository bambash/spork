// Package proof holds the constructions with which a Spork daemon proves
// that it knows a secret, before a caller sends that secret.
//
// The Go client reads the address of the daemon from the run file. A run
// file can outlive its daemon, and any program of any user can then listen
// on that port and say that it is Spork. A browser tab can outlive the
// daemon in the same way. So a caller asks the open ping route for a proof
// first: the command line and the tray before they send the admin token,
// and the workbench before it sends its session credential.
//
// The server, the Go client and the workbench must agree on every byte. This
// package is the one place that defines the constructions, and its tests
// hold the vectors that the workbench copies. In the text below, base64url
// is the URL alphabet of RFC 4648 without padding, and HKDF is HKDF-SHA-256
// of RFC 5869 without a salt. A library that asks for a salt, as the crypto
// of a browser does, gets a salt of zero length: the result is the same.
//
// The challenge. The caller makes 32 random bytes and sends them as
// base64url, which is a text of 43 characters.
//
// The message. Every proof is an HMAC-SHA-256 over the bytes of
//
//	"spork-proof-v1\n" + challenge + "\n" + host
//
// where challenge is the text that the caller sent, and host is the value
// of the Host header of the ping request, such as "127.0.0.1:8765", with
// the letters A to Z in lower case. The caller uses the host and the port
// that it connected to. The proof is the HMAC in base64url.
//
// The host is a part of the message because of a relay. A program that
// listens on another address could pass the challenge on to the daemon:
// a program on the port of a stale run file, when the daemon of the same
// home now listens on another port, or a program on another loopback
// address with the port of the daemon. The daemon answers only under the
// one host and port that it listens on, so its proof names another host
// than the one that the caller connected to, and the check fails.
//
// The server proof. The key is 32 bytes of HKDF over the bytes of the admin
// token text, with the info text "spork server proof v1". The key is not
// the token, and it serves nothing else.
//
// The session ID. The digest of a session is SHA-256 over the bytes of the
// session token text. The daemon keeps the digest and never the token. The
// ID is the first 16 bytes of SHA-256 over
//
//	"spork-session-id-v1\n" + digest
//
// in base64url, which is a text of 22 characters. The digest goes in as its
// 32 bytes. The ID is public: it names a session and cannot sign anybody in.
//
// The session proof. The key is 32 bytes of HKDF over the 32 bytes of the
// digest, with the info text "spork session proof v1". The message and the
// HMAC are the ones of the server proof.
//
// The run challenge. Each start of the daemon makes a challenge of its own,
// the run challenge, in memory only. The ping route gives it, with the
// session proof, to a caller that names a session the daemon knows.
//
// The access key. The key is 32 bytes of HKDF over the 32 bytes of the
// digest, with the info text "spork session access v1". It is a key of its
// own, and not the session proof key: the ping route signs any challenge
// with the session proof key, so a key that signs a run challenge could not
// stay secret from a caller of the ping route. The workbench holds the access
// key and never the token.
//
// The credential. A workbench sends its session as the credential
// "<session ID>.<signature>". The signature is the access key over the run
// challenge and the host, with the message and the HMAC of the proofs. A
// credential therefore works for one run of the daemon and one host. The
// session ID is 22 characters and the signature is 43, and the admin token
// has no dot, so the two forms never meet. The daemon keeps no session
// token, and a raw session token is no credential.
//
// The package imports nothing from Spork.
package proof

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	// ChallengeBytes is the number of random bytes in a challenge.
	ChallengeBytes = 32
	// SessionIDBytes is the number of bytes in the public ID of a session.
	SessionIDBytes = 16

	// The texts below are parts of the constructions. A change of one of
	// them is a change of the protocol, and the workbench must follow it.
	messagePrefix     = "spork-proof-v1\n"
	serverKeyInfo     = "spork server proof v1"
	sessionKeyInfo    = "spork session proof v1"
	sessionIDPrefix   = "spork-session-id-v1\n"
	sessionAccessInfo = "spork session access v1"
	messageSeparator  = "\n"
	// credentialSeparator sits between the session ID and the signature of
	// a credential.
	credentialSeparator = "."
)

// Key makes and checks the proofs under one secret: the admin token, or one
// session.
//
// The key bytes are held by a function and are in no field: a formatter or a
// logger that gets hold of a Key can print every field, and it cannot look
// into a function.
type Key struct {
	mac func(message string) []byte
}

// newKey derives a key from a secret with the given info text.
func newKey(secret []byte, info string) (*Key, error) {
	key, err := hkdf.Key(sha256.New, secret, nil, info, sha256.Size)
	if err != nil {
		return nil, err
	}
	return &Key{mac: func(message string) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(message))
		return mac.Sum(nil)
	}}, nil
}

// ServerKey derives the key of the server proof from the admin token. The
// token is the text of the token file without the white space around it.
func ServerKey(adminToken string) (*Key, error) {
	if adminToken == "" {
		return nil, errors.New("derive the key of the server proof: there is no admin token")
	}
	key, err := newKey([]byte(adminToken), serverKeyInfo)
	if err != nil {
		return nil, fmt.Errorf("derive the key of the server proof: %w", err)
	}
	return key, nil
}

// SessionDigest returns the digest of a session: SHA-256 over the session
// token as the caller sends it. The daemon keeps the digest and not the
// token.
func SessionDigest(sessionToken string) [sha256.Size]byte {
	return sha256.Sum256([]byte(sessionToken))
}

// SessionID returns the public ID of the session with the given digest. The
// ID names the session in the ping route. It cannot sign anybody in.
func SessionID(digest [sha256.Size]byte) string {
	sum := sha256.Sum256(append([]byte(sessionIDPrefix), digest[:]...))
	return base64.RawURLEncoding.EncodeToString(sum[:SessionIDBytes])
}

// SessionKey derives the key of the session proof from the digest of a
// session.
func SessionKey(digest [sha256.Size]byte) (*Key, error) {
	key, err := newKey(digest[:], sessionKeyInfo)
	if err != nil {
		return nil, fmt.Errorf("derive the key of the session proof: %w", err)
	}
	return key, nil
}

// AccessKey derives the key with which a workbench shows that it holds its
// session. The daemon checks the same key over the run challenge.
func AccessKey(digest [sha256.Size]byte) (*Key, error) {
	key, err := newKey(digest[:], sessionAccessInfo)
	if err != nil {
		return nil, fmt.Errorf("derive the key of the session access: %w", err)
	}
	return key, nil
}

// SessionCredential returns the credential of a session token for one run of
// the daemon and one host. ok is false when run is not a challenge.
func SessionCredential(sessionToken, run, host string) (credential string, ok bool) {
	digest := SessionDigest(sessionToken)
	key, err := AccessKey(digest)
	if err != nil {
		return "", false
	}
	signature, ok := key.Prove(run, host)
	if !ok {
		return "", false
	}
	return SessionID(digest) + credentialSeparator + signature, true
}

// SplitCredential returns the session ID and the signature of a credential.
// ok is false for any other text: a credential has one separator, an ID of
// SessionIDBytes bytes and a signature of the length of a proof.
func SplitCredential(text string) (sessionID, signature string, ok bool) {
	sessionID, signature, found := strings.Cut(text, credentialSeparator)
	if !found || strings.Contains(signature, credentialSeparator) {
		return "", "", false
	}
	if _, ok := decode(sessionID, SessionIDBytes); !ok {
		return "", "", false
	}
	if _, ok := decode(signature, sha256.Size); !ok {
		return "", "", false
	}
	return sessionID, signature, true
}

// message returns the text that a proof covers. The host goes in lower
// case, so the two sides agree whatever the case of the Host header was.
func message(challenge, host string) string {
	return messagePrefix + challenge + messageSeparator + lowerASCII(host)
}

// lowerASCII returns the text with the letters A to Z in lower case. Every
// other byte stays as it is: the rules of Unicode for lower case differ
// from one language to the next, and the two sides must agree on every
// byte.
func lowerASCII(text string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, text)
}

// Prove returns the proof for a challenge and a host, in base64url without
// padding. The host is the Host header of the ping request.
//
// It returns false when the challenge is not ChallengeBytes bytes in
// base64url without padding. The ping route needs no sign-in, so the daemon
// answers nothing else with a key.
func (k *Key) Prove(challenge, host string) (proof string, ok bool) {
	if !ValidChallenge(challenge) {
		return "", false
	}
	return base64.RawURLEncoding.EncodeToString(k.mac(message(challenge, host))), true
}

// Check reports whether proof is the proof for the challenge and the host.
// The host is the address that the caller connected to. The comparison
// takes the same time for a right and a wrong proof.
func (k *Key) Check(challenge, host, proof string) bool {
	if !ValidChallenge(challenge) {
		return false
	}
	got, ok := decode(proof, sha256.Size)
	if !ok {
		return false
	}
	return hmac.Equal(got, k.mac(message(challenge, host)))
}

// NewChallenge returns a new challenge: ChallengeBytes bytes of the random
// source, in base64url without padding. Outside of tests the source is
// crypto/rand.Reader.
func NewChallenge(random io.Reader) (string, error) {
	raw := make([]byte, ChallengeBytes)
	if _, err := io.ReadFull(random, raw); err != nil {
		return "", fmt.Errorf("make a challenge for the proof: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// ValidChallenge reports whether text is a challenge: ChallengeBytes bytes
// in base64url without padding.
func ValidChallenge(text string) bool {
	_, ok := decode(text, ChallengeBytes)
	return ok
}

// decode reads text as base64url without padding. It returns false when the
// text is not that, or does not hold size bytes.
func decode(text string, size int) ([]byte, bool) {
	// The decoder of package base64 skips line breaks. The length of the
	// text rules them out.
	if len(text) != base64.RawURLEncoding.EncodedLen(size) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(text)
	if err != nil || len(raw) != size {
		return nil, false
	}
	return raw, true
}
