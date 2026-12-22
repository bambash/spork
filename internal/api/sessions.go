package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bambash/spork/internal/api/proof"
	"github.com/bambash/spork/internal/store"
)

const (
	// sessionIdleLife is the time for which a session stays valid after its
	// last use.
	sessionIdleLife = 30 * 24 * time.Hour
	// sessionMaxLife is the longest time for which a session stays valid
	// after it was made, however often it is used.
	sessionMaxLife = 90 * 24 * time.Hour
	// maxSessions is the largest number of sessions. One more ends the
	// session whose last use is the oldest.
	maxSessions = 16
	// maxNetworkSessions is the largest number of sessions of the network. A
	// sign-in from the network then ends the least recently used session of
	// the network, so it never ends a session of this machine.
	maxNetworkSessions = 8
	// sessionSaveInterval is the shortest time between two saves of the last
	// use of one session. Without it every request of a workbench would
	// write the session file.
	sessionSaveInterval = time.Hour

	// sessionsFileVersion is the version of the form of the session file.
	sessionsFileVersion = 1
	// maxSessionsFile is more than a session file ever holds.
	maxSessionsFile = 64 << 10
)

// sessionID names one session inside the daemon and in the ping route. It is
// the public ID of the session: a hash of the digest of the session token. It
// cannot sign anybody in, and it cannot answer a challenge.
type sessionID string

// sessionEntry is one session of a workbench.
//
// The digest of the session token is the secret of the session proof and of
// the access key: who has it can answer a challenge as the daemon does, and
// can make a credential. So the digest and the keys that come from it are
// held by functions and are in no field, as the secrets of the authenticator
// are.
type sessionEntry struct {
	id sessionID
	// admits reports whether signature is the access signature of the
	// session for the run challenge and the host. It compares in constant
	// time.
	admits func(run, host, signature string) bool
	// digestHex returns the digest of the session token in hex, for the
	// session file.
	digestHex func() string
	// prove answers a challenge of the ping route for this session.
	prove    func(challenge, host string) (proof string, ok bool)
	created  time.Time
	lastUsed time.Time
	// saved is the last use that a save wrote or tried to write. A save that
	// fails is not tried again for every request.
	saved time.Time
	// network says that the session was made by a request from another
	// machine. Such a session cannot change the workbench address or the
	// password.
	network bool
	// tls says that the session was made by a request over TLS.
	tls bool
	// stamp is the stamp of the workbench password when a session of the
	// network was made. Setting or clearing the password changes the stamp,
	// and that ends the session. It is empty for a session of this machine.
	stamp string
}

// newSessionEntry builds the session whose token has the given digest.
func newSessionEntry(digest [sha256.Size]byte, created, lastUsed time.Time) (sessionEntry, error) {
	key, err := proof.SessionKey(digest)
	if err != nil {
		return sessionEntry{}, err
	}
	access, err := proof.AccessKey(digest)
	if err != nil {
		return sessionEntry{}, err
	}
	return sessionEntry{
		id:        sessionID(proof.SessionID(digest)),
		admits:    access.Check,
		digestHex: func() string { return hex.EncodeToString(digest[:]) },
		prove:     key.Prove,
		created:   created,
		lastUsed:  lastUsed,
	}, nil
}

// expires returns the time at which the session ends when nothing uses it:
// sessionIdleLife after its last use, and at the latest sessionMaxLife after
// it was made.
func (e *sessionEntry) expires() time.Time {
	idle, limit := e.lastUsed.Add(sessionIdleLife), e.created.Add(sessionMaxLife)
	if idle.Before(limit) {
		return idle
	}
	return limit
}

// over reports whether the session has ended for good at the time now: its
// time ran out, or it was made from another machine under another password
// than the one that is set now. A change of the password by the command line
// ends the sessions of the network this way too.
//
// A password file that cannot be read ends no session: its stamp is unknown,
// so a session of the network is kept until the file can be read again.
func (e *sessionEntry) over(now time.Time, stamp passwordStamp) bool {
	return !now.Before(e.expires()) || (e.network && stamp.unread == nil && e.stamp != stamp.value)
}

