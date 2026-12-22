package gateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bambash/spork/internal/store"
)

// KeyPrefix starts every API key, so that a scanner for leaked secrets can
// find one. The rest is 32 random bytes in unpadded base64url.
const KeyPrefix = "spork_"

// Scope says which routes of the gateway a key reaches.
type Scope string

const (
	// ScopeInference reaches the routes that send a request to a loaded
	// model.
	ScopeInference Scope = "inference"
	// ScopeInferenceModels reaches the inference routes, the model list,
	// and the load of a model on demand.
	ScopeInferenceModels Scope = "inference+models"
)

// The files of the key store in the state folder. Both are owner only.
const (
	keysFileName = "keys.json"
	usedFileName = "keys-used.json"
	keysVersion  = 1
	maxKeyName   = 64
	// usedEvery is how often the last use of a key is written: at most once
	// a minute for each key, so a busy client does not write a file for
	// every request.
	usedEvery = time.Minute
)

// KeyInfo is what Spork shows of a key. It never holds the value.
type KeyInfo struct {
	ID      string
	Name    string
	Scope   Scope
	Created time.Time
	// LastUsed is the zero time for a key that no request has used.
	LastUsed time.Time
}

// KeyVerdict is the result of a check of a key.
type KeyVerdict int

const (
	// KeyNone means that no key exists, so the check has nothing to compare.
	KeyNone KeyVerdict = iota
	// KeyMatched means that a key has the value.
	KeyMatched
	// KeyRefused means that keys exist and none has the value.
	KeyRefused
)

// storedKey is one key in keys.json. Hash is the SHA-256 of Salt followed by
// the value of the key, both in hex. The value itself is not stored.
type storedKey struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Scope   Scope     `json:"scope"`
	Created time.Time `json:"created"`
	Salt    string    `json:"salt"`
	Hash    string    `json:"hash"`
}

type keysFile struct {
	Version int         `json:"version"`
	Keys    []storedKey `json:"keys"`
}

// KeysOptions is what NewKeys needs.
type KeysOptions struct {
	// Dir is the folder of keys.json and keys-used.json: the state folder
	// of the home. It must exist before a key is created.
	Dir string
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Rand gives the random bytes of the IDs, the salts and the values. Nil
	// means crypto/rand.Reader.
	Rand io.Reader
	// Logger takes the warnings. Nil means slog.Default.
	Logger *slog.Logger
}

// Keys is the store of the API keys of the gateway. The daemon and the
// command line each open one on the same folder. Every method looks at the
// modification time and the size of keys.json first and reads the file
// again when either changed, so a key that the command line creates or
// revokes counts at the next request of the daemon. Only the daemon writes
// keys-used.json: the command line reads it and never writes it, so a use
// that waits in its memory is not saved there. Keys is safe for concurrent use.
type Keys struct {
	path string
	now  func() time.Time
	rand io.Reader
	log  *slog.Logger

	// readOnce reads keys.json with one try. Check uses it, because Check
	// holds mu for each request. readWait reads it with the waits of the
	// store. The other methods use it.
	readOnce func(path string, v any) error
	readWait func(path string, v any) error
	// waitUsed reads keys-used.json with the waits of the store, and drops the
	// content. List calls it without mu.
	waitUsed func(path string) error

	mu sync.Mutex
	// loaded says that keys holds the content of the file with the stamp.
	loaded  bool
	modTime time.Time
	size    int64
	keys    []storedKey
	// used holds the last use of each key. The file joins it once it can be
	// read (loadUsed), and a use is kept in memory until then.
	used map[string]time.Time
	// usedFile is the file of the last uses. It is replaced when it is damaged,
	// and it is never written while it cannot be read.
	usedFile *store.File
	// usedOpts are the options of usedFile. readUsedOnce makes a File with them.
	usedOpts store.FileOptions
	// usedWarned says that the log has the warning of a file that cannot be
	// read, so the warning comes once for each time that the file is not read.
	usedWarned bool
	// usedDirty says that used holds a use that the file does not.
	usedDirty bool
	// usedWaited says that List has waited once for the file of the last uses.
	usedWaited bool
}

// NewKeys opens the key store in a folder. It reads nothing yet.
func NewKeys(opts KeysOptions) *Keys {
	k := &Keys{
		path:     filepath.Join(opts.Dir, keysFileName),
		now:      opts.Now,
		rand:     opts.Rand,
		log:      opts.Logger,
		readOnce: store.ReadJSONOnce,
		readWait: store.ReadJSON,
		waitUsed: func(path string) error { _, err := store.ReadFile(path); return err },
		used:     map[string]time.Time{},
	}
	if k.now == nil {
		k.now = time.Now
	}
	if k.rand == nil {
		k.rand = rand.Reader
	}
	if k.log == nil {
		k.log = slog.Default()
	}
	k.usedOpts = store.FileOptions{Damaged: store.ReplaceDamaged, Now: k.now}
	k.usedFile = store.NewFile(filepath.Join(opts.Dir, usedFileName), k.usedOpts)
	return k
}

