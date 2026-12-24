package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/httpguard"
)

// maxBodyBytes is the largest request body that the API reads: one mebibyte.
const maxBodyBytes = 1 << 20

// bodyTime is how long a request of the control listener may take to send
// its body. The body has at most one mebibyte, so the time is for the sender
// and not for the size.
const bodyTime = 30 * time.Second

// codeReplyAborted is the code of a chat reply that broke off after its head
// was sent. It is written to the request log only. The answer on the wire
// stays as it was sent. The gateway logs the same code for a reply that an
// engine broke off; when Spork stops and cuts a reply that cannot end with an
// error event, the gateway logs gateway_stopping instead.
const codeReplyAborted = "reply_aborted"

// statusClientClosed and codeClientClosed are the status and the code of a
// request whose client left before the answer. They are written to the request
// log only: nobody reads the answer. 499 is the number that web servers use for
// this in their logs.
const (
	statusClientClosed = 499
	codeClientClosed   = "client_closed"
)

// maxLoggedPath is the longest path that the request log holds. A path can
// be as long as the request line allows, and anybody on the machine can send
// one.
const maxLoggedPath = 256

// apiContentSecurityPolicy is the content security policy of every answer
// of the API. An answer of the API is never a document. So nothing may load
// or run when a browser shows one, and no page may show one in a frame.
const apiContentSecurityPolicy = "default-src 'none'; frame-ancestors 'none'"

// documentContentSecurityPolicy is the content security policy of every
// answer outside the API: the files of the workbench and the page for an
// unknown address. It names only the origin of the workbench. It allows no
// inline script or style, no worker and no form target.
//
// This is the one definition of the policy. The browser check in
// tools/csp-check reads the string literals of this constant, and it runs
// every page of the workbench under them. A source that a page needs is
// added here, with its reason.
const documentContentSecurityPolicy = "default-src 'none'; script-src 'self'; " +
	"style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; " +
	"worker-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// setAnswerHeaders puts the security headers on an answer, before any
// handler runs. A handler may replace a value that it sets itself. The
// static handler may set its own Cache-Control, and a route may choose its
// own Cache-Control too.
func setAnswerHeaders(h http.Header, api bool) {
	// The browser must take the content type as it is and not guess one.
	h.Set("X-Content-Type-Options", "nosniff")
	// No address of the workbench reaches another site.
	h.Set("Referrer-Policy", "no-referrer")
	// This header is not a part of CORS. It tells the browser to keep the
	// answer away from the pages of other origins, which could otherwise
	// load a file of the workbench as a script or an image.
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	// Browsers that do not know frame-ancestors know this header.
	h.Set("X-Frame-Options", "DENY")
	if !api {
		h.Set("Content-Security-Policy", documentContentSecurityPolicy)
		return
	}
	h.Set("Content-Security-Policy", apiContentSecurityPolicy)
	// An answer of the API is the state of the daemon at one moment, and it
	// can hold a session token. No cache may keep it.
	h.Set("Cache-Control", "no-store")
}

// secureAnswers puts the security headers on every answer: the answers of
// the API, the files of the workbench and every error. It runs before every
// step that can write an answer.
func secureAnswers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setAnswerHeaders(w.Header(), isAPIPath(r.URL.Path))
		next.ServeHTTP(w, r)
	})
}

// tracker records what a handler answered, for the request log and for the
// panic recovery.
type tracker struct {
	http.ResponseWriter
	// status is zero until the handler writes the header.
	status int
	// code is the code of the error answer, when the handler wrote one.
	code string
	// err is the reason why an answer could not be written as intended.
	err error
}

// WriteHeader keeps the first status and passes it on.
func (t *tracker) WriteHeader(status int) {
	if t.status == 0 {
		t.status = status
	}
	t.ResponseWriter.WriteHeader(status)
}

// Write passes the bytes on. A write without a status is a 200, as for
// every ResponseWriter.
func (t *tracker) Write(b []byte) (int, error) {
	if t.status == 0 {
		t.status = http.StatusOK
	}
	return t.ResponseWriter.Write(b)
}

// Unwrap gives the real writer to http.ResponseController, which the event
// stream uses to flush and to set deadlines.
func (t *tracker) Unwrap() http.ResponseWriter { return t.ResponseWriter }

