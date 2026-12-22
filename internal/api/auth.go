package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/proof"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/httpguard"
	"github.com/bambash/spork/internal/store"
)

const (
	// tokenBytes is the number of random bytes in the admin token, in a
	// login code and in a session token.
	tokenBytes = 32
	// maxTokenFile is more than a token file ever holds.
	maxTokenFile = 4096
	// tokenReadGap is the least time between two reads of the token file by
	// a request. A request within it gets the answer of the last read.
	tokenReadGap = 250 * time.Millisecond

	// nonceLife is the time for which a login code works.
	nonceLife = 60 * time.Second
	// maxNonces is the largest number of login codes that wait to be used.
	maxNonces = 32
)

// credential says how a request proved who sends it.
type credential int

const (
	noCredential credential = iota
	// byToken is the admin token.
	byToken
	// bySession is the session token of a workbench.
	bySession
)

// caller says who sends a request: how the request proved it, and for a
// session token, which session it is.
type caller struct {
	how     credential
	session sessionID
	// network says that the session was made by a request from another
	// machine. It is false for the admin token.
	network bool
	// limited says that the caller may not do what requireLocal guards: a
	// session made over plain HTTP from another machine, or any session
	// whose request comes over plain HTTP from another machine.
	limited bool
	// unread is set when the signature of a session of another machine
	// matched, and the password file cannot be read. The session then waits.
	unread error
}

// callerKey is the key of the caller in the context of a request.
type callerKey struct{}

// callerOf returns who sends the request. Only a request that came through
// dispatch has a caller, and only on a route that is not open.
func callerOf(r *http.Request) caller {
	who, _ := r.Context().Value(callerKey{}).(caller)
	return who
}

// authenticator checks the admin token and the session tokens, answers the
// challenges of the ping route, and keeps the login codes.
//
// It does not keep the admin token. It keeps a digest for the comparison and
// the key of the server proof, which is derived from the token. Both are
// held by functions and are in no field: a formatter or a logger that gets
// hold of the server can print every field, and it cannot look into a
// function.
type authenticator struct {
	now  func() time.Time
	rand io.Reader

	// tokenMatches compares a token with the admin token in constant time.
	tokenMatches func(token string) bool
	// adminFile is the token file. A request that presents a token is
	// answered only while the file can be read.
	adminFile *tokenFile
	// prove answers a challenge of the ping route for the host of the
	// request. It returns false for a value that is not a challenge.
	prove func(challenge, host string) (proof string, ok bool)
	// sessions holds the sessions of the workbenches.
	sessions *sessionList
	// passwords checks the workbench password, limits the wrong tries, and
	// gives the session list the stamp of the password.
	passwords *passwordGate

	mu sync.Mutex
	// nonces holds the login codes that wait to be used, oldest first.
	nonces []nonce
}

// nonce is one login code that waits to be used. The digest stands in for
// the code, so the code itself is nowhere in the memory of the daemon.
type nonce struct {
	digest  [sha256.Size]byte
	expires time.Time
}

