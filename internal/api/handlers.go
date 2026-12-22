package api

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/httpguard"
	"github.com/bambash/spork/internal/store"
)

// writeNotAvailable answers for a route whose service this daemon does not
// have. The feature is the name of the service in Meta.Features.
func writeNotAvailable(w http.ResponseWriter, feature string) {
	WriteErrorDetail(w, http.StatusServiceUnavailable, apitypes.CodeNotAvailable,
		"This Spork runs without the service that this route needs: "+feature+".",
		map[string]any{"feature": feature})
}

// writeFailure answers 500 for an error that the caller cannot correct, and
// keeps the error for the request log. The message tells the caller what
// failed, without the cause.
//
// A change that a file which cannot be read refused answers 503 with the code
// state_unreadable. The detail names the file, and nothing was changed.
func writeFailure(w http.ResponseWriter, err error, message string) {
	noteError(w, err)
	var unread *store.NotReadError
	if errors.As(err, &unread) {
		WriteErrorDetail(w, http.StatusServiceUnavailable, apitypes.CodeStateUnreadable, unreadMessage(unread.File),
			map[string]any{"file": unread.File})
		return
	}
	WriteError(w, http.StatusInternalServerError, apitypes.CodeInternalError, message+" The daemon log has the details.")
}

// unreadMessage is the message of a change that a file which cannot be read
// refused. The file is the name of the file in the home folder.
func unreadMessage(file string) string {
	return fmt.Sprintf("Spork cannot read the file %s in its home folder, so it did not do this. "+
		"Another program may hold the file, or your account may not have the right to read it. "+
		"Spork did not change the file. Wait a minute and try again. "+
		"If this error comes back, close the program that holds the file, or check its access rights. "+
		"Do not delete the file.", file)
}

// handlePing says that this is Spork and nothing about the daemon, because
// the route needs no sign-in.
//
// A caller that sends a challenge also gets the proof that this daemon knows
// the admin token. The Go client asks for it before it sends the token: a
// run file can outlive its daemon, and another program can then listen on
// the port and say that it is Spork.
//
// A caller that also names a session gets the proof that this daemon knows
// that session. The workbench asks for it before it sends its session
// token. A session that the daemon does not know gets no proof and no
// error, so the answer tells a workbench only what it can check.
//
// Each proof covers the host of the request. The Host check has passed, so
// the host is a host of this server. A browser that opens the workbench
// under two hosts has two origins and two sessions, and each page checks
// the proof for its own host.
//
// It also says whether a workbench password is set, so the sign-in page
// shows the password field only then.
func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	ping := apitypes.Ping{App: apitypes.AppName, PasswordSignIn: s.auth.passwords.isSet()}
	query := r.URL.Query()
	if challenge, asked := query[apitypes.PingChallengeParameter]; asked {
		proof, ok := s.auth.prove(challenge[0], r.Host)
		if !ok {
			WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
				"The challenge parameter must hold 32 random bytes in base64url without padding.",
				map[string]any{"parameter": apitypes.PingChallengeParameter})
			return
		}
		ping.Proof = proof
		if session := query.Get(apitypes.PingSessionParameter); session != "" {
			// The run challenge goes with the proof only. A session that
			// this daemon does not know gets neither, and no error.
			if proved, ok := s.auth.sessions.prove(sessionID(session), challenge[0], r.Host); ok {
				ping.SessionProof = proved
				ping.Run = s.auth.sessions.run
			}
		}
	}
	WriteJSON(w, http.StatusOK, ping)
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	meta := s.meta
	// The https addresses of the network, and the fingerprint of the authority
	// that the devices must compare. Loopback mode has neither.
	meta.NetworkURLs = s.hosts.networkURLs()
	if meta.NetworkURLs == nil {
		meta.NetworkURLs = []string{}
	}
	if s.certs != nil {
		meta.CertificateFingerprint = s.certs.WorkbenchCertificate().AuthorityFingerprint
	}
	// The gateway can bind again while the daemon runs.
	if service := s.services.GatewaySettings; service != nil {
		meta.GatewayPort = service.GatewayPort()
	}
	// The notifications know the newer release of Spork from the daily check.
	if source, ok := s.services.Notifications.(SporkUpdates); ok {
		if update, found := source.SporkUpdate(r.Context(), meta.Version); found {
			meta.SporkUpdate = &update
		}
	}
	WriteJSON(w, http.StatusOK, meta)
}

