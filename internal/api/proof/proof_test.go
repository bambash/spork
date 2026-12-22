package proof

import (
	"bytes"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/iotest"
)

// The vectors of the three constructions: fixed inputs and the outputs that
// follow from the package comment. A second implementation, written from
// that comment alone, computed the outputs.
//
// The workbench holds a copy of this table in its own test, so the browser
// and the daemon agree on every byte. Change the two tables together.
//
// The inputs are made of bytes that count up: the admin token is the
// base64url of the bytes 0x00 to 0x1f, the session token of 0x20 to 0x3f,
// the first challenge of 0x40 to 0x5f and the second one of 0x60 to 0x7f.
const (
	vectorAdminToken   = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	vectorSessionToken = "ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8"
	// vectorSessionDigest is SHA-256 over the session token text, in
	// base64url.
	vectorSessionDigest = "zwkx4Wi0nph1A8rxivb-JTtrPYKoEAjD6OHuZ8fI3FU"
	vectorSessionID     = "dj6Wt7EcokS60BUMF76kHw"
)

var vectorProofs = []struct {
	challenge           string
	host                string
	serverProof         string
	sessionProof        string
	credentialSignature string
}{
	{
		challenge:           "QEFCQ0RFRkdISUpLTE1OT1BRUlNUVVZXWFlaW1xdXl8",
		host:                "127.0.0.1:7776",
		serverProof:         "oSI7C_Ae5nlfwGCmnlQRsXVps9KER0wZSfSquO25qO8",
		sessionProof:        "qA2IeCV_mU1k42vi5Edf7lCIOLbLWQYHOfEroXAZ_Bo",
		credentialSignature: "RRcPrcHThXMZIMA2T5nNLhPEPRXbwUkyf0CEiyrR8t8",
	},
	{
		challenge:           "QEFCQ0RFRkdISUpLTE1OT1BRUlNUVVZXWFlaW1xdXl8",
		host:                "127.0.0.1:49152",
		serverProof:         "Jo5SZgQ2GNYQPf7d2krwgvxbS9p8c822hh_uu23k7sE",
		sessionProof:        "E4bIRcX6ubTPWoshmxVAAqj3HyosYz6ORZCzwsTm1XI",
		credentialSignature: "THUDOxSMbsnTsUSDYJMrVfUvpmyHINpaMHx6X4JxS6A",
	},
	{
		challenge:           "YGFiY2RlZmdoaWprbG1ub3BxcnN0dXZ3eHl6e3x9fn8",
		host:                "127.0.0.1:7776",
		serverProof:         "68otrFoxGU_-Wbn94hn6My7GMzFmqKegOEzJqmKEPt0",
		sessionProof:        "XZWKcdX4bB8rzfgxTnr8IC8UpBU3D8agEXhpbULo7oI",
		credentialSignature: "O-Uv1pVzovYWToWHCY74YOrOTpfhebCxIWM5zn-o7G0",
	},
	{
		challenge:           "YGFiY2RlZmdoaWprbG1ub3BxcnN0dXZ3eHl6e3x9fn8",
		host:                "127.0.0.1:49152",
		serverProof:         "1dQMlOZmaAOTpfNQlc5qVjrspx9pINWpFw2SQvrogQs",
		sessionProof:        "ctSui9PckZsXNZc8S4tRSxLNPuOdGyDjiIRcSHVay9M",
		credentialSignature: "3Qg9PoDn0_iQLZpkoMSOWKfHv9UbM-mtT4RYuWmoBGU",
	},
}