// newAuthenticator reads the admin token from the token file of the layout,
// or creates the file. It then reads the session file.
//
// The sessions of an earlier daemon end when endSessions is true, and when
// this daemon makes a new admin token: the holder of a session got it from a
// holder of the old token.
func newAuthenticator(layout config.Layout, endSessions bool, now func() time.Time, random io.Reader, log *slog.Logger, seams storeSeams) (*authenticator, error) {
	// The clock of the sessions and the login codes is the clock on the
	// wall. Round takes the monotonic reading off a time: that reading
	// stands still while the machine sleeps, and a login code must not
	// outlive a night in a closed laptop.
	wall := func() time.Time { return now().Round(0) }
	adminFile := tokenStore(layout.AdminTokenFile(), seams.readToken, wall)
	token, err := loadToken(adminFile)
	newToken := false
	switch {
	case err == nil:
	case errors.Is(err, fs.ErrNotExist):
		newToken = true
	case errors.Is(err, errUnusableToken):
		// The reason names no part of the token.
		log.Warn("the admin token file is not usable, so Spork writes a new token; every session has to sign in again",
			slog.String("reason", err.Error()))
		newToken = true
	default:
		return nil, err
	}
	// endAll is the reason why every session ends, or empty.
	endAll := ""
	switch {
	case newToken:
		endAll = "the admin token is new"
	case endSessions:
		endAll = "the daemon asked for it"
	}

	// The sessions end before the new token is written. A daemon that
	// stops between the two steps starts again without a token file, and
	// ends the sessions again.
	sessions, err := loadSessions(layout.SessionsFile(), endAll, wall, random, log, seams)
	if err != nil {
		return nil, err
	}
	passwords := newPasswordGate(layout.WorkbenchPasswordFile(), wall)
	sessions.stamp = passwords.stamp
	if newToken {
		if token, err = createToken(adminFile.file, random); err != nil {
			return nil, err
		}
	}
	// The run challenge is new for every start. It is in no file and no log.
	if sessions.run, err = proof.NewChallenge(random); err != nil {
		return nil, fmt.Errorf("make the run challenge: %w", err)
	}
	key, err := proof.ServerKey(token)
	if err != nil {
		return nil, err
	}
	// The comparison uses digests, so its time does not depend on the
	// length of the candidate either.
	digest := sha256.Sum256([]byte(token))
	return &authenticator{
		now:  wall,
		rand: random,
		tokenMatches: func(candidate string) bool {
			sum := sha256.Sum256([]byte(candidate))
			return subtle.ConstantTimeCompare(sum[:], digest[:]) == 1
		},
		adminFile: adminFile,
		prove:     key.Prove,
		sessions:  sessions,
		passwords: passwords,
	}, nil
}

// errUnusableToken marks a token file that exists and must be replaced. Its
// wrappers say why, and never quote the file.
var errUnusableToken = errors.New("the admin token file is not usable")

// errNotAFile is the cause of a token path that is not a regular file. A
// folder is not damaged: it cannot be replaced by a token file.
var errNotAFile = errors.New("it is not a file")

// tokenFile is the admin token file. The start reads it and waits for a file
// that another program holds. A request that presents a token reads it at
// most once every tokenReadGap, and does not wait.
type tokenFile struct {
	// file is the store of the file. Its content is the token.
	file *store.File
	// now is the clock of the checks of a request.
	now func() time.Time
	// read reads the file once and does not wait. It is readFile, or a test
	// read.
	read func(path string) ([]byte, error)
	// mode is the mode of the file that readFile read last. Windows has no
	// file modes, so there it is ignored.
	mode fs.FileMode

	// mu guards checked and unread.
	mu sync.Mutex
	// checked is the time of the last check of a request.
	checked time.Time
	// unread is the answer of that check: nil, or a *store.NotReadError.
	unread error
}

// tokenStore returns the admin token file at path. read reads the file, and
// nil means readFile. now is the clock of the checks of a request.
func tokenStore(path string, read func(path string) ([]byte, error), now func() time.Time) *tokenFile {
	t := &tokenFile{now: now}
	if read == nil {
		read = t.readFile
	}
	t.read = read
	t.file = store.NewFile(path, store.FileOptions{Damaged: store.ReplaceDamaged, MaxBytes: maxTokenFile, Now: now, ReadFile: read})
	return t
}

// readFile reads the token file, and keeps its mode for decodeToken. It makes
// one try and does not wait. Its errors name no path.
func (t *tokenFile) readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotAFile
	}
	t.mode = info.Mode()
	// One byte more than a token file holds, so the store sees a file that is
	// too large.
	return io.ReadAll(io.LimitReader(f, maxTokenFile+1))
}

// check reports whether a request that presents a token may be answered. It
// returns nil, or the *store.NotReadError of a file that cannot be read now.
// It reads the file once every tokenReadGap, and keeps the answer between the
// reads. The read does not wait, and it holds no lock of the store.
func (t *tokenFile) check() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if d := now.Sub(t.checked); !t.checked.IsZero() && d >= 0 && d < tokenReadGap {
		return t.unread
	}
	t.checked = now
	t.unread = nil
	if _, err := t.read(t.file.Path()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.unread = &store.NotReadError{File: t.file.Name(), Err: unreadCause(err)}
	}
	return t.unread
}

// unreadCause returns the cause of a failed read without its path.
func unreadCause(err error) error {
	var path *fs.PathError
	if errors.As(err, &path) {
		return path.Err
	}
	return err
}