// waits reports whether the session of another machine opens nothing for now,
// because the password file cannot be read. Such a session is kept, and it
// comes back when the file can be read.
func (e *sessionEntry) waits(stamp passwordStamp) bool {
	return e.network && stamp.unread != nil
}

// sessionFile is the content of the session file.
type sessionFile struct {
	Version  int             `json:"version"`
	Sessions []sessionRecord `json:"sessions"`
}

// sessionRecord is one session in the session file.
type sessionRecord struct {
	// Digest is the SHA-256 digest of the session token, in hex.
	Digest     string    `json:"digest"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
	// ExpiresAt is the time at which the session ends when nothing uses it.
	ExpiresAt time.Time `json:"expires_at"`
	// Network says that the session was made from another machine.
	Network bool `json:"network,omitempty"`
	// TLS says that the session was made over TLS.
	TLS bool `json:"tls,omitempty"`
	// PasswordStamp is the stamp of the workbench password when a session of
	// the network was made.
	PasswordStamp string `json:"password_stamp,omitempty"`
}

// sessionList holds the sessions of the workbenches and keeps them in the
// session file, so a session survives a restart of the daemon.
//
// It holds no session token. A token is 32 random bytes that only the
// workbench keeps, and the list holds the SHA-256 digest of each one. So
// the memory of the daemon and the session file hold no token.
//
// The digest is the secret of the session proof and of the access key. So
// the session file lets its holder make a credential for each run of the
// daemon, as the workbench does, and answer the session proof of the ping
// route. That is accepted: the file sits beside the admin token file under
// the same access rules, and whoever can read the admin token can do
// everything.
type sessionList struct {
	// path is the session file. The checks of the file read its Lstat.
	path string
	// file is the session file as a store file. It replaces a damaged file,
	// and it refuses a save while the file was not read: the sessions then
	// stay in memory, and they join the file when it can be read.
	file *store.File
	now  func() time.Time
	rand io.Reader
	log  *slog.Logger
	// run is the run challenge of this daemon. It is made once at start,
	// kept in memory only, and given to a caller only with a session proof.
	run string
	// stamp returns the stamp of the workbench password that is set now. Its
	// value is empty when no password is set, and its unread error is set when
	// the password file cannot be read. Nil means that no password is set.
	stamp func() passwordStamp

	// saveMu puts the writes of the session file in one order, and the read
	// of it that readAgain makes. A goroutine takes it before mu, and never
	// the other way round.
	saveMu sync.Mutex
	mu     sync.Mutex
	list   []sessionEntry
	// dropFile says that the sessions of the file must not join the list: an
	// endAll could not replace the file while it was not read, or the file is
	// not trusted. It is guarded by mu.
	dropFile bool
	// settled is set once the file counts as read, and the list holds its
	// sessions. A request that sees it does not take the lock of the file.
	settled atomic.Bool
	// beforeWrite is called before each write of the file, under the lock of
	// the file. A test holds a write or fails it here. Nil in use.
	beforeWrite func() error
	// settledHook is called under the lock of the file, after the sessions of
	// the file have joined the list. A test holds a request here. Nil in use.
	settledHook func()
	// untrustedTried is the time of the last try to replace a file that the
	// checks do not trust. It is guarded by saveMu.
	untrustedTried time.Time
}

// storeSeams are the seams of the session file and of the setup file that a
// test uses: a read that fails, and a write that is held or fails. The zero
// value is the system.
type storeSeams struct {
	read func(path string) ([]byte, error)
	// readToken reads the admin token file, at the start and at each check
	// of a request. A test fails it. Nil in use.
	readToken   func(path string) ([]byte, error)
	beforeWrite func() error
}

// loadSessions reads the session file, or starts an empty list.
//
// When endAll is not empty, it is the reason why every session of an earlier
// daemon must end. The list then starts empty and the session file is
// replaced. When the file can be neither replaced nor removed, the error is
// not nil: a later daemon would read the old sessions from it.
//
// A session file that cannot be used is replaced by an empty list, and every
// workbench has to sign in again. That is the case for a file that is not
// readable JSON of the known version, and for a file that other users of
// the machine can read or write.
func loadSessions(path, endAll string, now func() time.Time, random io.Reader, log *slog.Logger, seams storeSeams) (*sessionList, error) {
	l := &sessionList{path: path, now: now, rand: random, log: log, beforeWrite: seams.beforeWrite}
	l.file = store.NewFile(path, store.FileOptions{Damaged: store.ReplaceDamaged, MaxBytes: maxSessionsFile, Now: now, ReadFile: seams.read})
	if endAll != "" {
		// A home without a session file has no session to end.
		if _, err := os.Lstat(path); err == nil {
			log.Info("Spork ends every session of the workbench", slog.String("reason", endAll))
		}
		if err := l.replaceFile(true); err != nil {
			return nil, err
		}
		return l, nil
	}

	// A file that is not a regular file, that other users can read or write,
	// or that is too large is not trusted. It is replaced without a read.
	if reason := untrustedSessionFile(path); reason != nil {
		log.Warn("the session file is not usable, so Spork starts an empty list of sessions; every workbench has to sign in again",
			slog.String("reason", reason.Error()))
		// The sessions of the file never join the list. The replace is tried
		// again at each request until it works.
		l.dropFile = true
		if err := l.save(true); err != nil {
			log.Warn("the empty list of sessions could not be saved", slog.String("error", err.Error()))
			return l, nil
		}
		l.dropFile = false
		return l, nil
	}

	var list []sessionEntry
	var ended int
	err := l.file.Read(func(data []byte) error {
		var err error
		list, ended, err = decodeSessions(data, now())
		return err
	})
	switch {
	case err == nil:
		l.list = list
		if ended > 0 {
			// The workbench of another device signs in again over HTTPS.
			log.Info("Spork ends the sessions of other devices that signed in over plain HTTP; those devices sign in again over HTTPS",
				slog.Int("count", ended))
		}
	case errors.Is(err, fs.ErrNotExist):
		// A daemon that had no session yet has no session file.
	case isUnread(err):
		// The file is kept. New sign-ins work, and the sessions of the file
		// join the list when the file can be read.
		log.Warn("the session file cannot be read, so Spork starts with no sessions; new sign-ins work, and the sessions of the file return when it can be read",
			slog.String("reason", err.Error()))
	default:
		log.Warn("the session file is not usable, so Spork starts an empty list of sessions; every workbench has to sign in again",
			slog.String("reason", err.Error()))
		// The file stays as it is when the save fails. It is not usable
		// then either.
		if err := l.save(false); err != nil {
			log.Warn("the empty list of sessions could not be saved", slog.String("error", err.Error()))
		}
	}
	l.settled.Store(l.file.Unread() == nil)
	return l, nil
}

// isUnread reports whether err says that a file exists and was not read.
func isUnread(err error) bool {
	var unread *store.NotReadError
	return errors.As(err, &unread)
}

// ignoreUnread returns nil for the error of a save that the file refused
// because it was not read. Such a save changes nothing, and the start logged
// the file. Any other error is returned as it is.
func ignoreUnread(err error) error {
	if isUnread(err) {
		return nil
	}
	return err
}

// replaceFile writes the list over the session file, whatever the state of the
// file. When that fails and removeOK is true, it removes the file: a daemon
// without a session file has no session.
func (l *sessionList) replaceFile(removeOK bool) error {
	saveErr := l.save(true)
	if saveErr == nil {
		return nil
	}
	if removeOK {
		if err := os.Remove(l.path); err == nil || errors.Is(err, fs.ErrNotExist) {
			return nil
		}
	}
	return fmt.Errorf("end every session: %w", saveErr)
}

// untrustedSessionFile returns why the session file must not be read, or nil.
// A file that is not regular, that other users of the machine can read or
// change, or that is larger than a list of sessions is not trusted. A missing
// file, and an Lstat error of another kind, are left to the read.
func untrustedSessionFile(path string) error {
	info, ok := lstatSessionFile(path)
	if !ok {
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("read the session file: %s is not a file", path)
	}
	// Windows has no file modes. There the file has the access rules of its
	// folder.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("read the session file: other users of the machine can read or change it (mode %o)", info.Mode().Perm())
	}
	if info.Size() > maxSessionsFile {
		return errors.New("read the session file: it is larger than a list of sessions")
	}
	return nil
}

// lstatSessionFile returns the Lstat of the session file, and false when the
// Lstat fails. Lstat does not follow a link: a link in the place of the file
// is not a file of this daemon.
func lstatSessionFile(path string) (fs.FileInfo, bool) {
	info, err := os.Lstat(path)
	return info, err == nil
}

// decodeSessions decodes the content of the session file. It returns the
// sessions that are still valid at the time now, and how many sessions of
// other machines made over plain HTTP it ended. The errors name no digest and
// no token.
func decodeSessions(data []byte, now time.Time) (list []sessionEntry, ended int, err error) {
	var file sessionFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, 0, fmt.Errorf("read the session file: %w", err)
	}
	if file.Version != sessionsFileVersion {
		return nil, 0, fmt.Errorf("read the session file: it has the version %d, and this Spork reads the version %d", file.Version, sessionsFileVersion)
	}

	list = make([]sessionEntry, 0, len(file.Sessions))
	for i, record := range file.Sessions {
		entry, ok := record.entry()
		if !ok {
			return nil, 0, fmt.Errorf("read the session file: the entry %d is not a session", i+1)
		}
		// Spork keeps no session of another machine that was made over plain
		// HTTP: the workbench of the network signs in over HTTPS only.
		if entry.network && !entry.tls {
			ended++
			continue
		}
		// A session whose time has passed is gone, by the rules of this
		// Spork and by the time in the file, whichever comes first.
		if now.Before(entry.expires()) && now.Before(record.ExpiresAt) {
			list = append(list, entry)
		}
	}
	for len(list) > maxSessions {
		list = dropLeastRecentlyUsed(list)
	}
	return list, ended, nil
}

// readAgain tries again to read a session file that was not read. It never
// waits: store.File.Retry tries at most once a second. When the read settles,
// the sessions of the file join the list, unless an endAll is pending. Then
// the list is saved. A request calls it before it uses the list.
func (l *sessionList) readAgain() {
	if l.settled.Load() {
		return
	}
	// The stamp and the clock are read before the check and the read, so both
	// use one reading.
	now := l.now()
	stamp := l.currentStamp()
	l.saveMu.Lock()
	if l.file.Unread() == nil {
		l.settled.Store(true)
		l.saveMu.Unlock()
		return
	}
	// The file is read only when it passes the checks of the start. The check
	// and the read sit under saveMu, with no wait between them. A file that
	// does not pass is replaced instead, and its sessions never join.
	if untrustedSessionFile(l.path) != nil {
		due := l.untrustedRetryDue(now)
		l.saveMu.Unlock()
		if due {
			l.replaceUntrusted()
		}
		return
	}
	// The sessions of the file join inside the read: the file counts as read
	// only after they are in the list. The lock order is saveMu, then the
	// lock of the file, then mu.
	settled, err := l.file.Retry(func(data []byte) error {
		list, _, err := decodeSessions(data, now)
		if err != nil {
			return err
		}
		l.mu.Lock()
		if !l.dropFile {
			l.joinLocked(list)
		}
		// The stamp check ends the sessions of the network that an old
		// password made, as it does for every session.
		l.dropEndedLocked(now, stamp)
		l.trimLocked()
		l.mu.Unlock()
		if l.settledHook != nil {
			l.settledHook()
		}
		return nil
	})
	if !settled {
		l.saveMu.Unlock()
		return
	}
	l.mu.Lock()
	l.dropFile = false
	l.mu.Unlock()
	l.settled.Store(true)
	l.saveMu.Unlock()

	switch {
	case err == nil:
		l.log.Info("the session file can be read now, so its sessions join the list", slog.String("file", l.file.Name()))
	case errors.Is(err, fs.ErrNotExist):
	default:
		l.log.Warn("the session file is not usable, so Spork replaces it with the sessions of this daemon",
			slog.String("reason", err.Error()))
	}
	if err := l.save(false); err != nil {
		l.log.Warn("the session file could not be saved", slog.String("error", err.Error()))
	}
}

// replaceUntrusted replaces a session file that the checks of the start do not
// trust. Until the replace works, its sessions never join the list, and the
// replace is tried again at each request that needs the list.
func (l *sessionList) replaceUntrusted() {
	l.mu.Lock()
	l.dropFile = true
	l.mu.Unlock()
	if err := l.save(true); err != nil {
		l.log.Warn("Spork could not replace a session file that the checks do not trust, so its sessions do not join; Spork tries again later",
			slog.String("error", err.Error()))
		return
	}
	l.mu.Lock()
	l.dropFile = false
	l.mu.Unlock()
	l.log.Info("Spork replaced a session file that the checks do not trust, so every workbench signs in again")
}

// untrustedGap is the least time between two tries to replace a session file
// that the checks do not trust. A request inside the gap makes no try.
const untrustedGap = time.Second

// untrustedRetryDue reports whether a replacement of an untrusted file may be
// tried at the time now, and records the try when it may. The caller holds
// saveMu. A last try in the future counts as no try, as for store.File.Retry.
func (l *sessionList) untrustedRetryDue(now time.Time) bool {
	if !l.untrustedTried.IsZero() {
		if d := now.Sub(l.untrustedTried); d >= 0 && d < untrustedGap {
			return false
		}
	}
	l.untrustedTried = now
	return true
}

// joinLocked adds the sessions that the list does not hold. The caller holds
// mu.
func (l *sessionList) joinLocked(sessions []sessionEntry) {
	for _, entry := range sessions {
		if !slices.ContainsFunc(l.list, func(held sessionEntry) bool { return held.id == entry.id }) {
			l.list = append(l.list, entry)
		}
	}
}

// trimLocked takes out the least recently used sessions until the list holds
// at most maxNetworkSessions sessions of the network and maxSessions in all.
// The caller holds mu.
func (l *sessionList) trimLocked() {
	isNetwork := func(e *sessionEntry) bool { return e.network }
	for countWhere(l.list, isNetwork) > maxNetworkSessions {
		l.list = dropLeastRecentlyUsedWhere(l.list, isNetwork)
	}
	for len(l.list) > maxSessions {
		l.list = dropLeastRecentlyUsed(l.list)
	}
}

// entry turns a record of the session file into a session. It returns false
// for a record that this package did not write.
func (r sessionRecord) entry() (sessionEntry, bool) {
	raw, err := hex.DecodeString(r.Digest)
	if err != nil || len(raw) != sha256.Size {
		return sessionEntry{}, false
	}
	if r.CreatedAt.IsZero() || r.LastUsedAt.IsZero() || r.ExpiresAt.IsZero() || r.LastUsedAt.Before(r.CreatedAt) {
		return sessionEntry{}, false
	}
	entry, err := newSessionEntry([sha256.Size]byte(raw), r.CreatedAt, r.LastUsedAt)
	if err != nil {
		return sessionEntry{}, false
	}
	entry.saved = r.LastUsedAt
	entry.network, entry.tls, entry.stamp = r.Network, r.TLS, r.PasswordStamp
	return entry, true
}

// dropLeastRecentlyUsed takes the session out of the list whose last use is
// the oldest. The list must not be empty.
func dropLeastRecentlyUsed(list []sessionEntry) []sessionEntry {
	oldest := 0
	for i := range list {
		if list[i].lastUsed.Before(list[oldest].lastUsed) {
			oldest = i
		}
	}
	return slices.Delete(list, oldest, oldest+1)
}

// currentStamp returns the stamp of the password now. The caller holds
// neither mu nor any lock of the password.
func (l *sessionList) currentStamp() passwordStamp {
	if l.stamp == nil {
		return passwordStamp{}
	}
	return l.stamp()
}

// dropLeastRecentlyUsedWhere takes out the least recently used session for
// which match is true. The list is returned unchanged when none matches.
func dropLeastRecentlyUsedWhere(list []sessionEntry, match func(*sessionEntry) bool) []sessionEntry {
	oldest := -1
	for i := range list {
		if match(&list[i]) && (oldest < 0 || list[i].lastUsed.Before(list[oldest].lastUsed)) {
			oldest = i
		}
	}
	if oldest < 0 {
		return list
	}
	return slices.Delete(list, oldest, oldest+1)
}

// countWhere counts the sessions for which match is true.
func countWhere(list []sessionEntry, match func(*sessionEntry) bool) int {
	n := 0
	for i := range list {
		if match(&list[i]) {
			n++
		}
	}
	return n
}

// dropEndedLocked takes the sessions out of the list that have ended, and
// reports whether there was one. A session that has ended is gone: it does
// not come back when the clock of the machine is set back. The caller holds
// mu, and saves the list when the answer is true.
func (l *sessionList) dropEndedLocked(now time.Time, stamp passwordStamp) bool {
	before := len(l.list)
	l.list = slices.DeleteFunc(l.list, func(entry sessionEntry) bool { return entry.over(now, stamp) })
	return len(l.list) != before
}

// create starts a session of this machine over plain HTTP. It is
// createFor(false, false, "").
func (l *sessionList) create() (token string, limit time.Time, err error) {
	return l.createFor(false, false, "")
}

// createFor starts a session. It returns the session token, which the list
// does not keep, and the time at which the session ends at the latest.
// network says that the request came from another machine, and overTLS that
// it came over TLS. A session of the network keeps stamp, the stamp of the
// password that the caller checked. The function does not read the password
// itself: a caller that read the stamp before a change of the password gets
// a session that ends at once.
//
// When maxNetworkSessions sessions of the network exist already, a new one
// of the network ends the least recently used of them. When maxSessions
// sessions exist, the one whose last use is the oldest ends: the newest
// sign-in is the one that somebody waits for. A session of this machine ends
// for a session of the network only when the list holds no session of the
// network.
func (l *sessionList) createFor(network, overTLS bool, stamp string) (token string, limit time.Time, err error) {
	l.readAgain()
	token, err = randomText(l.rand)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("make a session token: %w", err)
	}
	now := l.now()
	entry, err := newSessionEntry(proof.SessionDigest(token), now, now)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("make a session: %w", err)
	}
	entry.network, entry.tls = network, overTLS
	if network {
		entry.stamp = stamp
	}

	isNetwork := func(e *sessionEntry) bool { return e.network }
	current := l.currentStamp()
	l.mu.Lock()
	l.dropEndedLocked(now, current)
	if network {
		for countWhere(l.list, isNetwork) >= maxNetworkSessions {
			l.list = dropLeastRecentlyUsedWhere(l.list, isNetwork)
		}
	}
	for len(l.list) >= maxSessions {
		if network && countWhere(l.list, isNetwork) > 0 {
			l.list = dropLeastRecentlyUsedWhere(l.list, isNetwork)
			continue
		}
		l.list = dropLeastRecentlyUsed(l.list)
	}
	l.list = append(l.list, entry)
	l.mu.Unlock()

	if err := ignoreUnread(l.save(false)); err != nil {
		// The session works until the daemon stops.
		l.log.Warn("the session file could not be saved, so a restart of the daemon ends the sessions of the workbench",
			slog.String("error", err.Error()))
	}
	return token, now.Add(sessionMaxLife), nil
}

// use reports whether credential is a credential of a session for this run
// of the daemon and the host, and returns the ID of that session. A match
// counts as a use: the session then stays valid for sessionIdleLife from
// now, within its sessionMaxLife.
//
// The session ID in the credential is public, so finding the session by it
// needs no constant time. The signature is checked in constant time by the
// access key. A credential that names no session, or that does not split,
// is refused.
//
// found is true when the signature of a session matched. Then err is the
// *store.NotReadError of the password file when a session of another machine
// waits for that file. Such a use moves no last use: the session is only kept.
func (l *sessionList) use(credential, host string) (id sessionID, found bool, err error) {
	l.readAgain()
	idText, signature, ok := proof.SplitCredential(credential)
	if !ok {
		return "", false, nil
	}
	now := l.now()
	stamp := l.currentStamp()

	l.mu.Lock()
	// A session that has ended leaves the session file as well.
	saveIsDue := l.dropEndedLocked(now, stamp)
	for i := range l.list {
		entry := &l.list[i]
		if entry.id != sessionID(idText) || !entry.admits(l.run, host, signature) {
			continue
		}
		id, found = entry.id, true
		if entry.waits(stamp) {
			err = stamp.unread
			break
		}
		// The last use never moves back, also when the clock of the
		// machine does.
		if now.After(entry.lastUsed) {
			entry.lastUsed = now
		}
		if entry.lastUsed.Sub(entry.saved) >= sessionSaveInterval {
			saveIsDue = true
		}
	}
	l.mu.Unlock()

	if saveIsDue {
		if saveErr := ignoreUnread(l.save(false)); saveErr != nil {
			l.log.Warn("the session file could not be saved, so a restart of the daemon can end a session early",
				slog.String("error", saveErr.Error()))
		}
	}
	return id, found, err
}

// alive reports whether the session exists, has not ended, and may open its
// routes now. It does not count as a use. A session of another machine is not
// alive while the password file cannot be read: an event stream of that
// session then ends.
func (l *sessionList) alive(id sessionID) bool {
	now := l.now()
	stamp := l.currentStamp()
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.list {
		if l.list[i].id == id {
			return !l.list[i].over(now, stamp) && !l.list[i].waits(stamp)
		}
	}
	return false
}

// prove answers a challenge of the ping route for the session with the
// given public ID. It returns false when no session that has not ended has the
// ID, and when the challenge is not a challenge. It does not count as a use:
// the caller has shown no token. A session that waits for an unread password
// file keeps its proof: the proof opens no route.
func (l *sessionList) prove(id sessionID, challenge, host string) (string, bool) {
	l.readAgain()
	now := l.now()
	stamp := l.currentStamp()
	l.mu.Lock()
	var prove func(challenge, host string) (string, bool)
	for i := range l.list {
		if l.list[i].id == id && !l.list[i].over(now, stamp) {
			prove = l.list[i].prove
			break
		}
	}
	l.mu.Unlock()
	if prove == nil {
		return "", false
	}
	return prove(challenge, host)
}

// end ends one session. The error is not nil when the session file could
// not be saved: the session is over in this daemon, and the file still holds
// it.
//
// While the file was not read, the session is in memory only: a session that
// the file does not hold was made after the start. So the answer is nil.
func (l *sessionList) end(id sessionID) error {
	l.mu.Lock()
	l.list = slices.DeleteFunc(l.list, func(entry sessionEntry) bool { return entry.id == id })
	l.mu.Unlock()
	return ignoreUnread(l.save(false))
}

// endAll ends every session. The error is as for end, and a file that cannot
// be written is an error too. While the file was not read, the request asks
// to drop every session, so the file is replaced. When that fails, the
// sessions of the file stay out of the list when the file can be read.
func (l *sessionList) endAll() error {
	if l.file.Unread() == nil {
		l.mu.Lock()
		l.list = nil
		l.mu.Unlock()
		return l.save(false)
	}
	l.mu.Lock()
	l.list = nil
	l.dropFile = true
	l.mu.Unlock()
	if err := l.save(true); err != nil {
		return err
	}
	l.mu.Lock()
	l.dropFile = false
	l.mu.Unlock()
	return nil
}

// madeBy reports how the session with the ID was made: from another
// machine, and over TLS. A session that the list does not hold counts as one
// of the network made over plain HTTP, so a session that ends in between gets
// the stricter answer.
func (l *sessionList) madeBy(id sessionID) (network, overTLS bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.list {
		if l.list[i].id == id {
			return l.list[i].network, l.list[i].tls
		}
	}
	return true, false
}

// endNetwork ends every session that was made from another machine. The
// error is as for end.
func (l *sessionList) endNetwork() error {
	l.mu.Lock()
	before := len(l.list)
	l.list = slices.DeleteFunc(l.list, func(entry sessionEntry) bool { return entry.network })
	changed := len(l.list) != before
	l.mu.Unlock()
	if !changed {
		return nil
	}
	return ignoreUnread(l.save(false))
}

// save writes the list to the session file, through a temporary file, so a
// reader never finds a part of it.
//
// Two saves write in the order in which they read the list, so the file never
// goes back to an older list. A save holds the lock of the file while it
// writes. A request that only uses the list does not take that lock once the
// file is settled (see readAgain), so it does not wait for a write.
//
// A file that was not read is written only when replace is true: the caller
// then asks to end the sessions of the file. Otherwise the save is refused,
// and the error is a *store.NotReadError.
func (l *sessionList) save(replace bool) error {
	l.saveMu.Lock()
	defer l.saveMu.Unlock()
	stamp := l.currentStamp()

	l.mu.Lock()
	now := l.now()
	file := sessionFile{
		Version:  sessionsFileVersion,
		Sessions: make([]sessionRecord, 0, len(l.list)),
	}
	for i := range l.list {
		entry := &l.list[i]
		if entry.over(now, stamp) {
			continue
		}
		entry.saved = entry.lastUsed
		file.Sessions = append(file.Sessions, sessionRecord{
			Digest:        entry.digestHex(),
			CreatedAt:     entry.created.UTC(),
			LastUsedAt:    entry.lastUsed.UTC(),
			ExpiresAt:     entry.expires().UTC(),
			Network:       entry.network,
			TLS:           entry.tls,
			PasswordStamp: entry.stamp,
		})
	}
	l.mu.Unlock()

	// Whoever can write the file can add a session.
	var err error
	if replace {
		err = l.file.Replace(func(path string) error {
			if err := l.holdWrite(); err != nil {
				return err
			}
			return store.WriteSecretJSON(path, file)
		})
	} else {
		err = l.file.Save(func(path string) error {
			if err := l.holdWrite(); err != nil {
				return err
			}
			return store.WriteSecretJSON(path, file)
		})
	}
	if err != nil {
		return fmt.Errorf("save the session file: %w", err)
	}
	if replace {
		// The replace settles the file: the list is its content now.
		l.settled.Store(true)
	}
	return nil
}

// holdWrite is the seam of a write of the session file: nil in use, and a
// test holds or fails the write here. It runs under the lock of the file.
func (l *sessionList) holdWrite() error {
	if l.beforeWrite == nil {
		return nil
	}
	return l.beforeWrite()
}
