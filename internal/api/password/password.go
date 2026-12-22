// Package password keeps the workbench password: the rules for a new
// password, the record of the password file, and the check of a password
// against that record.
//
// The file holds a PBKDF2-HMAC-SHA-256 key of the password with a random
// salt, never the password. The record names the algorithm and the
// iteration count, so a later Spork can raise the count and still check a
// record that an older Spork wrote.
//
// No function of this package puts a password into an error, and no type
// holds one.
package password

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bambash/spork/internal/store"
)

const (
	// Algorithm names the hash of a record.
	Algorithm = "pbkdf2-sha256"
	// Iterations is the iteration count of a new record: the count that
	// OWASP names for PBKDF2-HMAC-SHA-256.
	Iterations = 600_000
	// MaxIterations is the largest count that Read takes, so that a damaged
	// file cannot make one check run for minutes.
	MaxIterations = 10_000_000
	// MinLength is the least number of characters of a new password.
	MinLength = 12
	// MaxBytes is the largest number of bytes of a password, new or tried.
	MaxBytes = 256
	// SaltBytes is the size of the salt.
	SaltBytes = 16
	// HashBytes is the size of the key that the record holds.
	HashBytes = 32

	// fileVersion is the version of the form of the record.
	fileVersion = 1
	// maxFile is more than a record ever holds.
	maxFile = 4096
	// stampPrefix is a part of the stamp, so a stamp is no other hash.
	stampPrefix = "spork-password-stamp-v1\n"
)

// ErrNotSet is the error of Read when there is no password file.
var ErrNotSet = errors.New("no workbench password is set")

// ErrUnusable marks a password file that exists and cannot be used. Spork
// then treats the password as not set: no sign-in with a password, and no
// listener on the network.
var ErrUnusable = errors.New("the workbench password file is not usable")

// RuleError is a new password that the rules refuse. Its message is for
// people. It says which rule, and it never quotes the password.
type RuleError struct {
	// Message is one or two whole sentences.
	Message string
}

// Error returns the message.
func (e *RuleError) Error() string { return e.Message }

// Check returns a *RuleError when a new password breaks a rule, and nil
// otherwise. The rules: valid UTF-8, at most MaxBytes bytes, at least
// MinLength characters, and no control character such as a tab or a line
// break.
func Check(pw string) error {
	switch {
	case !utf8.ValidString(pw):
		return &RuleError{Message: "The password is not valid UTF-8 text."}
	case len(pw) > MaxBytes:
		return &RuleError{Message: fmt.Sprintf("The password is longer than %d bytes. Use a shorter one.", MaxBytes)}
	case utf8.RuneCountInString(pw) < MinLength:
		return &RuleError{Message: fmt.Sprintf("The password has fewer than %d characters. Use at least %d.", MinLength, MinLength)}
	case strings.ContainsFunc(pw, unicode.IsControl):
		return &RuleError{Message: "The password holds a control character, such as a tab or a line break. Use letters, digits, spaces and punctuation."}
	}
	return nil
}

// Record is the content of the password file.
type Record struct {
	// Version is the version of the form of the record.
	Version int `json:"version"`
	// Algorithm is the hash: Algorithm.
	Algorithm string `json:"algorithm"`
	// Iterations is the iteration count of the hash.
	Iterations int `json:"iterations"`
	// Salt is SaltBytes random bytes in base64 without padding.
	Salt string `json:"salt"`
	// Hash is the key of HashBytes bytes in base64 without padding.
	Hash string `json:"hash"`
}

// Hash makes the record of a password with a new salt from random and the
// given iteration count. Spork passes Iterations; a test passes a small
// count.
func Hash(pw string, iterations int, random io.Reader) (Record, error) {
	if iterations < 1 || iterations > MaxIterations {
		return Record{}, fmt.Errorf("hash the password: the iteration count %d is not from 1 to %d", iterations, MaxIterations)
	}
	salt := make([]byte, SaltBytes)
	if _, err := io.ReadFull(random, salt); err != nil {
		return Record{}, fmt.Errorf("make the salt of the password: %w", err)
	}
	key, err := pbkdf2.Key(sha256.New, pw, salt, iterations, HashBytes)
	if err != nil {
		return Record{}, fmt.Errorf("hash the password: %w", err)
	}
	return Record{
		Version:    fileVersion,
		Algorithm:  Algorithm,
		Iterations: iterations,
		Salt:       base64.RawStdEncoding.EncodeToString(salt),
		Hash:       base64.RawStdEncoding.EncodeToString(key),
	}, nil
}

// Dummy returns a record that no password fits: its salt and its key are
// zero bytes. A sign-in while no password is set is checked against it, so
// it takes the time of a sign-in with a password.
func Dummy() Record {
	return Record{
		Version:    fileVersion,
		Algorithm:  Algorithm,
		Iterations: Iterations,
		Salt:       base64.RawStdEncoding.EncodeToString(make([]byte, SaltBytes)),
		Hash:       base64.RawStdEncoding.EncodeToString(make([]byte, HashBytes)),
	}
}