// IsLANHost reports whether a gateway host is an address that other
// machines can reach: an IP address that is not loopback. A text that is
// not an IP address gives false; the config rules refuse it.
func IsLANHost(host string) bool {
	addr, err := netip.ParseAddr(host)
	return err == nil && !addr.Unmap().IsLoopback()
}

// Count returns the number of keys.
func (k *Keys) Count() (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.refresh(k.readWait); err != nil {
		return 0, err
	}
	return len(k.keys), nil
}

// List returns the keys in the order of their creation.
func (k *Keys) List() ([]KeyInfo, error) {
	k.waitForUsed()
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.refresh(k.readWait); err != nil {
		return nil, err
	}
	k.loadUsed()
	out := make([]KeyInfo, 0, len(k.keys))
	for _, s := range k.keys {
		out = append(out, k.infoOf(s))
	}
	return out, nil
}

// Check finds the key whose value is value, and notes its use. It hashes
// the value with the salt of every key and compares in constant time, and
// it does not stop at the first match, so the time does not say which key
// matched.
// Check makes one try to read keys.json, and it does not wait: it runs for
// each request and holds mu. While the file cannot be read, Check gives the
// error and no verdict, so the old keys are not used. A revoked key then does
// not work.
func (k *Keys) Check(value string) (KeyInfo, KeyVerdict, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.refresh(k.readOnce); err != nil {
		return KeyInfo{}, KeyRefused, err
	}
	if len(k.keys) == 0 {
		return KeyInfo{}, KeyNone, nil
	}
	found := -1
	for i := range k.keys {
		if k.keys[i].matches(value) && found < 0 {
			found = i
		}
	}
	if found < 0 {
		return KeyInfo{}, KeyRefused, nil
	}
	s := k.keys[found]
	k.touch(s.ID)
	return k.infoOf(s), KeyMatched, nil
}