// loadToken reads the admin token from its file. The error is
// fs.ErrNotExist when there is no file, errUnusableToken when the file does
// not hold a token of the right form or is open to other users, and a
// *store.NotReadError when the file cannot be read.
func loadToken(t *tokenFile) (string, error) {
	var token string
	err := t.file.Read(func(data []byte) error {
		var err error
		token, err = decodeToken(data, t.mode)
		return err
	})
	var damaged *store.DamagedError
	switch {
	case err == nil:
		return token, nil
	case errors.Is(err, fs.ErrNotExist):
		return "", err
	case errors.As(err, &damaged):
		// The reason names no part of the token.
		return "", fmt.Errorf("%w: %w", errUnusableToken, damaged.Err)
	}
	return "", fmt.Errorf("read the admin token file: %w", err)
}

// decodeToken checks the content of a token file and returns the token. The
// errors give the reason and never the content.
func decodeToken(data []byte, mode fs.FileMode) (string, error) {
	// Windows has no file modes. There the file has the access rules of its
	// folder.
	if runtime.GOOS != "windows" && mode.Perm()&0o077 != 0 {
		return "", fmt.Errorf("other users of the machine can read it (mode %o)", mode.Perm())
	}
	token := strings.TrimSpace(string(data))
	// The decoder of package base64 skips line breaks, and a token with a
	// line break fits in no header. The length of the text rules it out.
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != tokenBytes || len(token) != base64.RawURLEncoding.EncodedLen(tokenBytes) {
		return "", fmt.Errorf("it does not hold %d bytes in base64url", tokenBytes)
	}
	return token, nil
}

// createToken makes a new admin token and writes it to the token file, in
// place of any old file. The store has settled the file: it is missing or
// damaged, and it is not one that cannot be read.
func createToken(file *store.File, random io.Reader) (string, error) {
	token, err := randomText(random)
	if err != nil {
		return "", fmt.Errorf("make the admin token: %w", err)
	}
	if err := file.Save(func(path string) error {
		return store.WriteSecretFile(path, []byte(token+"\n"))
	}); err != nil {
		return "", fmt.Errorf("write the admin token file: %w", err)
	}
	return token, nil
}

// randomText returns tokenBytes random bytes in base64url without padding.
func randomText(random io.Reader) (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := io.ReadFull(random, raw); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// identify returns who sends the request.
//
// The Authorization header with the Bearer scheme is the only place for a
// credential. The server reads no token from an address and no cookie. A
// browser adds the header to no request by itself, so a request that a page
// of another site makes the browser send carries no credential at all.
func (a *authenticator) identify(r *http.Request) caller {
	token, ok := bearerToken(r.Header.Get("Authorization"))
	if !ok {
		return caller{}
	}
	if a.tokenMatches(token) {
		// The admin token works only while its file can be read. A
		// request that presents it gets 503 for the file, and never 200.
		if err := a.adminFile.check(); err != nil {
			return caller{unread: err}
		}
		return caller{how: byToken}
	}
	id, found, err := a.sessions.use(token, r.Host)
	if err != nil {
		// The signature matched, so the answer may say why the session waits.
		return caller{unread: err}
	}
	if found {
		network, overTLS := a.sessions.madeBy(id)
		return caller{how: bySession, session: id, network: network, limited: network && !overTLS}
	}
	// A token that is no session may be the admin token that this daemon
	// cannot check now. It gets the same 503 and not 401, so that the
	// workbench does not sign out on a file that cannot be read.
	if err := a.adminFile.check(); err != nil {
		return caller{unread: err}
	}
	return caller{}
}

// bearerToken returns the token of an Authorization header with the Bearer
// scheme.
func bearerToken(header string) (string, bool) {
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	return strings.TrimLeft(token, " "), true
}

// stillSignedIn reports whether the caller of a request that runs for a long
// time may go on. The admin token does not end. A session can: its workbench
// signs out, another sign-in pushes it out, or its time runs out.
func (a *authenticator) stillSignedIn(who caller) bool {
	return who.how != bySession || a.sessions.alive(who.session)
}

// newNonce makes a login code and keeps it until it is used or expires.
// When maxNonces codes wait already, the oldest one makes room: the newest
// request is the one that somebody waits for.
func (a *authenticator) newNonce() (code string, expires time.Time, err error) {
	code, err = randomText(a.rand)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("make a login code: %w", err)
	}
	now := a.now()
	expires = now.Add(nonceLife)

	a.mu.Lock()
	defer a.mu.Unlock()
	kept := a.nonces[:0]
	for _, n := range a.nonces {
		if now.Before(n.expires) {
			kept = append(kept, n)
		}
	}
	if len(kept) >= maxNonces {
		kept = append(kept[:0], kept[len(kept)-maxNonces+1:]...)
	}
	kept = append(kept, nonce{digest: sha256.Sum256([]byte(code)), expires: expires})
	a.nonces = kept
	return code, expires, nil
}