func TestVectors(t *testing.T) {
	// The inputs are what the comment of the table says.
	counting := func(from byte) string {
		raw := make([]byte, 32)
		for i := range raw {
			raw[i] = from + byte(i)
		}
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	if vectorAdminToken != counting(0x00) || vectorSessionToken != counting(0x20) ||
		vectorProofs[0].challenge != counting(0x40) || vectorProofs[2].challenge != counting(0x60) {
		t.Fatal("an input of the vectors is not the bytes that the comment names")
	}

	digest := SessionDigest(vectorSessionToken)
	if got := base64.RawURLEncoding.EncodeToString(digest[:]); got != vectorSessionDigest {
		t.Errorf("session digest = %s, want %s", got, vectorSessionDigest)
	}
	if got := SessionID(digest); got != vectorSessionID {
		t.Errorf("session ID = %s, want %s", got, vectorSessionID)
	}

	server := serverKey(t, vectorAdminToken)
	session := sessionKey(t, vectorSessionToken)
	access, err := AccessKey(digest)
	if err != nil {
		t.Fatalf("AccessKey: %v", err)
	}
	for _, v := range vectorProofs {
		t.Run(v.host+" "+v.challenge[:6], func(t *testing.T) {
			if got := mustProve(t, access, v.challenge, v.host); got != v.credentialSignature {
				t.Errorf("credential signature = %s, want %s", got, v.credentialSignature)
			}
			if got, ok := SessionCredential(vectorSessionToken, v.challenge, v.host); !ok || got != vectorSessionID+"."+v.credentialSignature {
				t.Errorf("SessionCredential = %s, want %s.%s", got, vectorSessionID, v.credentialSignature)
			}
			if got := mustProve(t, server, v.challenge, v.host); got != v.serverProof {
				t.Errorf("server proof = %s, want %s", got, v.serverProof)
			}
			if got := mustProve(t, session, v.challenge, v.host); got != v.sessionProof {
				t.Errorf("session proof = %s, want %s", got, v.sessionProof)
			}
			if !server.Check(v.challenge, v.host, v.serverProof) {
				t.Error("Check refuses the server proof of the vector")
			}
			if !session.Check(v.challenge, v.host, v.sessionProof) {
				t.Error("Check refuses the session proof of the vector")
			}
			// A proof under one key is no proof under the other.
			if server.Check(v.challenge, v.host, v.sessionProof) || session.Check(v.challenge, v.host, v.serverProof) {
				t.Error("a proof passes under the key of the other construction")
			}
		})
	}
}

// The tokens of the tests that need no vector. No daemon has them.
const (
	fixtureToken = "fixture-admin-token-of-the-proof-tests"
	otherToken   = "fixture-admin-token-of-another-home"
	fixtureHost  = "127.0.0.1:7776"
)

func serverKey(t *testing.T, adminToken string) *Key {
	t.Helper()
	key, err := ServerKey(adminToken)
	if err != nil {
		t.Fatalf("ServerKey: %v", err)
	}
	return key
}

func sessionKey(t *testing.T, sessionToken string) *Key {
	t.Helper()
	key, err := SessionKey(SessionDigest(sessionToken))
	if err != nil {
		t.Fatalf("SessionKey: %v", err)
	}
	return key
}

func newChallenge(t *testing.T) string {
	t.Helper()
	challenge, err := NewChallenge(rand.Reader)
	if err != nil {
		t.Fatalf("NewChallenge: %v", err)
	}
	return challenge
}

func mustProve(t *testing.T, key *Key, challenge, host string) string {
	t.Helper()
	proof, ok := key.Prove(challenge, host)
	if !ok {
		t.Fatalf("Prove refused the challenge %q", challenge)
	}
	return proof
}

// The constructions, written out with the standard library. A change of a
// label, of a key size or of the message breaks every client that is older
// than the daemon, so it must be meant.
func TestConstructionsWrittenOut(t *testing.T) {
	challenge := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x5a}, 32))
	message := []byte("spork-proof-v1\n" + challenge + "\n" + fixtureHost)
	hmacOf := func(key []byte) string {
		mac := hmac.New(sha256.New, key)
		mac.Write(message)
		return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	}
	hkdfOf := func(secret []byte, info string) []byte {
		key, err := hkdf.Key(sha256.New, secret, nil, info, 32)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}

	t.Run("the server proof", func(t *testing.T) {
		want := hmacOf(hkdfOf([]byte(fixtureToken), "spork server proof v1"))
		if got := mustProve(t, serverKey(t, fixtureToken), challenge, fixtureHost); got != want {
			t.Errorf("proof = %s, want the HMAC of the message under the derived key, %s", got, want)
		}
		// The key is not the token, and not the key of another label.
		for name, wrongKey := range map[string][]byte{
			"the token as the key":             []byte(fixtureToken),
			"the digest of the token":          sha256Of([]byte(fixtureToken)),
			"the key of the session proof":     hkdfOf([]byte(fixtureToken), "spork session proof v1"),
			"a key with an empty info text":    hkdfOf([]byte(fixtureToken), ""),
			"a key of the digest of the token": hkdfOf(sha256Of([]byte(fixtureToken)), "spork server proof v1"),
		} {
			if hmacOf(wrongKey) == want {
				t.Errorf("the server proof is the HMAC with %s", name)
			}
		}
	})

	t.Run("the session ID", func(t *testing.T) {
		digest := sha256.Sum256([]byte(fixtureToken))
		if SessionDigest(fixtureToken) != digest {
			t.Fatal("the digest of a session is not SHA-256 over the token text")
		}
		full := sha256.Sum256(append([]byte("spork-session-id-v1\n"), digest[:]...))
		want := base64.RawURLEncoding.EncodeToString(full[:16])
		if got := SessionID(digest); got != want || len(got) != 22 {
			t.Errorf("session ID = %q, want %q", got, want)
		}
	})

	t.Run("the session proof", func(t *testing.T) {
		digest := sha256.Sum256([]byte(fixtureToken))
		want := hmacOf(hkdfOf(digest[:], "spork session proof v1"))
		if got := mustProve(t, sessionKey(t, fixtureToken), challenge, fixtureHost); got != want {
			t.Errorf("proof = %s, want the HMAC of the message under the key of the digest, %s", got, want)
		}
		for name, wrongKey := range map[string][]byte{
			"the digest as the key":            digest[:],
			"a key of the token text":          hkdfOf([]byte(fixtureToken), "spork session proof v1"),
			"the key of the server proof":      hkdfOf(digest[:], "spork server proof v1"),
			"a key of the digest written out":  hkdfOf([]byte(fmt.Sprintf("%x", digest)), "spork session proof v1"),
			"a key of the digest in base64url": hkdfOf([]byte(base64.RawURLEncoding.EncodeToString(digest[:])), "spork session proof v1"),
		} {
			if hmacOf(wrongKey) == want {
				t.Errorf("the session proof is the HMAC with %s", name)
			}
		}
	})

	t.Run("the message", func(t *testing.T) {
		key := hkdfOf([]byte(fixtureToken), "spork server proof v1")
		got := mustProve(t, serverKey(t, fixtureToken), challenge, fixtureHost)
		raw, _ := base64.RawURLEncoding.DecodeString(challenge)
		for name, wrong := range map[string][]byte{
			"the challenge alone":               []byte(challenge),
			"the bytes of the challenge":        append(append([]byte("spork-proof-v1\n"), raw...), []byte("\n"+fixtureHost)...),
			"the message without the prefix":    []byte(challenge + "\n" + fixtureHost),
			"the message without the host":      []byte("spork-proof-v1\n" + challenge + "\n"),
			"the message with a last line feed": []byte("spork-proof-v1\n" + challenge + "\n" + fixtureHost + "\n"),
		} {
			mac := hmac.New(sha256.New, key)
			mac.Write(wrong)
			if base64.RawURLEncoding.EncodeToString(mac.Sum(nil)) == got {
				t.Errorf("the proof covers %s", name)
			}
		}
	})
}