// Create makes a key and returns it with its value. The value is in this
// answer only: Spork keeps a salted hash of it. An empty scope means
// ScopeInference. A bad name or scope is an *Error with the code
// key_name_invalid or key_scope_invalid.
func (k *Keys) Create(name string, scope Scope) (KeyInfo, string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxKeyName || strings.ContainsFunc(name, unicode.IsControl) {
		return KeyInfo{}, "", &Error{Code: CodeKeyNameInvalid,
			Message: "The name of a key must have 1 to 64 characters and no control characters."}
	}
	if scope == "" {
		scope = ScopeInference
	}
	if scope != ScopeInference && scope != ScopeInferenceModels {
		return KeyInfo{}, "", &Error{Code: CodeKeyScopeInvalid,
			Message: "The scope of a key must be inference or inference+models."}
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.refresh(k.readWait); err != nil {
		return KeyInfo{}, "", err
	}
	id, err := k.newID()
	if err != nil {
		return KeyInfo{}, "", err
	}
	secret, err := k.random(32)
	if err != nil {
		return KeyInfo{}, "", err
	}
	salt, err := k.random(16)
	if err != nil {
		return KeyInfo{}, "", err
	}
	value := KeyPrefix + base64.RawURLEncoding.EncodeToString(secret)
	sum := hashOf(salt, value)
	s := storedKey{
		ID: id, Name: name, Scope: scope, Created: k.now().UTC(),
		Salt: hex.EncodeToString(salt), Hash: hex.EncodeToString(sum[:]),
	}
	if err := k.save(append(slices.Clone(k.keys), s)); err != nil {
		return KeyInfo{}, "", err
	}
	return k.infoOf(s), value, nil
}

// Revoke removes a key. Requests with it are refused from the next check
// on. With keepLast, the last key is not removed: the gateway host is then
// an address that other machines can reach, which needs a key. An unknown
// ID is an *Error with the code key_not_found; the last key with keepLast
// is one with the code key_last_on_lan.
func (k *Keys) Revoke(id string, keepLast bool) (KeyInfo, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.refresh(k.readWait); err != nil {
		return KeyInfo{}, err
	}
	i := slices.IndexFunc(k.keys, func(s storedKey) bool { return s.ID == id })
	if i < 0 {
		return KeyInfo{}, &Error{Code: CodeKeyNotFound,
			Message: "No API key has this ID. List the keys to see their IDs."}
	}
	if keepLast && len(k.keys) == 1 {
		return KeyInfo{}, &Error{Code: CodeKeyLastOnLAN,
			Message: "This is the last API key, and the gateway address is one that other machines can reach, which needs a key. " +
				"Set the gateway to this machine only first, or create another key."}
	}
	gone := k.keys[i]
	if err := k.save(slices.Delete(slices.Clone(k.keys), i, i+1)); err != nil {
		return KeyInfo{}, err
	}
	return k.infoOf(gone), nil
}

// refresh reads keys.json again when its modification time or its size
// changed since the last read. A file that does not exist holds no key. read
// reads the file. When the read fails, the keys in memory stay as they are,
// and the next call reads again. mu is held.
func (k *Keys) refresh(read func(path string, v any) error) error {
	info, err := os.Stat(k.path)
	if errors.Is(err, fs.ErrNotExist) {
		k.keys, k.loaded, k.modTime, k.size = nil, true, time.Time{}, -1
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the key file: %w", err)
	}
	if k.loaded && info.ModTime().Equal(k.modTime) && info.Size() == k.size {
		return nil
	}
	var f keysFile
	if err := read(k.path, &f); err != nil {
		return fmt.Errorf("read the key file: %w", err)
	}
	if f.Version != keysVersion {
		return fmt.Errorf("read the key file: version %d is not known", f.Version)
	}
	k.keys, k.loaded, k.modTime, k.size = f.Keys, true, info.ModTime(), info.Size()
	return nil
}

// save writes the keys. The next method call reads the file back, so the
// stamp is always the one of the content in memory. mu is held.
func (k *Keys) save(keys []storedKey) error {
	if keys == nil {
		keys = []storedKey{}
	}
	if err := store.WriteSecretJSON(k.path, keysFile{Version: keysVersion, Keys: keys}); err != nil {
		return fmt.Errorf("save the key file: %w", err)
	}
	k.keys, k.loaded = keys, false
	return nil
}

// waitForUsed waits once, for about one second, for a file of the last uses
// that another program holds. It holds no lock during the wait, so a request
// does not wait. The read that counts is the one of loadUsed.
func (k *Keys) waitForUsed() {
	k.mu.Lock()
	wait := !k.usedWaited && k.usedFile.Unread() != nil
	k.usedWaited = true
	k.mu.Unlock()
	if wait {
		_ = k.waitUsed(k.usedFile.Path())
	}
}

// loadUsed joins keys-used.json into the last uses in memory, once the file can
// be read. It makes one try, and it does not wait for a file that another
// program holds: the key check holds mu, so a wait here would hold every
// request. Each key keeps the later of its two times. A file that cannot be
// read leaves the memory as it is, and the next call tries again. A use that
// waited is saved at the first read that settles the file. mu is held.
func (k *Keys) loadUsed() {
	if k.usedFile.Unread() == nil {
		return
	}
	settled, err := k.usedFile.Retry(k.joinUsed)
	k.logUsedRead(err)
	if settled && k.usedDirty {
		if err := k.saveUsed(); usedSaveFailed(err) {
			k.log.Warn("the last use of the API keys could not be saved",
				"file", k.usedFile.Name(), "error", pathless(err).Error())
		}
	}
}

// logUsedRead logs the state of the file of the last uses after a read. A file
// that cannot be read warns once for each time that it is not read. A damaged
// file warns. mu is held.
func (k *Keys) logUsedRead(err error) {
	var unread *store.NotReadError
	if errors.As(err, &unread) {
		if !k.usedWarned {
			k.usedWarned = true
			k.log.Warn("the last use of the API keys cannot be read, so Spork changes nothing in the file until it can",
				"file", k.usedFile.Name(), "error", unread.Err.Error())
		}
		return
	}
	k.usedWarned = false
	var damaged *store.DamagedError
	if errors.As(err, &damaged) {
		k.log.Warn("the last use of the API keys is damaged, so the next save replaces it",
			"file", k.usedFile.Name(), "error", damaged.Err.Error())
	}
}

// readUsedOnce makes one read of the file of the last uses, with no wait. Retry
// would skip the read when its last try is under a second old, so Flush uses a
// new File for it: that File has made no try, so the read happens. The new File
// replaces usedFile, and its content is joined or its error is kept, as the
// read of usedFile would keep them. mu is held.
func (k *Keys) readUsedOnce() error {
	f := store.NewFile(k.usedFile.Path(), k.usedOpts)
	_, err := f.Retry(k.joinUsed)
	k.usedFile = f
	return err
}

// saveUsed writes the last uses of the keys that exist. A file that is not
// read is not written, and the uses keep waiting. mu is held.
func (k *Keys) saveUsed() error {
	kept := make(map[string]time.Time, len(k.keys))
	for _, s := range k.keys {
		if t, ok := k.used[s.ID]; ok {
			kept[s.ID] = t
		}
	}
	k.used = kept
	if err := k.usedFile.Save(func(path string) error { return store.WriteJSON(path, kept, 0o600) }); err != nil {
		return err
	}
	k.usedDirty = false
	return nil
}

// usedSaveFailed reports whether a save of the last uses failed for a reason
// other than a file that cannot be read. That case waits for the next read.
func usedSaveFailed(err error) bool {
	var unread *store.NotReadError
	return err != nil && !errors.As(err, &unread)
}

// pathless returns the innermost cause of a failed write. The wrapping errors of
// the store name the path of the file, so a log line or an error that keeps
// them would hold the folder of the home.
func pathless(err error) error {
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return err
		}
		err = next
	}
}

