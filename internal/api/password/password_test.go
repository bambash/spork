package password

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/bambash/spork/internal/store"
)

const (
	testIterations = 1000
	testPassword   = "an invented test password"
)

// TestReadSaysNotReadApartFromDamaged checks that a file which cannot be read
// is not taken for a damaged one, and that its error holds no path.
func TestReadSaysNotReadApartFromDamaged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	held := &fs.PathError{Op: "open", Path: path, Err: errors.New("the file is in use")}
	tests := []struct {
		name    string
		read    error
		wantNot bool
		wantBad bool
		wantSet bool
	}{
		{name: "held by another program", read: held, wantNot: true},
		{name: "missing between the two steps", read: fs.ErrNotExist, wantSet: true},
		{name: "damaged", read: &store.DecodeError{Path: path, Err: errors.New("invalid character")}, wantBad: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			readJSON := func(string, any) error { return tt.read }
			_, err := read(path, readJSON)
			var unread *store.NotReadError
			if got := errors.As(err, &unread); got != tt.wantNot {
				t.Errorf("NotReadError = %v, want %v: %v", got, tt.wantNot, err)
			}
			if got := errors.Is(err, ErrUnusable); got != tt.wantBad {
				t.Errorf("ErrUnusable = %v, want %v: %v", got, tt.wantBad, err)
			}
			if got := errors.Is(err, ErrNotSet); got != tt.wantSet {
				t.Errorf("ErrNotSet = %v, want %v: %v", got, tt.wantSet, err)
			}
			if tt.wantNot && unread != nil {
				if unread.File != filepath.Join(filepath.Base(filepath.Dir(path)), "password.json") {
					t.Errorf("the file name = %q, want the folder and the base name", unread.File)
				}
				if strings.Contains(err.Error(), path) {
					t.Errorf("the error holds the full path: %v", err)
				}
			}
			if tt.wantBad && strings.Contains(err.Error(), path) {
				t.Errorf("the error of a damaged file holds the full path: %v", err)
			}
		})
	}
}

func TestCheck(t *testing.T) {
	tests := []struct {
		name string
		pw   string
		// says is a part of the message; empty means the password passes.
		says string
	}{
		{"12 ASCII characters pass", "abcdefghijkl", ""},
		{"12 two-byte characters pass", strings.Repeat("ä", 12), ""},
		{"11 characters are too few", "abcdefghijk", "fewer than 12"},
		{"exactly 256 bytes pass", strings.Repeat("a", 256), ""},
		{"257 bytes are too many", strings.Repeat("a", 257), "longer than 256 bytes"},
		{"text that is not UTF-8", "\xff" + "abcdefghijk", "UTF-8"},
		{"a tab inside is a control character", "abcdef\tghijkl", "control character"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Check(tt.pw)
			if tt.says == "" {
				if err != nil {
					t.Fatalf("Check = %v, want nil", err)
				}
				return
			}
			var rule *RuleError
			if !errors.As(err, &rule) {
				t.Fatalf("Check = %v, want a *RuleError", err)
			}
			if !strings.Contains(rule.Message, tt.says) {
				t.Errorf("message %q does not say %q", rule.Message, tt.says)
			}
			if strings.Contains(err.Error(), tt.pw) {
				t.Errorf("the message quotes the password: %q", err.Error())
			}
		})
	}
}