func sha256Of(data []byte) []byte {
	sum := sha256.Sum256(data)
	return sum[:]
}

func TestProofOfTheDaemonChecks(t *testing.T) {
	daemon := serverKey(t, fixtureToken)
	client := serverKey(t, fixtureToken)
	for range 8 {
		challenge := newChallenge(t)
		proof := mustProve(t, daemon, challenge, fixtureHost)
		if !client.Check(challenge, fixtureHost, proof) {
			t.Fatalf("the client refuses the proof of a daemon with the same token")
		}
		raw, err := base64.RawURLEncoding.Strict().DecodeString(proof)
		if err != nil || len(raw) != sha256.Size {
			t.Errorf("the proof is not %d bytes in base64url: %v", sha256.Size, err)
		}
	}
}

// A program that kept the answer to one challenge cannot answer the next
// one with it.
func TestProofForOneChallengeIsUselessForAnother(t *testing.T) {
	daemon := serverKey(t, fixtureToken)
	client := serverKey(t, fixtureToken)
	first, second := newChallenge(t), newChallenge(t)
	if first == second {
		t.Fatal("two challenges are the same")
	}
	old := mustProve(t, daemon, first, fixtureHost)
	if client.Check(second, fixtureHost, old) {
		t.Error("the proof for one challenge passes for another challenge")
	}
	if mustProve(t, daemon, second, fixtureHost) == old {
		t.Error("two challenges got the same proof")
	}
	// The challenge itself is no proof either.
	if client.Check(second, fixtureHost, second) {
		t.Error("a challenge passes as its own proof")
	}
}