// trackerOf finds the tracker of the request behind w, or returns nil.
func trackerOf(w http.ResponseWriter) *tracker {
	for {
		switch v := w.(type) {
		case *tracker:
			return v
		case interface{ Unwrap() http.ResponseWriter }:
			w = v.Unwrap()
		default:
			return nil
		}
	}
}

// noteError keeps the reason of a failed answer for the request log.
func noteError(w http.ResponseWriter, err error) {
	if t := trackerOf(w); t != nil && t.err == nil {
		t.err = err
	}
}

// recoverPanics turns a panic of a handler into a 500 answer in the error
// shape, and logs the stack. When the answer has started already, it can
// only log.
func (s *Server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t := &tracker{ResponseWriter: w}
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			// The net/http server uses this value to drop a connection
			// without a log entry. Pass it on.
			if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(v)
			}
			s.log.LogAttrs(r.Context(), slog.LevelError, "panic in a request handler",
				slog.String("method", r.Method),
				slog.String("path", loggedPath(r)),
				slog.String("panic", fmt.Sprint(v)),
				slog.String("stack", string(debug.Stack())),
			)
			if t.status == 0 {
				WriteError(t, http.StatusInternalServerError, apitypes.CodeInternalError,
					"Spork hit an internal error while it worked on this request. The daemon log has the details.")
			}
		}()
		next.ServeHTTP(t, r)
	})
}

// logRequests writes one log record for each request: the method, the path,
// the status and the duration.
//
// It never logs a body, a header or a query string. So no route may put a
// secret in its path.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t := trackerOf(w)
		if t == nil {
			t = &tracker{ResponseWriter: w}
			w = t
		}
		start := s.now()
		finished := false
		defer func() {
			status := t.status
			code := t.code
			if status == 0 {
				// A handler that writes nothing answers 200. A handler
				// that panics gets its 500 from recoverPanics, after this
				// function has run.
				status = http.StatusOK
				if !finished {
					status = http.StatusInternalServerError
				}
			} else if !finished && code == "" && r.Context().Err() == nil {
				// The handler stopped after its head went out, and the
				// client is still there. The log says that the reply broke
				// off. The client saw the head only, so the wire is not
				// changed. A client that left keeps the record of its
				// status.
				status = http.StatusBadGateway
				code = codeReplyAborted
			}
			if finished && status >= http.StatusInternalServerError &&
				r.Context().Err() != nil && errors.Is(t.err, context.Canceled) {
				// The work ended because the client left, so the daemon did not fail.
				status, code = statusClientClosed, codeClientClosed
			}
			attrs := []slog.Attr{
				slog.String("method", r.Method),
				slog.String("path", loggedPath(r)),
				slog.Int("status", status),
				slog.Duration("duration", s.now().Sub(start)),
			}
			if code != "" {
				attrs = append(attrs, slog.String("code", code))
			}
			if t.err != nil {
				attrs = append(attrs, slog.String("error", t.err.Error()))
			}
			s.log.LogAttrs(r.Context(), requestLevel(r, status, code), "request", attrs...)
		}()
		next.ServeHTTP(w, r)
		finished = true
	})
}

// requestLevel chooses the level of a request record. A failure of the
// daemon is an error; a service that this daemon does not have is not a
// failure. A file of the workbench is noise. A status below 500, such as
// the 499 of a client that left, is an API record at info level.
//
// A request with a foreign host or origin is noise as well. Any web page
// that is open in a browser of the machine can send such requests without
// end, and a record above the debug level for each one would fill the log
// of the daemon.
func requestLevel(r *http.Request, status int, code string) slog.Level {
	switch {
	case code == codeReplyAborted:
		return slog.LevelWarn
	case status >= http.StatusInternalServerError && status != http.StatusServiceUnavailable:
		return slog.LevelError
	case code == apitypes.CodeForbiddenHost, code == apitypes.CodeForbiddenOrigin, code == apitypes.CodeHTTPSRequired:
		return slog.LevelDebug
	case isAPIPath(r.URL.Path):
		return slog.LevelInfo
	default:
		return slog.LevelDebug
	}
}

// loggedPath returns the path of the request for the log, without the query
// string and cut to maxLoggedPath.
func loggedPath(r *http.Request) string {
	path := r.URL.Path
	if len(path) > maxLoggedPath {
		path = path[:maxLoggedPath] + "..."
	}
	return path
}