func TestHashAndVerify(t *testing.T) {
	r, err := Hash(testPassword, testIterations, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if r.Version != 1 || r.Algorithm != Algorithm || r.Iterations != testIterations {
		t.Errorf("record = %+v, want version 1, %s, %d iterations", r, Algorithm, testIterations)
	}
	salt, err := base64.RawStdEncoding.DecodeString(r.Salt)
	if err != nil || len(salt) != SaltBytes {
		t.Errorf("salt decodes to %d bytes (%v), want %d", len(salt), err, SaltBytes)
	}
	key, err := base64.RawStdEncoding.DecodeString(r.Hash)
	if err != nil || len(key) != HashBytes {
		t.Errorf("hash decodes to %d bytes (%v), want %d", len(key), err, HashBytes)
	}
	if !r.Verify(testPassword) {
		t.Error("Verify of the password = false, want true")
	}
	if r.Verify(testPassword + "x") {
		t.Error("Verify of another password = true, want false")
	}
	if r.Verify("") {
		t.Error("Verify of the empty text = true, want false")
	}
}

func TestHashTakesTheSaltFromTheRandomSource(t *testing.T) {
	one, err := Hash(testPassword, testIterations, bytes.NewReader(bytes.Repeat([]byte{1}, SaltBytes)))
	if err != nil {
		t.Fatal(err)
	}
	two, err := Hash(testPassword, testIterations, bytes.NewReader(bytes.Repeat([]byte{2}, SaltBytes)))
	if err != nil {
		t.Fatal(err)
	}
	if one.Salt == two.Salt || one.Hash == two.Hash || one.Stamp() == two.Stamp() {
		t.Error("two salts gave the same salt, hash or stamp")
	}
	if _, err := Hash(testPassword, testIterations, iotest.ErrReader(errors.New("no random bytes"))); err == nil {
		t.Error("Hash with a failing random source gave no error")
	}
	for _, n := range []int{0, MaxIterations + 1} {
		if _, err := Hash(testPassword, n, rand.Reader); err == nil {
			t.Errorf("Hash with %d iterations gave no error", n)
		}
	}
}

func TestWriteAndRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password.json")
	r, err := Hash(testPassword, testIterations, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(path, r); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != r {
		t.Errorf("Read = %+v, want %+v", got, r)
	}
	if !IsSet(path) {
		t.Error("IsSet = false after Write, want true")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %o, want %o", info.Mode().Perm(), 0o600)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(testPassword)) {
		t.Error("the password file holds the password")
	}
}

func TestALowerCountStillVerifies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password.json")
	r, err := Hash(testPassword, testIterations, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(path, r); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Iterations != testIterations || got.Iterations >= Iterations {
		t.Errorf("iterations = %d, want %d, lower than %d", got.Iterations, testIterations, Iterations)
	}
	if !got.Verify(testPassword) {
		t.Error("the record with the lower count does not verify")
	}
}

// writeRecord writes text as the password file, with the owner-only mode.
func writeRecord(t *testing.T, path string, text []byte) {
	t.Helper()
	if err := os.WriteFile(path, text, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadFailsClosed(t *testing.T) {
	good, err := Hash(testPassword, testIterations, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	with := func(edit func(*Record)) []byte {
		r := good
		edit(&r)
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	tests := []struct {
		name string
		// write makes the file at path; nil means no file at all.
		write func(t *testing.T, path string)
		// notSet says that the case is a missing file.
		notSet bool
	}{
		{name: "no file", write: nil, notSet: true},
		{name: "not json", write: func(t *testing.T, p string) { writeRecord(t, p, []byte("not json")) }},
		{name: "version 2", write: func(t *testing.T, p string) {
			writeRecord(t, p, with(func(r *Record) { r.Version = 2 }))
		}},
		{name: "algorithm bcrypt", write: func(t *testing.T, p string) {
			writeRecord(t, p, with(func(r *Record) { r.Algorithm = "bcrypt" }))
		}},
		{name: "zero iterations", write: func(t *testing.T, p string) {
			writeRecord(t, p, with(func(r *Record) { r.Iterations = 0 }))
		}},
		{name: "too many iterations", write: func(t *testing.T, p string) {
			writeRecord(t, p, with(func(r *Record) { r.Iterations = MaxIterations + 1 }))
		}},
		{name: "a salt of 8 bytes", write: func(t *testing.T, p string) {
			writeRecord(t, p, with(func(r *Record) {
				r.Salt = base64.RawStdEncoding.EncodeToString(make([]byte, 8))
			}))
		}},
		{name: "a hash with padding", write: func(t *testing.T, p string) {
			writeRecord(t, p, with(func(r *Record) { r.Hash += "=" }))
		}},
		{name: "a folder in the place of the file", write: func(t *testing.T, p string) {
			if err := os.Mkdir(p, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a file of 5000 bytes", write: func(t *testing.T, p string) {
			writeRecord(t, p, bytes.Repeat([]byte("x"), 5000))
		}},
		{name: "a file open to other users", write: func(t *testing.T, p string) {
			if runtime.GOOS == "windows" {
				t.Skip("Windows has no file modes")
			}
			if err := os.WriteFile(p, with(func(*Record) {}), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(p, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "password.json")
			if tt.write != nil {
				tt.write(t, path)
			}
			_, err := Read(path)
			if tt.notSet {
				if !errors.Is(err, ErrNotSet) || !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("Read = %v, want ErrNotSet and fs.ErrNotExist", err)
				}
				return
			}
			if !errors.Is(err, ErrUnusable) {
				t.Errorf("Read = %v, want ErrUnusable", err)
			}
			if IsSet(path) {
				t.Error("IsSet = true for a file that cannot be used")
			}
		})
	}
}

func TestVerifyOfAnInvalidRecordIsFalse(t *testing.T) {
	r, err := Hash(testPassword, testIterations, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r.Algorithm = "bcrypt"
	if r.Verify(testPassword) {
		t.Error("a record with another algorithm verifies the password")
	}
}

func TestDummyFitsNoPassword(t *testing.T) {
	d := Dummy()
	d.Iterations = testIterations
	if d.Verify("anything") {
		t.Error("the dummy record verifies a password")
	}
	if Dummy().Iterations != Iterations {
		t.Errorf("dummy iterations = %d, want %d", Dummy().Iterations, Iterations)
	}
}

func TestClear(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password.json")
	r, err := Hash(testPassword, testIterations, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(path, r); err != nil {
		t.Fatal(err)
	}
	if err := Clear(path); err != nil {
		t.Fatalf("Clear = %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("file after Clear: %v, want it gone", err)
	}
	if err := Clear(path); err != nil {
		t.Errorf("second Clear = %v, want nil", err)
	}
}

func TestStampChangesWithANewPassword(t *testing.T) {
	one, err := Hash(testPassword, testIterations, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	two, err := Hash(testPassword, testIterations, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if one.Stamp() == two.Stamp() {
		t.Error("two records of one password have the same stamp")
	}
	again := one
	if one.Stamp() != again.Stamp() {
		t.Error("one record gives two stamps")
	}
	if len(one.Stamp()) != 32 {
		t.Errorf("stamp %q is %d characters, want 32", one.Stamp(), len(one.Stamp()))
	}
}