// A daemon of another home has another token file. So has a program that
// only says that it is Spork.
func TestProofOfAnotherTokenFails(t *testing.T) {
	client := serverKey(t, fixtureToken)
	challenge := newChallenge(t)
	for name, token := range map[string]string{
		"the token of another home":          otherToken,
		"the token with one more character":  fixtureToken + "x",
		"the token without its last letter":  fixtureToken[:len(fixtureToken)-1],
		"the token in capitals":              strings.ToUpper(fixtureToken),
		"the token with white space in it":   " " + fixtureToken,
		"the token twice":                    fixtureToken + fixtureToken,
		"a token of one letter":              "x",
		"the digest of the token as a token": fmt.Sprintf("%x", sha256.Sum256([]byte(fixtureToken))),
	} {
		t.Run(name, func(t *testing.T) {
			other := serverKey(t, token)
			if client.Check(challenge, fixtureHost, mustProve(t, other, challenge, fixtureHost)) {
				t.Error("the proof of another token passes")
			}
		})
	}
}

// A program on another address can pass the challenge on to the daemon. The
// daemon signs its own host and port, so its answer does not pass for the
// address that the caller connected to.
func TestProofRelayedFromAnotherHostFails(t *testing.T) {
	daemon := serverKey(t, fixtureToken)
	client := serverKey(t, fixtureToken)
	challenge := newChallenge(t)
	for _, host := range []string{
		"127.0.0.1:7777",
		"127.0.0.1:7775",
		"127.0.0.1:17776",
		"127.0.0.1:776",
		"127.0.0.1",
		"127.0.0.1:",
		"",
		// Another name of the same listener is another host as well: the
		// caller checks the name that it used.
		"localhost:7776",
		"[::1]:7776",
		"127.0.0.1:7776 ",
		"127.0.0.1:7776\n",
	} {
		relayed := mustProve(t, daemon, challenge, host)
		if client.Check(challenge, fixtureHost, relayed) {
			t.Errorf("the proof of a daemon under the host %q passes for %q", host, fixtureHost)
		}
	}
	if !client.Check(challenge, fixtureHost, mustProve(t, daemon, challenge, fixtureHost)) {
		t.Error("the proof for the host itself does not pass")
	}
}

