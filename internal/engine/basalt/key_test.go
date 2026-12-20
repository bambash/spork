package basalt

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/fetch"
)

// TestReleasePublicKeyParsesAndTheSpecIsSound checks the pinned key with the
// parser that fetch uses, and the channel of the release.
func TestReleasePublicKeyParsesAndTheSpecIsSound(t *testing.T) {
	raw, err := base64.StdEncoding.DecodeString(ReleasePublicKey)
	if err != nil || len(raw) != 42 || string(raw[:2]) != "Ed" {
		t.Fatalf("the pinned key is not a minisign key: %d bytes, %v", len(raw), err)
	}
	// fetch reads the key before it reads the signature. A signature that is
	// not one must therefore fail as a bad signature, never as a key that
	// cannot be read.
	_, err = fetch.VerifyMinisign(ReleasePublicKey, []byte("invented"), []byte("not a signature"))
	if err == nil || strings.Contains(err.Error(), "read the minisign public key") || !errors.Is(err, fetch.ErrBadSignature) {
		t.Fatalf("VerifyMinisign with the pinned key: err = %v, want a bad signature", err)
	}

	spec := DefaultInstallSpec()
	if !strings.HasPrefix(spec.DownloadBase, "https://") {
		t.Errorf("the release address %q is not https", spec.DownloadBase)
	}
	if spec.PublicKey != ReleasePublicKey {
		t.Errorf("the spec holds another key than the pinned one")
	}
}
