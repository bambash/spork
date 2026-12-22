package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/password"
	"github.com/bambash/spork/internal/httpguard"
	"github.com/bambash/spork/internal/store"
)

const (
	// signInWindow and signInTries limit the wrong passwords: at most
	// signInTries in a window of signInWindow, for every caller together. A
	// limit for each address would not hold, because a machine on the
	// network can use many addresses.
	signInWindow = time.Minute
	signInTries  = 5
	// stampLife is how long the stamp of the password is kept before the
	// file is read again. A change by the command line ends the sessions of
	// the network within this time.
	stampLife = 2 * time.Second
)

// unreadStampLife is how long an answer of a password file that cannot be
// read is kept. A short life keeps a sign-in from waiting for a file that a
// program holds, and it lets the next request read the file again soon.
const unreadStampLife = 250 * time.Millisecond

// passwordStamp is the stamp of the password that is set now.
type passwordStamp struct {
	// value is the stamp, or empty when no usable password is set.
	value string
	// unread is the *store.NotReadError of a file that cannot be read. The
	// value is then unknown.
	unread error
}

// stampOf returns the stamp of a record that was read, and the state of a
// file that was not. A damaged file counts as no password, as it always did.
func stampOf(record password.Record, err error) passwordStamp {
	var unread *store.NotReadError
	switch {
	case err == nil:
		return passwordStamp{value: record.Stamp()}
	case errors.As(err, &unread):
		return passwordStamp{unread: unread}
	}
	return passwordStamp{}
}

// passwordGate checks the workbench password, limits the wrong tries, runs
// one hash at a time, and gives the session list the stamp of the password.
//
// It holds no password. The dummy record belongs to no password.
type passwordGate struct {
	path string
	now  func() time.Time
	// read reads the password file, and waits for a file that a program
	// holds. readOnce makes one try. Tests replace them.
	read     func(path string) (password.Record, error)
	readOnce func(path string) (password.Record, error)
	// verify checks a password against a record. Tests replace it.
	verify func(record password.Record, candidate string) bool
	// dummy is checked when no password is set, so a sign-in then takes the
	// time of one with a password. Tests lower its count.
	dummy password.Record
	// iterations is the count of a new record. Tests lower it.
	iterations int
	// work holds one token while a hash runs: one hash at a time, so the
	// route cannot keep every core of the machine busy.
	work chan struct{}

	mu sync.Mutex
	// kept is the stamp of the file as read at keptAt, when keptKnown is
	// true.
	kept      passwordStamp
	keptAt    time.Time
	keptKnown bool
	// windowStart and tries count the tries of the window of the limit.
	windowStart time.Time
	tries       int
}

func newPasswordGate(path string, now func() time.Time) *passwordGate {
	return &passwordGate{
		path:       path,
		now:        now,
		read:       password.Read,
		readOnce:   password.ReadOnce,
		verify:     password.Record.Verify,
		dummy:      password.Dummy(),
		iterations: password.Iterations,
		work:       make(chan struct{}, 1),
	}
}

// stamp returns the stamp of the password that is set now. The file is read
// with one try and no wait, and the answer is kept: for stampLife when it is
// known, and for unreadStampLife when the file cannot be read. The lock is
// held for that one try only.
func (g *passwordGate) stamp() passwordStamp {
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	life := stampLife
	if g.kept.unread != nil {
		life = unreadStampLife
	}
	if g.keptKnown && !now.Before(g.keptAt) && now.Sub(g.keptAt) < life {
		return g.kept
	}
	record, err := g.readOnce(g.path)
	g.kept, g.keptAt, g.keptKnown = stampOf(record, err), now, true
	return g.kept
}

// isSet reports whether a password is set, or whether its file cannot be read
// now. The sign-in page then keeps its field, and the answer says why the
// sign-in does not work.
func (g *passwordGate) isSet() bool {
	s := g.stamp()
	return s.unread != nil || s.value != ""
}

// forget drops the kept stamp, after this daemon changed the file.
func (g *passwordGate) forget() {
	g.mu.Lock()
	g.keptKnown = false
	g.mu.Unlock()
}