// The host check of the daemon takes a Host header in any case. The proof
// names the host in lower case, so a caller that knows its address in lower
// case agrees with the daemon.
func TestProofNamesTheHostInLowerCase(t *testing.T) {
	daemon := serverKey(t, fixtureToken)
	client := serverKey(t, fixtureToken)
	challenge := newChallenge(t)
	proof := mustProve(t, daemon, challenge, "LocalHost:7776")
	if proof != mustProve(t, daemon, challenge, "localhost:7776") {
		t.Error("the case of the host changes the proof")
	}
	if !client.Check(challenge, "localhost:7776", proof) || !client.Check(challenge, "LOCALHOST:7776", proof) {
		t.Error("the proof for a host in another case does not pass")
	}

	// Only the letters A to Z change. A second implementation would not
	// agree on the lower case of every other letter.
	if mustProve(t, daemon, challenge, "\u00c9XAMPLE:7776") != mustProve(t, daemon, challenge, "\u00c9xample:7776") {
		t.Error("the letters A to Z of a host with another letter are not in lower case")
	}
	for upper, lower := range map[string]string{"\u00c9xample:7776": "\u00e9xample:7776", "\u212aelvin:7776": "kelvin:7776", "\u0130stanbul:7776": "istanbul:7776"} {
		if mustProve(t, daemon, challenge, upper) == mustProve(t, daemon, challenge, lower) {
			t.Errorf("the proof for %q is the proof for %q", upper, lower)
		}
	}
}

func TestProofThatWasChangedFails(t *testing.T) {
	key := serverKey(t, fixtureToken)
	challenge := newChallenge(t)
	proof := mustProve(t, key, challenge, fixtureHost)
	raw, err := base64.RawURLEncoding.DecodeString(proof)
	if err != nil {
		t.Fatal(err)
	}
	flipped := bytes.Clone(raw)
	flipped[0] ^= 1

	tests := map[string]string{
		"one bit changed":        base64.RawURLEncoding.EncodeToString(flipped),
		"cut short":              base64.RawURLEncoding.EncodeToString(raw[:len(raw)-1]),
		"one more byte":          base64.RawURLEncoding.EncodeToString(append(bytes.Clone(raw), 0)),
		"with padding":           base64.URLEncoding.EncodeToString(raw),
		"in hex":                 fmt.Sprintf("%x", raw),
		"with a space at an end": proof + " ",
		"all zero bytes":         base64.RawURLEncoding.EncodeToString(make([]byte, sha256.Size)),
		"empty":                  "",
	}
	for name, changed := range tests {
		if key.Check(challenge, fixtureHost, changed) {
			t.Errorf("a proof passes that is %s", name)
		}
	}
	if !key.Check(challenge, fixtureHost, proof) {
		t.Error("the proof itself does not pass")
	}
}

// The daemon answers nothing but a challenge of the right size. Otherwise a
// caller without a sign-in could use the ping route to make the daemon sign
// any text.
func TestProveRefusesWhatIsNotAChallenge(t *testing.T) {
	key := serverKey(t, fixtureToken)
	raw := bytes.Repeat([]byte{0xfb, 0xff}, ChallengeBytes/2)
	tests := map[string]string{
		"an empty challenge":              "",
		"a challenge of 31 bytes":         base64.RawURLEncoding.EncodeToString(raw[:ChallengeBytes-1]),
		"a challenge of 33 bytes":         base64.RawURLEncoding.EncodeToString(append(bytes.Clone(raw), 1)),
		"a challenge with padding":        base64.URLEncoding.EncodeToString(raw),
		"a challenge in standard base64":  base64.RawStdEncoding.EncodeToString(raw),
		"a challenge in hex":              fmt.Sprintf("%x", raw),
		"a challenge with a line break":   base64.RawURLEncoding.EncodeToString(raw) + "\n",
		"a line break inside a challenge": base64.RawURLEncoding.EncodeToString(raw)[:20] + "\n" + base64.RawURLEncoding.EncodeToString(raw)[20:],
		"a challenge with bits left over": base64.RawURLEncoding.EncodeToString(raw)[:42] + "_",
		"text that is not base64":         "not a challenge",
	}
	for name, challenge := range tests {
		t.Run(name, func(t *testing.T) {
			if ValidChallenge(challenge) {
				t.Errorf("ValidChallenge(%q) = true", challenge)
			}
			if proof, ok := key.Prove(challenge, fixtureHost); ok || proof != "" {
				t.Errorf("Prove(%q) = %q, %v; want no proof", challenge, proof, ok)
			}
			if key.Check(challenge, fixtureHost, base64.RawURLEncoding.EncodeToString(make([]byte, sha256.Size))) {
				t.Errorf("Check passes for %s", name)
			}
		})
	}
	good := base64.RawURLEncoding.EncodeToString(raw)
	if _, ok := key.Prove(good, fixtureHost); !ok || !ValidChallenge(good) {
		t.Error("Prove refused a challenge of the right size")
	}
}

