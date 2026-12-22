//go:build windows

package password

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/bambash/spork/internal/store"
)

// A password file that another program holds with no sharing is not read while
// it is held. Read and ReadOnce answer a *store.NotReadError, and the error holds
// no path. After the handle closes, Read gives the record, and the bytes of the
// file are the same. The wait of Read is real here, and no result depends on its
// length.
func TestAHeldPasswordFileIsReadAfterTheHold(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "password.json")
	r, err := Hash(testPassword, testIterations, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(path, r); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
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

	for _, tt := range []struct {
		name string
		read func(string) (Record, error)
	}{{"Read", Read}, {"ReadOnce", ReadOnce}} {
		_, err := tt.read(path)
		var unread *store.NotReadError
		if !errors.As(err, &unread) {
			t.Fatalf("%s of a held password file: error = %v, want a *store.NotReadError", tt.name, err)
		}
		if strings.Contains(err.Error(), dir) {
			t.Errorf("%s: the error holds the folder: %v", tt.name, err)
		}
	}

	if err := syscall.CloseHandle(holder); err != nil {
		t.Fatalf("close the holder: %v", err)
	}
	closed = true
	got, err := Read(path)
	if err != nil {
		t.Fatalf("password file after the hold: %v", err)
	}
	if !got.Verify(testPassword) {
		t.Error("the record read after the hold does not verify the password")
	}
	if data, _ := os.ReadFile(path); !bytes.Equal(data, content) {
		t.Error("the password file changed while it was held")
	}
}