// limitBodyTime gives the body of a request a time limit. A request without a
// body gets none, so the event stream and the long answers keep no limit.
//
// The limit is a read deadline of the connection, set before every check, so
// a request that a check refuses is limited too.
//
//   - While a handler runs, net/http reads the connection to notice that the
//     client left, and a deadline that fires then cancels the request context.
//     So timedBody clears the deadline when the body has ended. net/http also
//     clears it in its background read after the body, so on HTTP/1 timedBody
//     is a second guard and not the only one.
//   - After the handler returns, net/http can still read the rest of the body.
//     That read keeps the limit, so this function does not clear the deadline
//     on return. net/http sets the read deadline again before it reads the
//     head of the next request on a kept-alive connection (conn.serve).
func (s *Server) limitBodyTime(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength == 0 {
			next.ServeHTTP(w, r)
			return
		}
		// The system enforces the deadline, so it runs on the real clock.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(s.bodyTime))
		next.ServeHTTP(w, r)
	})
}

// timedBody clears the read deadline of the connection when the body has
// ended. Until then the deadline limits the body. After it, a handler that
// still works must not be cut.
type timedBody struct {
	io.ReadCloser
	rc *http.ResponseController
}

// Read passes the bytes on. At the end of the body it clears the deadline.
func (b timedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		_ = b.rc.SetReadDeadline(time.Time{})
	}
	return n, err
}

// checkHost refuses a request whose Host header does not name this server.
//
// This stops DNS rebinding: a web page makes its own name resolve to
// 127.0.0.1, and the browser then treats this server as a part of that page.
// The browser still sends the name of the page in the Host header.
//
// On loopback the server has one host: 127.0.0.1 with the control port,
// which is the one address that the control listener binds. On every
// address it also has each IPv4 address of the machine and each further
// address of network.addresses, each with the port (hostRules). The host name
// of the machine is no host. The names localhost and
// [::1] are never hosts of the server. They can lead a browser to another
// program: one that listens on the IPv6 loopback address with the same
// port. Such a program could serve its own page under the name, and pass
// the requests of that page on to this server. So the server gives no proof,
// no session and no answer of the API under any other host.
//
// A person can still type localhost. A request for a page under that name
// is sent on to the one address, so the browser ends at the real origin.
func (s *Server) checkHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.hosts.allowedHost(r.Host) {
			next.ServeHTTP(w, r)
			return
		}
		// A page of this machine under an alias is sent on to the one origin. A
		// request from another machine gets no redirect to an address of this
		// machine: it is refused.
		if location, ok := s.sendOn(r); ok && s.hosts.local(r) {
			h := w.Header()
			h.Set("Location", location)
			// A browser must ask again each time, so the answer never
			// outlives the daemon that gave it.
			h.Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		message := "Spork does not answer under this address. Open " + s.origin + " on the machine that runs Spork."
		if s.hosts.network {
			// The message names the setting and no address: a page under DNS
			// rebinding can read it.
			message += " From another device, use a Network address that spork status lists. An address that forwards to that machine must be in network.addresses."
		}
		WriteError(w, http.StatusForbidden, apitypes.CodeForbiddenHost, message)
	})
}

// checkTransport keeps plain HTTP to this machine in network mode. A page load
// over plain HTTP from another machine is sent to the same address over HTTPS
// when the listener serves TLS. Every other plain request from another machine
// is refused with https_required, so neither the password nor a session token
// crosses the network in the clear. A request over TLS, and a request of this
// machine, go on. checkHost has checked the Host value already.
//
// The redirect is a 307 and not a 308: a browser keeps a 308 for good, and the
// redirect must end when network mode ends.
func (s *Server) checkTransport(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hosts.network || httpguard.OverTLS(r) || s.hosts.local(r) {
			next.ServeHTTP(w, r)
			return
		}
		target := r.URL.RequestURI()
		// A page load has no body. A GET or HEAD with one is not a page load.
		hasBody := r.ContentLength != 0 || len(r.TransferEncoding) > 0
		pageLoad := (r.Method == http.MethodGet || r.Method == http.MethodHead) && !hasBody &&
			!isAPIPath(r.URL.Path) && strings.HasPrefix(target, "/")
		if s.certs != nil && pageLoad {
			h := w.Header()
			h.Set("Location", "https://"+r.Host+target)
			h.Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		message := "Spork answers other devices over HTTPS only. Open https://" + r.Host + "/ in the browser."
		if s.certs == nil {
			message = "Spork answers other devices over HTTPS only, and its certificate is not ready. Open the workbench on the machine that runs Spork, and see the daemon log."
		}
		WriteError(w, http.StatusForbidden, apitypes.CodeHTTPSRequired, message)
	})
}