// Verify reports whether candidate is the password of the record. It runs
// the whole hash whether the password is right or not, and compares in
// constant time. A record that is not valid fits no password.
func (r Record) Verify(candidate string) bool {
	salt, want, ok := r.decoded()
	if !ok {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, candidate, salt, r.Iterations, HashBytes)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// Stamp names the record: the first 16 bytes of SHA-256 over a prefix, the
// salt and the key, in hex. A new password has a new salt, so a new stamp.
// The stamp does not let anybody check a password: that needs the salt.
func (r Record) Stamp() string {
	sum := sha256.Sum256([]byte(stampPrefix + r.Salt + "\n" + r.Hash))
	return hex.EncodeToString(sum[:16])
}

// decoded returns the salt and the key of a valid record. ok is false for a
// record that this package did not write.
func (r Record) decoded() (salt, key []byte, ok bool) {
	if r.Version != fileVersion || r.Algorithm != Algorithm || r.Iterations < 1 || r.Iterations > MaxIterations {
		return nil, nil, false
	}
	salt, saltOK := decode(r.Salt, SaltBytes)
	key, keyOK := decode(r.Hash, HashBytes)
	return salt, key, saltOK && keyOK
}

// decode reads base64 without padding that must hold exactly size bytes.
func decode(text string, size int) ([]byte, bool) {
	if len(text) != base64.RawStdEncoding.EncodedLen(size) {
		return nil, false
	}
	raw, err := base64.RawStdEncoding.Strict().DecodeString(text)
	if err != nil || len(raw) != size {
		return nil, false
	}
	return raw, true
}

// Read reads the password file. The error wraps ErrNotSet when there is no
// file, and ErrUnusable when the file is not a valid record, is too large,
// is not a file, or is open to other users of the machine.
//
// A file that exists and cannot be read, because another program holds it or
// the account has no right to it, is a *store.NotReadError. Its password is
// unknown, so a caller must not take that for no password. Read waits about
// one second for a held file. Use ReadOnce where a wait is not allowed.
func Read(path string) (Record, error) { return read(path, store.ReadJSON) }

// ReadOnce is Read with one try: it does not wait for a file that another
// program holds. The errors are the same.
func ReadOnce(path string) (Record, error) { return read(path, store.ReadJSONOnce) }

// read is Read with the reader of the record file. A test gives a reader
// that fails.
func read(path string, readJSON func(string, any) error) (Record, error) {
	// Lstat does not follow a link: a link in the place of the file is not a
	// file of Spork.
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Record{}, fmt.Errorf("%w: %w", ErrNotSet, fs.ErrNotExist)
	}
	if err != nil {
		return Record{}, notRead(path, err)
	}
	if !info.Mode().IsRegular() {
		return Record{}, fmt.Errorf("%w: it is not a file", ErrUnusable)
	}
	// Windows has no file modes. There the file has the owner-only access
	// list that store gave it when it was made.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return Record{}, fmt.Errorf("%w: other users of the machine can read or change it (mode %o)", ErrUnusable, info.Mode().Perm())
	}
	if info.Size() > maxFile {
		return Record{}, fmt.Errorf("%w: it is larger than a password record", ErrUnusable)
	}
	var r Record
	if err := readJSON(path, &r); err != nil {
		// The file was removed between the two steps: it is not set.
		if errors.Is(err, fs.ErrNotExist) {
			return Record{}, fmt.Errorf("%w: %w", ErrNotSet, fs.ErrNotExist)
		}
		var decode *store.DecodeError
		if errors.As(err, &decode) {
			// The cause of the decoder holds no path. The error of the
			// decoder names the file, so it is left out.
			return Record{}, fmt.Errorf("%w: %w", ErrUnusable, decode.Err)
		}
		return Record{}, notRead(path, err)
	}
	if _, _, ok := r.decoded(); !ok {
		return Record{}, fmt.Errorf("%w: it does not hold a record that this Spork reads", ErrUnusable)
	}
	return r, nil
}

// notRead returns the error of a file that exists and was not read. File is
// the folder and the base name of the file, such as run\password.json. Err is
// the cause of the system, without its path.
func notRead(path string, err error) *store.NotReadError {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	return &store.NotReadError{
		File: filepath.Join(filepath.Base(filepath.Dir(path)), filepath.Base(path)),
		Err:  err,
	}
}

// IsSet reports whether the file holds a valid record. A file that cannot
// be used counts as no password.
func IsSet(path string) bool {
	_, err := Read(path)
	return err == nil
}

// Write writes the record to the password file, through a temporary file and
// with the access of the owner only, in place of any old file.
func Write(path string, r Record) error {
	if _, _, ok := r.decoded(); !ok {
		return errors.New("write the workbench password file: the record is not valid")
	}
	if err := store.WriteSecretJSON(path, r); err != nil {
		return fmt.Errorf("write the workbench password file: %w", err)
	}
	return nil
}

// Clear removes the password file. A file that is not there is no error.
func Clear(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("clear the workbench password: %w", err)
	}
	return nil
}