// The ID of a session is public. It must not help to find the digest, which
// is the secret of the session proof, or the token.
func TestSessionIDGivesNoPartOfTheSecrets(t *testing.T) {
	digest := SessionDigest(fixtureToken)
	id := SessionID(digest)
	if len(id) != base64.RawURLEncoding.EncodedLen(SessionIDBytes) {
		t.Fatalf("the ID %q has %d characters, want %d", id, len(id), base64.RawURLEncoding.EncodedLen(SessionIDBytes))
	}
	for name, secret := range map[string]string{
		"the token":               fixtureToken,
		"the digest in base64url": base64.RawURLEncoding.EncodeToString(digest[:]),
		"the digest in hex":       fmt.Sprintf("%x", digest),
	} {
		if strings.Contains(secret, id) || strings.HasPrefix(id, secret[:8]) {
			t.Errorf("the ID holds a part of %s", name)
		}
	}
	// The ID is not the start of the digest: the prefix text goes in.
	if id == base64.RawURLEncoding.EncodeToString(digest[:SessionIDBytes]) {
		t.Error("the ID is the start of the digest")
	}
	if id == SessionID(SessionDigest(otherToken)) {
		t.Error("two sessions have the same ID")
	}
	if id != SessionID(SessionDigest(fixtureToken)) {
		t.Error("one session has two IDs")
	}
}

// One text as the admin token and as a session token gives two keys.
func TestServerKeyAndSessionKeyOfOneTextDiffer(t *testing.T) {
	challenge := newChallenge(t)
	server := mustProve(t, serverKey(t, fixtureToken), challenge, fixtureHost)
	session := mustProve(t, sessionKey(t, fixtureToken), challenge, fixtureHost)
	if server == session {
		t.Error("the server proof and the session proof of one text are the same")
	}
	if sessionKey(t, otherToken).Check(challenge, fixtureHost, session) {
		t.Error("the proof of one session passes for another session")
	}
}

func TestServerKeyNeedsAToken(t *testing.T) {
	key, err := ServerKey("")
	if err == nil || key != nil {
		t.Fatalf("ServerKey = %v, %v; want an error", key, err)
	}
	if !strings.Contains(err.Error(), "no admin token") {
		t.Errorf("error = %q, want it to say that there is no admin token", err)
	}
}

// The access key and the session proof key come from one digest, and they
// must differ. The ping route signs any challenge with the session proof key,
// so a shared key would let a caller of the ping route make a credential.
func TestAccessKeyIsNotTheProofKey(t *testing.T) {
	digest := SessionDigest(vectorSessionToken)
	access, err := AccessKey(digest)
	if err != nil {
		t.Fatalf("AccessKey: %v", err)
	}
	session := sessionKey(t, vectorSessionToken)
	challenge := newChallenge(t)
	if mustProve(t, access, challenge, fixtureHost) == mustProve(t, session, challenge, fixtureHost) {
		t.Fatal("the access key signs the same as the session proof key")
	}
	// The proof of the ping route, for a challenge that the caller picked, is
	// no credential.
	proofOfPing := mustProve(t, session, challenge, fixtureHost)
	if access.Check(challenge, fixtureHost, proofOfPing) {
		t.Fatal("a session proof passes as the access signature")
	}
}