// take takes one try at the time now. It returns false and the time until
// the window ends when the tries of the window are spent. A clock that went
// back starts a new window.
func (g *passwordGate) take(now time.Time) (bool, time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if now.Before(g.windowStart) || !now.Before(g.windowStart.Add(signInWindow)) {
		g.windowStart, g.tries = now, 0
	}
	if g.tries >= signInTries {
		return false, g.windowStart.Add(signInWindow).Sub(now)
	}
	g.tries++
	return true, 0
}

// refund gives back the try of a right password: the limit counts wrong
// passwords only.
func (g *passwordGate) refund() {
	g.mu.Lock()
	if g.tries > 0 {
		g.tries--
	}
	g.mu.Unlock()
}

// compute runs f after the hash that runs now, if any. It returns false
// when ctx ends first.
func (g *passwordGate) compute(ctx context.Context, f func()) bool {
	select {
	case g.work <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	defer func() { <-g.work }()
	f()
	return true
}

// check reports whether candidate is the password that is set, and returns
// the stamp of the record that it checked. When no password is set or the
// file is not usable, it checks the dummy record, which takes the same time:
// the verdict is false and the stamp is empty. The error is the one of ctx
// when the request ended while it waited, or the *store.NotReadError of a
// file that cannot be read. A file that cannot be read is not checked at
// all: no password is compared then.
func (g *passwordGate) check(ctx context.Context, candidate string) (bool, string, error) {
	record, err := g.read(g.path)
	if isUnread(err) {
		return false, "", err
	}
	set := err == nil
	stamp := ""
	if !set {
		record = g.dummy
	} else {
		stamp = record.Stamp()
	}
	right := false
	if !g.compute(ctx, func() { right = g.verify(record, candidate) }) {
		return false, "", ctx.Err()
	}
	return set && right, stamp, nil
}

// storedStamp returns the stamp of the record in the file now, read without
// the short cache of stamp. Its value is empty when no usable record is
// there, and its unread error is set when the file cannot be read.
func (g *passwordGate) storedStamp() passwordStamp {
	record, err := g.read(g.path)
	return stampOf(record, err)
}

// set hashes a new password and writes the file. The caller has checked
// the rules.
func (g *passwordGate) set(ctx context.Context, random io.Reader, pw string) error {
	var record password.Record
	var err error
	if !g.compute(ctx, func() { record, err = password.Hash(pw, g.iterations, random) }) {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	err = password.Write(g.path, record)
	g.forget()
	return err
}

// clear removes the file.
func (g *passwordGate) clear() error {
	err := password.Clear(g.path)
	g.forget()
	return err
}

// handlePasswordSignIn trades the workbench password for a session token.
// The route is open: the password is its secret.
//
// A wrong password and a sign-in while no password is set get the same
// answer after the same work. The ping says whether password sign-in is on,
// for the sign-in page; this route adds nothing to that.
func (s *Server) handlePasswordSignIn(w http.ResponseWriter, r *http.Request) {
	var in apitypes.PasswordRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	if in.Password == "" || len(in.Password) > password.MaxBytes {
		WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
			fmt.Sprintf("The password must be from 1 to %d bytes long.", password.MaxBytes),
			map[string]any{"field": apitypes.PasswordField})
		return
	}
	gate := s.auth.passwords
	if ok, wait := gate.take(gate.now()); !ok {
		writeTooManyTries(w, wait)
		return
	}
	// refused answers a wrong password, or a password that does not match the
	// stamp of the file now. The try counts.
	refused := func() {
		s.log.WarnContext(r.Context(), "a sign-in with the workbench password was refused",
			slog.String("remote", r.RemoteAddr))
		refuseCredentials(w, apitypes.CodePasswordRefused,
			"This password does not work. After 5 wrong passwords in a minute, Spork takes no password until the minute is over.")
	}
	right, checked, err := gate.check(r.Context(), in.Password)
	if isUnread(err) {
		// No password was compared, so the try does not count.
		gate.refund()
		writeFailure(w, err, "Spork could not check the password.")
		return
	}
	if err != nil {
		// The caller left while another hash ran. The try counts.
		noteError(w, err)
		WriteError(w, http.StatusServiceUnavailable, apitypes.CodeBusy,
			"Spork was checking another password. Try again.")
		return
	}
	if !right || checked == "" {
		refused()
		return
	}
	// A password that changed while the hash ran is not the one that is set
	// now: the answer is the same as for a wrong password, and the try counts.
	// A file that cannot be read now admits nobody, and the try does not count.
	now := gate.storedStamp()
	if now.unread != nil {
		gate.refund()
		writeFailure(w, now.unread, "Spork could not check the password.")
		return
	}
	if now.value != checked {
		refused()
		return
	}
	gate.refund()
	network := !s.hosts.fromThisMachine(r.RemoteAddr)
	overTLS := httpguard.OverTLS(r)
	token, limit, err := s.auth.sessions.createFor(network, overTLS, checked)
	if err != nil {
		writeFailure(w, err, "Spork could not start a session.")
		return
	}
	s.log.InfoContext(r.Context(), "a workbench signed in with the workbench password",
		slog.String("remote", r.RemoteAddr), slog.Bool("network", network), slog.Bool("tls", overTLS))
	WriteJSON(w, http.StatusOK, apitypes.SessionResponse{Token: token, ExpiresAt: limit.UTC()})
}

// writeTooManyTries answers a sign-in while the wrong tries of the window
// are spent.
func writeTooManyTries(w http.ResponseWriter, wait time.Duration) {
	seconds := max(int(math.Ceil(wait.Seconds())), 1)
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	WriteErrorDetail(w, http.StatusTooManyRequests, apitypes.CodeTooManyTries,
		fmt.Sprintf("Too many wrong passwords in the last minute. Try again in %d seconds.", seconds),
		map[string]any{apitypes.RetryAfterDetail: seconds})
}

// handlePasswordSet sets the workbench password, and ends every session of
// the network. Only the admin token and a session of this machine may.
func (s *Server) handlePasswordSet(w http.ResponseWriter, r *http.Request) {
	if !requireLocal(w, r, "set the workbench password") {
		return
	}
	var in apitypes.PasswordRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	if err := password.Check(in.Password); err != nil {
		var rule *password.RuleError
		if errors.As(err, &rule) {
			WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodePasswordInvalid, rule.Message,
				map[string]any{"field": apitypes.PasswordField})
			return
		}
		writeFailure(w, err, "Spork could not check the password.")
		return
	}
	if err := s.auth.passwords.set(r.Context(), s.auth.rand, in.Password); err != nil {
		if r.Context().Err() != nil {
			WriteError(w, http.StatusServiceUnavailable, apitypes.CodeBusy, "Spork was checking another password. Try again.")
			return
		}
		writeFailure(w, err, "Spork could not save the workbench password.")
		return
	}
	s.passwordChanged(r.Context(), "set")
	w.WriteHeader(http.StatusNoContent)
}

// handlePasswordClear clears the workbench password, and ends every session
// of the network. Sign-in with a password is then off. Only the admin token
// and a session of this machine may.
func (s *Server) handlePasswordClear(w http.ResponseWriter, r *http.Request) {
	if !requireLocal(w, r, "clear the workbench password") {
		return
	}
	if err := s.auth.passwords.clear(); err != nil {
		writeFailure(w, err, "Spork could not clear the workbench password.")
		return
	}
	s.passwordChanged(r.Context(), "cleared")
	w.WriteHeader(http.StatusNoContent)
}

// passwordChanged ends every session of the network after this daemon
// changed the password. A save that fails is only logged: the new stamp
// ends those sessions anyway.
func (s *Server) passwordChanged(ctx context.Context, change string) {
	if err := s.auth.sessions.endNetwork(); err != nil {
		s.log.WarnContext(ctx, "the sessions of the network ended, but the list of sessions could not be saved",
			slog.String("error", err.Error()))
	}
	s.log.InfoContext(ctx, "the workbench password changed; every session of the network has ended",
		slog.String("change", change))
}