// handleNonce makes a login code for the holder of the admin token. The
// command line opens the login address in the browser, so the token itself
// never is in an address, a browser history or a process list.
//
// The login address holds the code in its fragment. A browser keeps the
// fragment to itself: it is in no request, no Referer header and no log of
// a server.
func (s *Server) handleNonce(w http.ResponseWriter, r *http.Request) {
	code, expires, err := s.auth.newNonce()
	if err != nil {
		writeFailure(w, err, "Spork could not make a login code.")
		return
	}
	// The workbench keeps its session in the storage of the origin that the
	// browser opens, and this server has one origin.
	WriteJSON(w, http.StatusOK, apitypes.NonceResponse{
		Nonce:     code,
		LoginURL:  s.origin + "/#" + apitypes.LoginCodeParameter + "=" + code,
		ExpiresAt: expires.UTC(),
	})
}

// handleSession trades a login code for a session token. The route is open:
// the login code is its secret.
//
// A code that is wrong, a code that was used and a code that is too old get
// the same answer, so the answer tells nothing about a code.
func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	var in apitypes.SessionRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	// A session of another machine keeps the stamp of the password. While the
	// password file cannot be read, that stamp is unknown, so a live login code
	// of another machine is not used: it works again when the file can be read.
	// A wrong code gets the same answer as always.
	network := !s.hosts.fromThisMachine(r.RemoteAddr)
	var stamp passwordStamp
	if network {
		stamp = s.auth.passwords.storedStamp()
		if stamp.unread != nil && s.auth.holdsNonce(in.Code) {
			writeFailure(w, stamp.unread, "Spork could not check the password file, so it did not start a session.")
			return
		}
	}
	if !s.auth.useNonce(in.Code) {
		refuseCredentials(w, apitypes.CodeInvalidLoginCode,
			"This login code does not work. A code works once, and for 60 seconds. Run 'spork open' again.")
		return
	}
	// A session records whether it was made from another machine, and
	// whether the request came over TLS.
	token, limit, err := s.auth.sessions.createFor(network, httpguard.OverTLS(r), stamp.value)
	if err != nil {
		writeFailure(w, err, "Spork could not start a session.")
		return
	}
	WriteJSON(w, http.StatusOK, apitypes.SessionResponse{Token: token, ExpiresAt: limit.UTC()})
}

// handleLogout ends the session whose token made the call. With the admin
// token and "all" in the body, it ends every session.
//
// An event stream of a session that has ended gets no further event. It
// stops before its next event, or at its next heartbeat.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	var in apitypes.LogoutRequest
	if !decodeJSON(w, r, &in, bodyCanBeLeftOut) {
		return
	}
	who := callerOf(r)
	var err error
	switch {
	case in.All && who.how == byToken:
		err = s.auth.sessions.endAll()
	case in.All:
		refuseCredentials(w, apitypes.CodeUnauthorized,
			"Only a call with the admin token can end every session. Leave \"all\" out to end this session.")
		return
	case who.how == bySession:
		err = s.auth.sessions.end(who.session)
	default:
		WriteError(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
			"The admin token is not a session, so this call has no session to end. Send {\"all\": true} to end every session.")
		return
	}
	if err != nil {
		writeFailure(w, err, "Spork ended the session, but it could not save the list of sessions. "+
			"A restart of the daemon can bring the session back.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDaemonStop(w http.ResponseWriter, r *http.Request) {
	daemon := s.services.Daemon
	if daemon == nil {
		writeNotAvailable(w, "daemon")
		return
	}
	var in apitypes.DaemonStopRequest
	if !decodeJSON(w, r, &in, bodyCanBeLeftOut) {
		return
	}
	wait := apitypes.DaemonStopWaitDefault
	if in.WaitSeconds != nil {
		wait = *in.WaitSeconds
	}
	if wait < 0 || wait > apitypes.DaemonStopWaitMax {
		WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
			fmt.Sprintf("The wait must be from 0 to %d seconds.", apitypes.DaemonStopWaitMax),
			map[string]any{"field": "wait_seconds"})
		return
	}
	inFlight, waitFor := daemon.RequestStop(time.Duration(wait)*time.Second, in.Engines)
	answer := apitypes.DaemonStopAnswer{InFlight: inFlight, WaitSeconds: int(waitFor / time.Second)}
	// The graceful shutdown of the daemon waits for this handler, so the
	// answer leaves before the connection closes.
	WriteJSON(w, http.StatusAccepted, answer)
	_ = http.NewResponseController(w).Flush()
}