// useNonce reports whether code is a login code that waits and has not
// expired. The code is gone afterwards, so it works once.
func (a *authenticator) useNonce(code string) bool {
	digest := sha256.Sum256([]byte(code))
	now := a.now()

	a.mu.Lock()
	defer a.mu.Unlock()
	for i, n := range a.nonces {
		if subtle.ConstantTimeCompare(digest[:], n.digest[:]) == 1 {
			a.nonces = append(a.nonces[:i], a.nonces[i+1:]...)
			return now.Before(n.expires)
		}
	}
	return false
}

// holdsNonce reports whether code is a login code that waits and has not
// expired. Unlike useNonce it uses no code.
func (a *authenticator) holdsNonce(code string) bool {
	digest := sha256.Sum256([]byte(code))
	now := a.now()

	a.mu.Lock()
	defer a.mu.Unlock()
	for _, n := range a.nonces {
		if subtle.ConstantTimeCompare(digest[:], n.digest[:]) == 1 {
			return now.Before(n.expires)
		}
	}
	return false
}

// authorize checks that the request may call a route with the given access,
// and returns who sends it. When the request may not call the route,
// authorize writes the answer and returns false.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request, need access) (caller, bool) {
	if need == open {
		return caller{}, true
	}
	who := s.auth.identify(r)
	// A session of another machine waits while the password file cannot be
	// read. The answer is 503, not 401: a 401 makes the workbench drop a
	// session that is still good, and the caller then signs in again.
	if who.unread != nil {
		writeFailure(w, who.unread, "Spork could not check this session.")
		return caller{}, false
	}
	if who.how == noCredential {
		refuseCredentials(w, apitypes.CodeUnauthorized,
			"This request has no valid sign-in. Run 'spork open' to open the workbench signed in. "+
				"A program sends the admin token as a bearer token.")
		return caller{}, false
	}
	if need == tokenOnly && who.how != byToken {
		refuseCredentials(w, apitypes.CodeUnauthorized,
			"This route takes the admin token only, as a bearer token. A session of the workbench does not open it.")
		return caller{}, false
	}
	// A session is limited for this request when the request comes over
	// plain HTTP from another machine, whatever the session was made as.
	if who.how == bySession && !httpguard.OverTLS(r) && !s.hosts.fromThisMachine(r.RemoteAddr) {
		who.limited = true
	}
	return who, true
}

// withCaller returns the request with the caller in its context, for the
// handler of the route.
func withCaller(r *http.Request, who caller) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), callerKey{}, who))
}

// refuseCredentials answers a request whose credentials do not open its
// route, or that has none.
func refuseCredentials(w http.ResponseWriter, code, message string) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	WriteError(w, http.StatusUnauthorized, code, message)
}

// requireLocal refuses a limited caller, and returns false after it wrote
// the answer. The admin token, a session of this machine and a session over
// HTTPS pass. The what argument completes the sentence "can ...". With the
// transport check, no request of another machine over plain HTTP reaches a
// route, so this is a second line.
//
// The answer is 403 and not 401: a 401 tells the workbench that its session
// has ended, and this one has not.
func requireLocal(w http.ResponseWriter, r *http.Request, what string) bool {
	who := callerOf(r)
	if who.how == bySession && who.limited {
		WriteError(w, http.StatusForbidden, apitypes.CodeLocalSessionRequired,
			"Only the command line, or a workbench that signed in on the machine that runs Spork or over HTTPS, can "+what+
				". Sign in there, or use the command line there.")
		return false
	}
	return true
}