func TestSplitCredential(t *testing.T) {
	signature := vectorProofs[0].credentialSignature
	cases := []struct {
		name string
		text string
		ok   bool
	}{
		{name: "a credential", text: vectorSessionID + "." + signature, ok: true},
		{name: "no separator", text: vectorSessionID + signature},
		{name: "two separators", text: vectorSessionID + "." + signature + "."},
		{name: "a short ID", text: vectorSessionID[1:] + "." + signature},
		{name: "a short signature", text: vectorSessionID + "." + signature[1:]},
		{name: "padding", text: vectorSessionID + "." + signature + "="},
		{name: "empty", text: ""},
		{name: "the admin token", text: vectorAdminToken},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, sig, ok := SplitCredential(tc.text)
			if ok != tc.ok {
				t.Fatalf("SplitCredential ok = %v, want %v", ok, tc.ok)
			}
			if ok && (id != vectorSessionID || sig != signature) {
				t.Errorf("SplitCredential = %q, %q", id, sig)
			}
		})
	}
}

func TestNewChallenge(t *testing.T) {
	source := make([]byte, 2*ChallengeBytes)
	for i := range source {
		source[i] = byte(i)
	}
	random := bytes.NewReader(source)

	first, err := NewChallenge(random)
	if err != nil {
		t.Fatalf("NewChallenge: %v", err)
	}
	if want := base64.RawURLEncoding.EncodeToString(source[:ChallengeBytes]); first != want {
		t.Errorf("challenge = %q, want the first %d bytes of the random source", first, ChallengeBytes)
	}
	second, err := NewChallenge(random)
	if err != nil {
		t.Fatalf("NewChallenge: %v", err)
	}
	if want := base64.RawURLEncoding.EncodeToString(source[ChallengeBytes:]); second != want {
		t.Errorf("challenge = %q, want the next %d bytes of the random source", second, ChallengeBytes)
	}

	// A source that runs dry gives no challenge of fewer bytes.
	if challenge, err := NewChallenge(random); err == nil || challenge != "" {
		t.Errorf("NewChallenge on an empty source = %q, %v; want an error", challenge, err)
	}
	if _, err := NewChallenge(iotest.ErrReader(errors.New("no entropy"))); err == nil || !strings.Contains(err.Error(), "no entropy") {
		t.Errorf("error = %v, want the error of the random source", err)
	}

	// The daemon takes what the client makes.
	if !ValidChallenge(first) || len(first) != 43 {
		t.Errorf("the challenge %q of NewChallenge is not a challenge of 43 characters", first)
	}
}

// A Key that is formatted for a log or an error must not show the key bytes
// or the secret, with any verb. Package fmt prints the fields of a struct
// that it gets hold of, also behind a pointer.
func TestFormattedKeyShowsNoSecret(t *testing.T) {
	digest := SessionDigest(fixtureToken)
	serverBytes, err := hkdf.Key(sha256.New, []byte(fixtureToken), nil, "spork server proof v1", 32)
	if err != nil {
		t.Fatal(err)
	}
	sessionBytes, err := hkdf.Key(sha256.New, digest[:], nil, "spork session proof v1", 32)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{"the token": fixtureToken}
	for name, value := range map[string][]byte{
		"the key of the server proof":  serverBytes,
		"the key of the session proof": sessionBytes,
		"the token":                    []byte(fixtureToken),
		"the digest":                   digest[:],
	} {
		secrets[name+" as numbers"] = strings.Trim(fmt.Sprintf("%d", value), "[]")
		secrets[name+" as hex"] = fmt.Sprintf("%x", value)
	}
	for _, key := range []*Key{serverKey(t, fixtureToken), sessionKey(t, fixtureToken)} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%x", "%q"} {
			for _, out := range []string{fmt.Sprintf(verb, key), fmt.Sprintf(verb, *key)} {
				for name, secret := range secrets {
					if strings.Contains(strings.ToLower(out), strings.ToLower(secret)) {
						t.Errorf("the Key with %s shows %s", verb, name)
					}
				}
			}
		}
	}
}