// sendOn returns the address at the origin of the server for a request that
// asks for a page of the workbench under an alias of the server. It returns
// false for every other request. Only a request that reads gets the address,
// and no request of the API.
//
// The address holds the path and the query of the request as they came, so
// the browser opens the same page. A browser keeps the fragment of an
// address by itself, and with it a login code.
func (s *Server) sendOn(r *http.Request) (location string, ok bool) {
	if !httpguard.AllowedHost(r.Host, s.aliases) {
		return "", false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return "", false
	}
	if isAPIPath(r.URL.Path) {
		return "", false
	}
	// The address of a page starts with a slash. Anything else could change
	// the host of the new address.
	target := r.URL.RequestURI()
	if !strings.HasPrefix(target, "/") {
		return "", false
	}
	return s.origin + target, true
}

// checkOrigin refuses a request of the API that a page of another origin
// sends. Another origin is another site, and also another port of this
// machine.
//
// The Origin header, when there is one, must be an origin of this
// server. The Sec-Fetch-Site header, which a browser adds and a page cannot
// change, must not say that the request crosses an origin. A request with
// neither header comes from a program that is not a browser, and
// authentication decides about it.
//
// A page of another origin has no credential to send: the browser adds no
// Authorization header by itself, and the API reads no cookie. These checks
// are the second line. They also keep such a page away from the routes that
// need no sign-in.
//
// A preflight gets 405 and no CORS header, so a browser sends no request
// that needs one.
func (s *Server) checkOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			WriteError(w, http.StatusMethodNotAllowed, apitypes.CodeMethodNotAllowed,
				"The admin API does not answer OPTIONS requests. It allows no requests from other origins.")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !s.hosts.allowedOrigin(origin, httpguard.OverTLS(r)) {
			s.refuseOrigin(w)
			return
		}
		if httpguard.CrossOriginFetch(r.Header.Get("Sec-Fetch-Site")) {
			s.refuseOrigin(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// refuseOrigin answers a request that comes from a page of another origin.
func (s *Server) refuseOrigin(w http.ResponseWriter) {
	WriteError(w, http.StatusForbidden, apitypes.CodeForbiddenOrigin,
		"The admin API takes requests only from the workbench at "+s.origin+
			" and from programs on this machine that have the admin token.")
}

// checkBody refuses a body that is not JSON or is too large, before a
// handler reads it.
//
// The content type must be application/json when the request has a body.
// It must not be anything else when the request has no body either: an HTML
// form always names its type, also when it is empty. A page of another site
// can send a form without a preflight, but it cannot send JSON.
func (s *Server) checkBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The length is -1 when the client does not announce it.
		hasBody := r.ContentLength != 0
		if contentType := r.Header.Get("Content-Type"); hasBody || contentType != "" {
			if !httpguard.JSONContentType(contentType) {
				WriteError(w, http.StatusUnsupportedMediaType, apitypes.CodeUnsupportedMediaType,
					"The admin API takes JSON only. Send the body with the content type application/json.")
				return
			}
		}
		// The gateway limits a chat body itself: a chat with an image is
		// larger than any other body of the API. It answers in the shape of
		// the OpenAI API. Nothing reads the body before dispatch checks the
		// session.
		if r.Method == http.MethodPost && r.URL.Path == chatRoutePath {
			next.ServeHTTP(w, r)
			return
		}
		if r.ContentLength > maxBodyBytes {
			writeTooLarge(w)
			return
		}
		if hasBody {
			// A handler that reads the body without DecodeJSON gets the
			// same limit.
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
			// The time limit of the body ends with the body.
			r.Body = timedBody{ReadCloser: r.Body, rc: http.NewResponseController(w)}
		}
		next.ServeHTTP(w, r)
	})
}