// joinUsed adds the last uses of the file to the memory: each key keeps the
// later of its two times. It runs under the lock of the file, and the caller
// holds mu. A file that does not decode returns its error.
func (k *Keys) joinUsed(data []byte) error {
	var used map[string]time.Time
	if err := json.Unmarshal(data, &used); err != nil {
		return fmt.Errorf("read the last use of the API keys: %w", err)
	}
	for id, at := range used {
		if old, ok := k.used[id]; !ok || at.After(old) {
			k.used[id] = at
		}
	}
	return nil
}

// touch notes the use of a key, and writes it at most once a minute for
// each key. It keeps only the IDs of keys that exist. A file that cannot be
// read is not written: the use stays in memory, is marked dirty, and is saved
// at the first read that settles the file. mu is held.
func (k *Keys) touch(id string) {
	k.loadUsed()
	now := k.now().UTC()
	if last, ok := k.used[id]; ok && now.Sub(last) < usedEvery {
		return
	}
	k.used[id] = now
	k.usedDirty = true
	if err := k.saveUsed(); usedSaveFailed(err) {
		k.log.Warn("the last use of an API key could not be saved", "key", id, "error", pathless(err).Error())
	}
}

// Flush writes the last uses that wait in memory. The daemon calls it at its
// stop, after the gateway takes no more requests. It waits about one second
// for a file that another program holds, or makes one try when ctx has ended.
// It holds the lock of the key check for that time. A file that cannot be read
// stays as it is: Flush logs that the waiting uses are lost and returns nil. A
// write that fails is an error without a path.
func (k *Keys) Flush(ctx context.Context) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.usedDirty {
		return nil
	}
	if k.usedFile.Unread() != nil {
		var err error
		if ctx.Err() == nil {
			err = k.usedFile.Read(k.joinUsed)
		} else {
			err = k.readUsedOnce()
		}
		k.logUsedRead(err)
	}
	err := k.saveUsed()
	var unread *store.NotReadError
	if errors.As(err, &unread) {
		k.log.Warn("the daemon stops and cannot read the last use of the API keys, so the uses that waited are lost",
			"file", k.usedFile.Name(), "error", unread.Err.Error())
		return nil
	}
	if err != nil {
		return fmt.Errorf("save the last use of the API keys: %w", pathless(err))
	}
	return nil
}

func (k *Keys) infoOf(s storedKey) KeyInfo {
	info := KeyInfo{ID: s.ID, Name: s.Name, Scope: s.Scope, Created: s.Created}
	if k.used != nil {
		info.LastUsed = k.used[s.ID]
	}
	return info
}

// newID returns an ID that no key has. mu is held.
func (k *Keys) newID() (string, error) {
	for range 5 {
		b, err := k.random(6)
		if err != nil {
			return "", err
		}
		id := hex.EncodeToString(b)
		if !slices.ContainsFunc(k.keys, func(s storedKey) bool { return s.ID == id }) {
			return id, nil
		}
	}
	return "", errors.New("make a key ID: every try gave an ID that exists")
}

func (k *Keys) random(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(k.rand, b); err != nil {
		return nil, fmt.Errorf("read random bytes for a key: %w", err)
	}
	return b, nil
}

// matches reports whether value is the key. A stored key that is damaged
// matches nothing.
func (s storedKey) matches(value string) bool {
	salt, err := hex.DecodeString(s.Salt)
	if err != nil {
		return false
	}
	want, err := hex.DecodeString(s.Hash)
	if err != nil || len(want) != sha256.Size {
		return false
	}
	got := hashOf(salt, value)
	return subtle.ConstantTimeCompare(got[:], want) == 1
}

// hashOf is the SHA-256 of the salt followed by the value. A key holds 256
// random bits, so a fast hash is enough: no guess of the input is feasible
// at any speed of the hash.
func hashOf(salt []byte, value string) [sha256.Size]byte {
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte(value))
	var out [sha256.Size]byte
	copy(out[:], h.Sum(nil))
	return out
}
