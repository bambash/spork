package api

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bambash/spork/internal/store"
)

// A token file that another program holds with no sharing is not read while it
// is held. The start does not replace it, and its bytes stay. After the handle
// closes, the file reads. The wait of the held read is real here, and no result
// depends on its length.
func TestAHeldAdminTokenIsReadAfterTheHold(t *testing.T) {
	path := filepath.Join(t.TempDir(), "admin.token")
	// An invented token: 32 bytes of one value, in base64url without padding.
	token := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, tokenBytes))
	content := []byte(token + "\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// Share mode 0: no other handle may read, write or delete the file.
	holder, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("hold the file: %v", err)
	}
	closed := false
	t.Cleanup(func() {
		if !closed {
			syscall.CloseHandle(holder)
		}
	})

	tf := tokenStore(path, nil, time.Now)
	_, err = loadToken(tf)
	var unread *store.NotReadError
	if !errors.As(err, &unread) {
		t.Fatalf("held token file: error = %v, want a *store.NotReadError", err)
	}
	if strings.Contains(err.Error(), path) || strings.Contains(err.Error(), token) {
		t.Error("the error holds the path or the token")
	}

	if err := syscall.CloseHandle(holder); err != nil {
		t.Fatalf("close the holder: %v", err)
	}
	closed = true
	got, err := loadToken(tf)
	if err != nil {
		t.Fatalf("token file after the hold: %v", err)
	}
	if got != token {
		t.Error("the token read after the hold is not the token of the file")
	}
	if data, _ := os.ReadFile(path); !bytes.Equal(data, content) {
		t.Error("the token file changed while it was held")
	}
}
