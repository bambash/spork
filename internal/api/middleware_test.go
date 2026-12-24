package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/chats"
	"github.com/bambash/spork/internal/notify"
	"github.com/bambash/spork/internal/webui"
)

// changeRoute adds a route that changes something, and returns a function
// that tells how often it ran. A refused request must never reach it.
func changeRoute(h *harness, pattern string) (calls func() int) {
	count := 0
	h.srv.route(pattern, session, func(w http.ResponseWriter, r *http.Request) {
		count++
		w.WriteHeader(http.StatusNoContent)
	})
	return func() int { return count }
}

// The server has one host: the address that its listener binds, with the
// control port. Every other host is refused, on the API and on the files of
// the workbench.
func TestHostCheck(t *testing.T) {
	tests := []struct {
		name    string
		host    string
		allowed bool
	}{
		{"the address of the server", "127.0.0.1:7776", true},

		{"DNS rebinding: the name of a web page that resolves to loopback", "attacker.example:7776", false},
		{"DNS rebinding: a name that starts like localhost", "localhost.attacker.example:7776", false},
		{"DNS rebinding: a name that starts like the loopback address", "127.0.0.1.attacker.example:7776", false},
		{"DNS rebinding: a name under localhost", "attacker.localhost:7776", false},
		{"DNS rebinding: a name with the default port", "attacker.example", false},
		{"another program on the IPv6 loopback address", "[::1]:7776", false},
		{"the IPv6 loopback address written out", "[0:0:0:0:0:0:0:1]:7776", false},
		{"the IPv6 loopback address without the port", "[::1]", false},
		{"the address on another port", "127.0.0.1:7777", false},
		{"the address without the port", "127.0.0.1", false},
		{"the address with the default port", "127.0.0.1:80", false},
		{"localhost without the port", "localhost", false},
		{"localhost on another port", "localhost:7777", false},
		{"localhost with a dot at the end", "localhost.:7776", false},
		{"another loopback address", "127.0.0.2:7776", false},
		{"the wildcard address", "0.0.0.0:7776", false},
		{"an address of the local network", "192.168.1.20:7776", false},
		{"no host", "", false},
	}
	// The check covers the API and the files of the workbench.
	paths := []string{"/api/v1/ping", "/api/v1/auth/session", "/", "/models/some-model", "/assets/app-1a2b3c.js"}

	h := newHarness(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, path := range paths {
				rec := h.serve(request(http.MethodGet, path, withHost(tt.host)))
				if tt.allowed {
					if rec.Code == http.StatusForbidden || rec.Code == http.StatusTemporaryRedirect {
						t.Errorf("GET %s with the host %q was not answered: %d %s", path, tt.host, rec.Code, rec.Body.String())
					}
					continue
				}
				info := wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
				if !strings.Contains(info.Message, testOrigin) {
					t.Errorf("message = %q, want it to name the right address %s", info.Message, testOrigin)
				}
				if strings.Contains(rec.Body.String(), "workbench:") {
					t.Errorf("GET %s with the host %q got the workbench", path, tt.host)
				}
				if got := rec.Header().Get("Location"); got != "" {
					t.Errorf("GET %s with the host %q was sent on to %q", path, tt.host, got)
				}
			}
		})
	}
}

// Another user of the machine binds the IPv6 loopback address with the
// control port: the system allows it, because the daemon binds 127.0.0.1
// only. A browser that opens localhost or [::1] with that port can reach
// that program. Its page has the origin of the name, and it can pass the
// requests of that page on to the daemon with the same Host header. So the
// daemon answers nothing under the IPv6 address: no page, no file and no
// route of the API.
func TestRequestUnderTheIPv6LoopbackAddressIsRefused(t *testing.T) {
	h := newHarness(t)
	sessionToken := h.signIn()
	calls := changeRoute(h, "POST /api/v1/test/thing")
	const host = "[::1]:7776"
	ownPage := []func(*http.Request){withHost(host), withHeader("Origin", "http://"+host), withHeader("Sec-Fetch-Site", "same-origin")}

	requests := map[string]*http.Request{
		"a page load":                          request(http.MethodGet, "/", withHost(host)),
		"a page load with a query":             request(http.MethodGet, "/models/some-model?tab=files", withHost(host)),
		"a file of the workbench":              request(http.MethodGet, "/assets/app-1a2b3c.js", withHost(host)),
		"a HEAD of the page":                   request(http.MethodHead, "/", withHost(host)),
		"a ping":                               request(http.MethodGet, "/api/v1/ping", withHost(host)),
		"a ping with a challenge":              pingWith(newChallenge(t), withHost(host)),
		"a read with the admin token":          request(http.MethodGet, "/api/v1/meta", withHost(host), withBearer(h.token)),
		"a read with a session token":          request(http.MethodGet, "/api/v1/meta", append(ownPage, withBearer(sessionToken))...),
		"a change with a session token":        request(http.MethodPost, "/api/v1/test/thing", append(ownPage, withBearer(sessionToken))...),
		"the trade of a login code":            tradeRequest(h.nonce().Nonce, ownPage...),
		"a request for a login code":           request(http.MethodPost, "/api/v1/auth/nonce", withHost(host), withBearer(h.token)),
		"the event stream":                     request(http.MethodGet, "/api/v1/events", append(ownPage, withBearer(sessionToken))...),
		"a stop of the daemon":                 request(http.MethodPost, "/api/v1/daemon/stop", withHost(host), withBearer(h.token)),
		"a preflight":                          request(http.MethodOptions, "/api/v1/meta", ownPage...),
		"a page load, the address written out": request(http.MethodGet, "/", withHost("[0:0:0:0:0:0:0:1]:7776")),
	}
	for name, req := range requests {
		t.Run(name, func(t *testing.T) {
			rec := h.serve(req)
			info := wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
			if !strings.Contains(info.Message, testOrigin) {
				t.Errorf("message = %q, want it to name the right address %s", info.Message, testOrigin)
			}
			if got := rec.Header().Get("Location"); got != "" {
				t.Errorf("the request was sent on to %q", got)
			}
			for _, part := range []string{"workbench:", `"token"`, `"proof"`, `"nonce"`, `"app"`, `"version"`} {
				if strings.Contains(rec.Body.String(), part) {
					t.Errorf("the refused answer holds %s: %s", part, rec.Body.String())
				}
			}
		})
	}
	if calls() != 0 || h.daemon.Stops() != 0 || h.sessionCount() != 1 || h.hub.Subscribers() != 0 {
		t.Error("a request under the IPv6 loopback address reached a route")
	}
}

// A person types localhost with the control port. The daemon does not answer
// under that name, because another program can answer under it. It sends
// the browser on to its one address, with the path and the query of the
// request, so the person lands on the page that they asked for at the real
// origin.
func TestPageLoadUnderLocalhostIsSentOnToTheRealOrigin(t *testing.T) {
	h := newHarness(t)
	tests := []struct {
		name   string
		target string
		want   string
	}{
		{"the first page", "/", "http://127.0.0.1:7776/"},
		{"a page with a path", "/models/some-model", "http://127.0.0.1:7776/models/some-model"},
		{"a page with a path and a query", "/models/some-model?tab=files&sort=size", "http://127.0.0.1:7776/models/some-model?tab=files&sort=size"},
		{"a query without a path", "/?tab=files", "http://127.0.0.1:7776/?tab=files"},
		{"an empty query", "/models?", "http://127.0.0.1:7776/models?"},
		{"a file of the workbench", "/assets/app-1a2b3c.js", "http://127.0.0.1:7776/assets/app-1a2b3c.js"},
		{"escapes in the path and the query", "/models/a%20b%2Fc?q=%26%3D+x", "http://127.0.0.1:7776/models/a%20b%2Fc?q=%26%3D+x"},
		{"a path that only starts like the API", "/apiary?x=1", "http://127.0.0.1:7776/apiary?x=1"},
		// The new address starts with the origin of the server, so a path
		// cannot name another host.
		{"a path with two slashes in front", "//attacker.example/x", "http://127.0.0.1:7776//attacker.example/x"},
		{"a path that holds an address", "/http://attacker.example/", "http://127.0.0.1:7776/http://attacker.example/"},
		{"a path with a user name mark", "/@attacker.example/", "http://127.0.0.1:7776/@attacker.example/"},
	}
	for _, tt := range tests {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			for _, host := range []string{"localhost:7776", "LocalHost:7776"} {
				t.Run(tt.name+" "+method+" "+host, func(t *testing.T) {
					// A page load that follows a link of another site carries
					// these headers. They do not change the answer.
					req := httptest.NewRequest(method, tt.target, nil)
					req.Host = host
					req.Header.Set("Sec-Fetch-Site", "cross-site")
					req.Header.Set("Sec-Fetch-Mode", "navigate")

					rec := h.serve(req)
					wantStatus(t, rec, http.StatusTemporaryRedirect)
					wantHeaders(t, rec.Header(), map[string]string{
						"Location":      tt.want,
						"Cache-Control": "no-store",
					})
					if rec.Body.Len() != 0 {
						t.Errorf("body = %q, want none: nothing of the workbench is served under localhost", rec.Body.String())
					}
				})
			}
		}
	}

	// The real HTTP parser reads the request line, so the address is sent on
	// as it came over the wire.
	t.Run("over a connection", func(t *testing.T) {
		s := newServed(t, nil)
		port := s.host[strings.LastIndex(s.host, ":"):]
		noRedirect := &http.Client{
			Transport:     s.client.Transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		req, err := http.NewRequest(http.MethodGet, s.url+"/models/a%20b%2Fc?tab=files&q=%26", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "localhost" + port
		resp, err := noRedirect.Do(req)
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusTemporaryRedirect {
			t.Fatalf("status = %d, want 307", resp.StatusCode)
		}
		if got, want := resp.Header.Get("Location"), "http://"+s.host+"/models/a%20b%2Fc?tab=files&q=%26"; got != want {
			t.Errorf("Location = %q, want %q", got, want)
		}
		wantDocumentHeaders(t, resp.Header)

		// A browser follows the redirect and gets the page from the real
		// origin.
		resp, body := s.get(strings.TrimPrefix(resp.Header.Get("Location"), "http://"+s.host))
		if resp.StatusCode != http.StatusOK || body != "workbench:/models/a b/c" {
			t.Errorf("the target of the redirect answers %d %q, want the page of the workbench", resp.StatusCode, body)
		}
	})
}

// Only a page load is sent on. Under localhost the daemon gives no proof, no
// session and no answer of the API, and it takes no request that changes
// something: another program can serve a page under that name and pass the
// requests of the page on to the daemon.
func TestNothingButAPageLoadIsAnsweredUnderLocalhost(t *testing.T) {
	h := newHarness(t)
	sessionToken := h.signIn()
	calls := changeRoute(h, "POST /api/v1/test/thing")
	const host = "localhost:7776"
	ownPage := []func(*http.Request){withHost(host), withHeader("Origin", "http://"+host), withHeader("Sec-Fetch-Site", "same-origin")}

	requests := map[string]*http.Request{
		"a ping":                             request(http.MethodGet, "/api/v1/ping", withHost(host)),
		"a HEAD of the ping":                 request(http.MethodHead, "/api/v1/ping", withHost(host)),
		"a read with the admin token":        request(http.MethodGet, "/api/v1/meta", withHost(host), withBearer(h.token)),
		"a read with a session token":        request(http.MethodGet, "/api/v1/meta", append(ownPage, withBearer(sessionToken))...),
		"a change with a session token":      request(http.MethodPost, "/api/v1/test/thing", append(ownPage, withBearer(sessionToken))...),
		"a request for a login code":         request(http.MethodPost, "/api/v1/auth/nonce", withHost(host), withBearer(h.token)),
		"the event stream":                   request(http.MethodGet, "/api/v1/events", append(ownPage, withBearer(sessionToken))...),
		"a sign-out":                         logout(sessionToken, "", ownPage...),
		"a stop of the daemon":               request(http.MethodPost, "/api/v1/daemon/stop", withHost(host), withBearer(h.token)),
		"a preflight":                        request(http.MethodOptions, "/api/v1/meta", ownPage...),
		"a path of the API without a route":  request(http.MethodGet, "/api/v1/nothing", withHost(host)),
		"the root of the API":                request(http.MethodGet, "/api", withHost(host)),
		"a path of the API with an escape":   request(http.MethodGet, "/%61pi/v1/ping", withHost(host)),
		"a POST to a page":                   request(http.MethodPost, "/", withHost(host)),
		"a PUT to a page":                    request(http.MethodPut, "/models/some-model", withHost(host)),
		"a DELETE of a page":                 request(http.MethodDelete, "/models/some-model", withHost(host)),
		"an OPTIONS request for a page":      request(http.MethodOptions, "/", withHost(host)),
		"a page load without the port":       request(http.MethodGet, "/", withHost("localhost")),
		"a page load on another port":        request(http.MethodGet, "/", withHost("localhost:7777")),
		"a page load with a dot in the name": request(http.MethodGet, "/", withHost("localhost.:7776")),
		"a page load under a longer name":    request(http.MethodGet, "/", withHost("localhost.attacker.example:7776")),
		"a page load under a look-alike":     request(http.MethodGet, "/", withHost("localho\u017ft:7776")),
	}
	for name, req := range requests {
		t.Run(name, func(t *testing.T) {
			rec := h.serve(req)
			info := wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
			if !strings.Contains(info.Message, testOrigin) {
				t.Errorf("message = %q, want it to name the right address %s", info.Message, testOrigin)
			}
			if got := rec.Header().Get("Location"); got != "" {
				t.Errorf("the request was sent on to %q", got)
			}
			for _, part := range []string{"workbench:", `"token"`, `"proof"`, `"nonce"`, `"app"`, `"version"`} {
				if strings.Contains(rec.Body.String(), part) {
					t.Errorf("the refused answer holds %s: %s", part, rec.Body.String())
				}
			}
		})
	}
	if calls() != 0 || h.daemon.Stops() != 0 || h.hub.Subscribers() != 0 {
		t.Error("a request under localhost reached a route")
	}
	// The sign-out did not run.
	wantSignedIn(t, h, withBearer(sessionToken))
}

// A page that another program serves under localhost holds a login code:
// it took the code from the fragment of the address that a person opened
// under the wrong name. It trades the code through its own server, which
// passes the request on with the Host header of the page. The daemon gives
// no session under that host, and the code is not used up.
func TestLoginCodeTradedUnderLocalhostIsRefused(t *testing.T) {
	h := newHarness(t)
	nonce := h.nonce()
	for _, host := range []string{"localhost:7776", "LOCALHOST:7776", "[::1]:7776"} {
		for name, changes := range map[string][]func(*http.Request){
			"from its own page": {withHost(host), withHeader("Origin", "http://"+strings.ToLower(host)), withHeader("Sec-Fetch-Site", "same-origin")},
			// The relay can leave out the headers of the browser, or write
			// the ones of the workbench.
			"without the headers of a browser":  {withHost(host), func(r *http.Request) { r.Header.Del("Origin"); r.Header.Del("Sec-Fetch-Site") }},
			"with the origin of the real pages": {withHost(host), withHeader("Origin", testOrigin)},
		} {
			t.Run(host+" "+name, func(t *testing.T) {
				rec := h.serve(tradeRequest(nonce.Nonce, changes...))
				info := wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
				if !strings.Contains(info.Message, testOrigin) {
					t.Errorf("message = %q, want it to name the right address %s", info.Message, testOrigin)
				}
				if strings.Contains(rec.Body.String(), `"token"`) {
					t.Errorf("the refused trade answers with a session: %s", rec.Body.String())
				}
			})
		}
	}
	if got := h.sessionCount(); got != 0 {
		t.Fatalf("the server holds %d sessions after refused trades, want 0", got)
	}

	// A page under localhost that sends the trade to the right address is a
	// page of another origin.
	rec := h.serve(tradeRequest(nonce.Nonce, withHeader("Origin", "http://localhost:7776"), withHeader("Sec-Fetch-Site", "cross-site")))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)

	// The code still works for the workbench at the real origin.
	h.trade(nonce.Nonce)
}

// The admin token does not open the server under a foreign name: the Host
// check comes before authentication.
func TestHostCheckComesBeforeTheToken(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", withHost("attacker.example:7776"), withBearer(h.token)))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
}

// The host of the server always holds the port, also the port 80. A browser
// leaves the port 80 out of the Host header and out of the Origin header, so
// a daemon on the control port 80 serves a program and no browser.
func TestHostCheckNeedsThePortAlsoOnTheDefaultPort(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.ControlPort = 80 })
	tests := []struct {
		host    string
		allowed bool
	}{
		{"127.0.0.1:80", true},
		{"127.0.0.1", false},
		{"localhost", false},
		{"localhost:80", false},
		{"[::1]", false},
		{"[::1]:80", false},
		{"attacker.example", false},
		{"attacker.example:80", false},
		{"127.0.0.1:7776", false},
	}
	for _, tt := range tests {
		rec := h.serve(request(http.MethodGet, "/api/v1/ping", withHost(tt.host)))
		if tt.allowed {
			wantStatus(t, rec, http.StatusOK)
		} else {
			wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
		}
	}
	// The one origin holds the port as well.
	rec := h.serve(request(http.MethodGet, "/api/v1/ping", withHost("127.0.0.1:80"), withHeader("Origin", "http://127.0.0.1:80")))
	wantStatus(t, rec, http.StatusOK)
	rec = h.serve(request(http.MethodGet, "/api/v1/ping", withHost("127.0.0.1:80"), withHeader("Origin", "http://127.0.0.1")))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)
}

// A request line can name a host of its own. The host of the request line
// wins over the Host header, so a client cannot show one name to the check
// and another one to a proxy. This test needs the real HTTP parser, so it
// opens a listener on a port that the system chooses.
func TestHostCheckReadsTheHostOfTheRequestLine(t *testing.T) {
	ts := httptest.NewUnstartedServer(nil)
	port := ts.Listener.Addr().(*net.TCPAddr).Port
	h := newHarness(t, func(o *Options) { o.ControlPort = port })
	ts.Config.Handler = h.srv.Handler()
	ts.Start()
	defer ts.Close()
	address := ts.Listener.Addr().String()

	// send writes one request by hand and returns the status of the answer.
	send := func(requestLine, host string) int {
		t.Helper()
		conn, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatalf("connect to the test server: %v", err)
		}
		defer conn.Close()
		fmt.Fprintf(conn, "%s\r\nHost: %s\r\nConnection: close\r\n\r\n", requestLine, host)
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatalf("read the answer: %v", err)
		}
		defer resp.Body.Close()
		wantNoCORS(t, resp.Header)
		return resp.StatusCode
	}

	if got := send("GET /api/v1/ping HTTP/1.1", address); got != http.StatusOK {
		t.Errorf("a plain request: status = %d, want 200", got)
	}
	if got := send("GET http://attacker.example/api/v1/ping HTTP/1.1", address); got != http.StatusForbidden {
		t.Errorf("a request line with a foreign host: status = %d, want 403", got)
	}
	if got := send("GET /api/v1/ping HTTP/1.1", "attacker.example"); got != http.StatusForbidden {
		t.Errorf("a foreign Host header: status = %d, want 403", got)
	}
}

func TestOriginCheck(t *testing.T) {
	const (
		nothing      = ""
		adminToken   = "the admin token"
		sessionToken = "a session token"
	)
	tests := []struct {
		name      string
		method    string
		by        string
		origin    string
		fetchSite string
		// wantRuns says that the request reaches the route.
		wantRuns bool
	}{
		// What must work.
		{"a program with the admin token", http.MethodPost, adminToken, "", "", true},
		{"a program with a session token", http.MethodPost, sessionToken, "", "", true},
		{"the workbench changes something", http.MethodPost, sessionToken, testOrigin, "same-origin", true},
		{"the workbench in a browser without fetch metadata", http.MethodPost, sessionToken, testOrigin, "", true},
		{"the workbench with its origin in capitals", http.MethodPost, sessionToken, "HTTP://127.0.0.1:7776", "same-origin", true},
		{"the workbench reads", http.MethodGet, sessionToken, "", "same-origin", true},
		{"a request that the browser starts by itself", http.MethodGet, sessionToken, "", "none", true},
		{"the workbench deletes something", http.MethodDelete, sessionToken, testOrigin, "same-origin", true},

		// What must not. A page of another origin has no token to send. Each
		// of these requests carries one all the same: the checks on the
		// origin must hold without the help of authentication.
		{"cross-site POST from a web page", http.MethodPost, sessionToken, "https://attacker.example", "cross-site", false},
		{"cross-site POST from a browser without fetch metadata", http.MethodPost, sessionToken, "https://attacker.example", "", false},
		{"cross-site POST that even holds the admin token", http.MethodPost, adminToken, "https://attacker.example", "cross-site", false},
		{"cross-site POST that hides its origin", http.MethodPost, sessionToken, "", "cross-site", false},
		{"cross-site POST from a sandboxed frame (Origin: null)", http.MethodPost, sessionToken, "null", "cross-site", false},
		// Another program can answer under these two names with the port of
		// the server, so a page under them is a page of another origin.
		{"a page under localhost with the port of the server", http.MethodPost, sessionToken, "http://localhost:7776", "cross-site", false},
		{"a page under localhost in a browser without fetch metadata", http.MethodPost, sessionToken, "http://localhost:7776", "", false},
		{"a page under localhost with the admin token", http.MethodPost, adminToken, "http://localhost:7776", "", false},
		{"a page under the IPv6 loopback address with the port of the server", http.MethodPost, sessionToken, "http://[::1]:7776", "", false},
		{"a page under localhost that reads", http.MethodGet, sessionToken, "http://localhost:7776", "", false},
		{"another local app on another port of localhost", http.MethodPost, sessionToken, "http://localhost:3000", "same-site", false},
		{"another local app on another port of the loopback address", http.MethodPost, sessionToken, "http://127.0.0.1:5173", "", false},
		{"another local app that hides its origin", http.MethodPost, sessionToken, "", "same-site", false},
		{"another local app with the admin token", http.MethodPost, adminToken, "http://127.0.0.1:5173", "same-site", false},
		{"the right address with https", http.MethodPost, sessionToken, "https://127.0.0.1:7776", "", false},
		{"an origin that starts like the right one", http.MethodPost, sessionToken, "http://127.0.0.1:7776.attacker.example", "", false},
		{"an origin with a path", http.MethodPost, sessionToken, testOrigin + "/", "", false},
		{"an unknown value of Sec-Fetch-Site", http.MethodPost, sessionToken, testOrigin, "elsewhere", false},
		{"cross-site PUT", http.MethodPut, sessionToken, "https://attacker.example", "cross-site", false},
		{"cross-site PATCH", http.MethodPatch, sessionToken, "https://attacker.example", "cross-site", false},
		{"cross-site DELETE", http.MethodDelete, sessionToken, "https://attacker.example", "cross-site", false},
		{"cross-site GET from an image or a script tag", http.MethodGet, sessionToken, "", "cross-site", false},
		{"GET from another local app", http.MethodGet, sessionToken, "", "same-site", false},
		{"cross-site GET with CORS", http.MethodGet, sessionToken, "https://attacker.example", "cross-site", false},
		{"no sign-in at all", http.MethodPost, nothing, testOrigin, "same-origin", false},
	}

	h := newHarness(t)
	signedIn := h.signIn()
	calls := map[string]func() int{}
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		calls[method] = changeRoute(h, method+" /api/v1/test/thing")
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			changes := []func(*http.Request){}
			switch tt.by {
			case adminToken:
				changes = append(changes, withBearer(h.token))
			case sessionToken:
				changes = append(changes, withBearer(signedIn))
			}
			if tt.origin != "" {
				changes = append(changes, withHeader("Origin", tt.origin))
			}
			if tt.fetchSite != "" {
				changes = append(changes, withHeader("Sec-Fetch-Site", tt.fetchSite))
			}
			before := calls[tt.method]()
			rec := h.serve(request(tt.method, "/api/v1/test/thing", changes...))
			ran := calls[tt.method]() - before

			if tt.wantRuns {
				wantStatus(t, rec, http.StatusNoContent)
				if ran != 1 {
					t.Errorf("the route ran %d times, want 1", ran)
				}
				return
			}
			if ran != 0 {
				t.Fatalf("the refused request reached the route; status %d", rec.Code)
			}
			if tt.by == nothing {
				wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
				return
			}
			wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)
		})
	}
}

// A browser adds its cookies to a request that a page of another site makes
// it send. The API reads no cookie, so such a request is signed out, with
// every header that a browser would add for the workbench itself.
func TestForgedRequestWithOnlyACookieIsSignedOut(t *testing.T) {
	h := newHarness(t)
	sessionToken := h.signIn()
	calls := changeRoute(h, "POST /api/v1/test/thing")
	cookies := []*http.Cookie{
		{Name: "spork_session", Value: sessionToken},
		{Name: "spork_session", Value: h.token},
		{Name: "session", Value: sessionToken},
		{Name: "token", Value: h.token},
		{Name: "Authorization", Value: "Bearer " + sessionToken},
	}
	for _, cookie := range cookies {
		for _, path := range []string{"/api/v1/test/thing", "/api/v1/daemon/stop", "/api/v1/auth/logout", "/api/v1/auth/nonce"} {
			rec := h.serve(request(http.MethodPost, path, withCookie(cookie),
				withHeader("Origin", testOrigin), withHeader("Sec-Fetch-Site", "same-origin")))
			wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
		}
		wantSignedOut(t, h, withCookie(cookie))
	}
	if calls() != 0 || h.daemon.Stops() != 0 {
		t.Error("a request with only a cookie reached a route")
	}
	// The session of the cookie is still there: the logout did not run.
	wantSignedIn(t, h, withBearer(sessionToken))
}

// No answer of any route sets a cookie: not a success, not an error, and
// not the sign-in itself. The harness checks every answer of every test.
// This test walks through every route, with an answer that works and with
// answers that are refused.
func TestNoAnswerOfAnyRouteSetsACookie(t *testing.T) {
	s := newServed(t, func(h *harness) {
		h.srv.services.Chat = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "{}")
		})
	})
	// The server holds the service for the whole test, and no request is
	// running yet.
	s.srv.services.Machine = &fakeMachine{profile: fullProfile()}
	s.srv.services.Fleet = &stubFleet{}
	s.srv.services.Fit = &stubFit{}
	s.srv.services.Vitals = &fakeVitals{}
	s.srv.services.Doctor = &fakeDoctor{}
	s.srv.services.Usage = &fakeUsage{}
	s.srv.services.GatewaySettings = &stubGatewaySettings{
		out: apitypes.GatewaySettings{Host: "127.0.0.1", Port: 7775, BoundAddr: "127.0.0.1:7775", ClientURLs: []string{}},
	}
	s.srv.services.GatewayKeys = &stubGatewayKeys{}
	s.srv.services.ModelFolders = &stubModelFolders{out: apitypes.ModelFolders{ExtraDirs: []string{}}}
	s.srv.services.Engines = &stubEngines{out: apitypes.EnginesResponse{Engines: []apitypes.Engine{}}}
	s.srv.services.EngineFolders = &stubEngineFolders{out: apitypes.EngineFolders{Dirs: []string{}}}
	s.srv.services.Bench = &fakeBench{list: apitypes.BenchListResponse{Results: []apitypes.BenchSummary{}}}
	s.srv.services.Hub = &fakeHub{}
	s.srv.services.Integrations = &fakeIntegrations{}
	s.srv.services.Downloads = &fakeDownloads{}
	s.srv.services.ModelDelete = &fakeModelDelete{}
	s.srv.services.ModelStorage = &fakeModelStorage{}
	s.srv.services.ModelNotes = &fakeModelNotes{}
	s.srv.services.EngineCopies = &stubEngineCopies{}
	// The catalog holds one variant with memory facts, so the route of one
	// variant answers with a success.
	s.srv.services.Catalog = &fakeCatalog{out: apitypes.Catalog{SchemaVersion: 1, Version: 1, Families: []apitypes.CatalogFamily{{
		ID: "heron-7b", Variants: []apitypes.CatalogVariant{{
			ID: "heron-7b-q4", Format: "gguf", Quant: "Q4_K_M", Engine: "llamacpp",
			Download: &apitypes.CatalogDownload{SizeBytes: 4 << 30},
			Memory:   &apitypes.CatalogMemory{ContextTokens: 32768, Layers: 32, KVLayers: 32, KVHeads: 8, KeyDim: 128, ValueDim: 128},
		}},
	}}}}
	s.srv.services.ModelSettings = &stubModelSettings{out: fakeEngineSettings(t)}
	s.srv.services.EngineInstalls = &stubEngineInstalls{}
	s.srv.services.Prep = &stubPrep{}
	notes := notify.Open(notify.Options{Path: filepath.Join(t.TempDir(), notify.FileName)})
	note, _, err := notes.Raise(t.Context(), notify.Notice{
		Kind: apitypes.NotifyKindDownloadFinished, Key: "download_finished|d-1a2b3c4d",
		Params: map[string]string{apitypes.NotifyParamRepo: "example/tern-9b", apitypes.NotifyParamLabel: "Q4_K_M"},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.srv.services.Notifications = notes
	s.srv.services.UpdateCheck = stubUpdateCheck{}
	// A real store with one conversation, so the routes of the conversations
	// answer with what they answer for a conversation that exists.
	chatStore := chats.Open(chats.Options{Dir: filepath.Join(t.TempDir(), "chats")})
	kept, err := chatStore.Create(t.Context(), apitypes.ConversationCreateRequest{
		Title: "kept", Messages: []apitypes.ConversationMessage{},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.srv.services.Chats = chatStore
	first, second := s.signIn(), s.signIn()
	at := withHost(s.host)
	asWorkbench := func(r *http.Request) {
		r.Host = s.host
		r.Header.Set("Origin", "http://"+s.host)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	cookie := withCookie(&http.Cookie{Name: "spork_session", Value: first})

	requests := []*http.Request{
		request(http.MethodGet, "/api/v1/ping", at),
		pingWith(newChallenge(t), at),
		request(http.MethodGet, "/api/v1/meta", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/meta", asWorkbench, withBearer(first)),
		request(http.MethodGet, "/api/v1/meta", asWorkbench, withBearer(first), cookie),
		request(http.MethodGet, "/api/v1/meta", asWorkbench, cookie),
		request(http.MethodGet, "/api/v1/meta", at),
		request(http.MethodPost, "/api/v1/auth/nonce", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/auth/nonce", asWorkbench, withBearer(first)),
		// The sign-in itself.
		tradeRequest(s.nonce().Nonce, asWorkbench),
		tradeRequest("not a login code", asWorkbench),
		tradeRequest(s.nonce().Nonce, asWorkbench, cookie),
		logout(first, "", asWorkbench),
		logout(first, "", asWorkbench),
		logout(s.token, `{"all":true}`, at),
		logout(second, "", asWorkbench),
		request(http.MethodPost, "/api/v1/daemon/stop", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/daemon/stop", asWorkbench, cookie),
		request(http.MethodPost, "/api/v1/chat/completions", at, withBearer(s.token), withJSON(`{}`)),
		request(http.MethodPost, "/api/v1/chat/completions", asWorkbench, cookie, withJSON(`{}`)),
		request(http.MethodGet, "/api/v1/events?topics=Not-A-Topic", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/machine", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/machine", asWorkbench, withBearer(first), cookie),
		request(http.MethodGet, "/api/v1/vitals", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/vitals/history", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/models", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/models/fit", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/models/demo-mirepoix-9b/fit", at, withBearer(s.token), withJSON(`{"options":{}}`)),
		request(http.MethodGet, "/api/v1/models/demo-mirepoix-9b/settings", at, withBearer(s.token)),
		request(http.MethodPut, "/api/v1/models/demo-mirepoix-9b/settings", at, withBearer(s.token), withJSON(`{"options":{"load-time":0.5}}`)),
		request(http.MethodDelete, "/api/v1/models/demo-mirepoix-9b/settings", at, withBearer(s.token)),
		request(http.MethodPut, "/api/v1/models/demo-mirepoix-9b/settings/proposal", at, withBearer(s.token), withJSON(`{"ignored":true}`)),
		request(http.MethodPut, "/api/v1/models/demo-mirepoix-9b/recipes/long", at, withBearer(s.token), withJSON(`{"options":{"load-time":0.5}}`)),
		request(http.MethodDelete, "/api/v1/models/demo-mirepoix-9b/recipes/long", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/models/demo-mirepoix-9b/facts", at, withBearer(s.token)),
		request(http.MethodPut, "/api/v1/models/demo-mirepoix-9b/facts", at, withBearer(s.token), withJSON(`{"max_output_tokens":1024,"vision":null,"reasoning":null,"reasoning_levels":[]}`)),
		request(http.MethodDelete, "/api/v1/models/demo-mirepoix-9b/facts", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/fleet", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/fleet/instances", at, withBearer(s.token), withJSON(`{"model":"demo-mirepoix-9b"}`)),
		request(http.MethodDelete, "/api/v1/fleet/instances/i-abcd2345", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/fleet/instances/i-abcd2345/log", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/fleet/policy", at, withBearer(s.token)),
		request(http.MethodPut, "/api/v1/fleet/policy", at, withBearer(s.token), withJSON(`{"idle_unload_minutes":15,"pinned":[]}`)),
		request(http.MethodGet, "/api/v1/doctor", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/doctor/fixes/example-fix/preview", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/doctor/fixes/example-fix/apply", at, withBearer(s.token), withJSON(`{"token":"example-token"}`)),
		request(http.MethodPost, "/api/v1/doctor/fixes/example-fix/undo", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/usage/requests", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/usage/history", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/usage/clear", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/bench/report", at, withBearer(s.token), withJSON(`{"runs":[]}`)),
		request(http.MethodGet, "/api/v1/settings/gateway", at, withBearer(s.token)),
		request(http.MethodPut, "/api/v1/settings/gateway", at, withBearer(s.token), withJSON(`{"host":"127.0.0.1","port":7775}`)),
		request(http.MethodGet, "/api/v1/gateway/keys", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/gateway/keys", at, withBearer(s.token), withJSON(`{"name":"ci-runner","scope":"inference"}`)),
		request(http.MethodDelete, "/api/v1/gateway/keys/a1b2c3d4e5f6", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/settings/models", at, withBearer(s.token)),
		request(http.MethodPut, "/api/v1/settings/models", at, withBearer(s.token), withJSON(`{"dir":"","extra_dirs":[]}`)),
		request(http.MethodGet, "/api/v1/engines", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/engines/basalt/default", at, withBearer(s.token), withJSON(`{"id":"c-0a0b0c0d0e0f1011"}`)),
		request(http.MethodPost, "/api/v1/engines/basalt/installations/c-0a0b0c0d0e0f1011/check", at, withBearer(s.token)),
		request(http.MethodDelete, "/api/v1/engines/basalt/installations/c-0a0b0c0d0e0f1011", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/engines/basalt/releases", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/engines/basalt/installs", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/engines/basalt/installs", at, withBearer(s.token), withJSON(`{"version":"0.10.0"}`)),
		request(http.MethodDelete, "/api/v1/engines/basalt/installs/j-0a0b0c0d0e0f", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/engines/basalt/repository", at, withBearer(s.token)),
		request(http.MethodPut, "/api/v1/engines/basalt/repository", at, withBearer(s.token), withJSON(`{"repo":"","accept":false}`)),
		request(http.MethodGet, "/api/v1/settings/engines", at, withBearer(s.token)),
		request(http.MethodPut, "/api/v1/settings/engines", at, withBearer(s.token), withJSON(`{"dirs":[]}`)),
		request(http.MethodGet, "/api/v1/settings/control", at, withBearer(s.token)),
		request(http.MethodPut, "/api/v1/settings/control", at, withBearer(s.token), withJSON(`{"host":"127.0.0.1","port":7776}`)),
		request(http.MethodPut, "/api/v1/auth/password", at, withBearer(s.token), withJSON(`{"password":"an invented test password"}`)),
		request(http.MethodPost, "/api/v1/auth/password", asWorkbench, withJSON(`{"password":"an invented test password"}`)),
		request(http.MethodDelete, "/api/v1/auth/password", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/bench", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/bench", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/bench/b-20260101-000000-0a0b0c0d", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/bench/b-20260101-000000-0a0b0c0d/cancel", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/hub/search?q=heron", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/hub/repo?repo=mapleworks/heron-7b", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/hub/card?repo=mapleworks/heron-7b", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/hub/downloads", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/hub/downloads", at, withBearer(s.token), withJSON(`{"repo":"mapleworks/heron-7b","revision":"","choice":"checkpoint"}`)),
		request(http.MethodPost, "/api/v1/hub/downloads/d-0a0b0c0d/pause", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/hub/downloads/d-0a0b0c0d/resume", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/hub/downloads/d-0a0b0c0d/retry", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/hub/downloads/d-0a0b0c0d/cancel", at, withBearer(s.token), withJSON(`{"remove_files":true}`)),
		request(http.MethodGet, "/api/v1/prep", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/prep/plan", at, withBearer(s.token), withJSON(`{"model_id":"gguf-7f3a9c2e1b04","recipe_id":"gguf-deepseek41"}`)),
		request(http.MethodGet, "/api/v1/prep/jobs", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/prep/jobs", at, withBearer(s.token), withJSON(`{"model_id":"gguf-7f3a9c2e1b04","recipe_id":"gguf-deepseek41"}`)),
		request(http.MethodPost, "/api/v1/prep/jobs/p-0a0b0c0d0e0f/cancel", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/integrations", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/integrations/claude-code/preview", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/integrations/claude-code/apply", at, withBearer(s.token), withJSON(`{"token":"example-token"}`)),
		request(http.MethodPost, "/api/v1/integrations/claude-code/undo", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/integrations/claude-code/test", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/library/gguf-tern-9b-0a1b2c3d/delete/preview", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/library/gguf-tern-9b-0a1b2c3d/delete", at, withBearer(s.token), withJSON(`{"token":"example-token"}`)),
		request(http.MethodGet, "/api/v1/library/storage", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/library/notes", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/catalog", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/catalog/fit", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/catalog/fit/heron-7b-q4", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/notifications", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/notifications/"+note.ID+"/read", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/notifications/read", at, withBearer(s.token)),
		request(http.MethodDelete, "/api/v1/notifications/"+note.ID, at, withBearer(s.token)),
		request(http.MethodDelete, "/api/v1/notifications", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/settings/updates", at, withBearer(s.token)),
		request(http.MethodPut, "/api/v1/settings/updates", at, withBearer(s.token), withJSON(`{"check":false}`)),
		request(http.MethodGet, "/api/v1/chats", at, withBearer(s.token)),
		request(http.MethodPost, "/api/v1/chats", at, withBearer(s.token), withJSON(`{"title":"new","model":"","messages":[]}`)),
		request(http.MethodGet, "/api/v1/chats/"+kept.ID, at, withBearer(s.token)),
		request(http.MethodPut, "/api/v1/chats/"+kept.ID, at, withBearer(s.token), withJSON(`{"revision":1,"title":"kept","model":"","messages":[]}`)),
		request(http.MethodDelete, "/api/v1/chats/"+kept.ID, at, withBearer(s.token)),
		request(http.MethodDelete, "/api/v1/chats", at, withBearer(s.token)),
		request(http.MethodGet, "/api/v1/settings/chat", at, withBearer(s.token)),
		request(http.MethodPut, "/api/v1/settings/chat", at, withBearer(s.token), withJSON(`{"keep_history":true}`)),
		request(http.MethodGet, "/api/v1/setup", at, withBearer(s.token)),
		request(http.MethodPut, "/api/v1/setup", at, withBearer(s.token), withJSON(`{"replied":false}`)),

		request(http.MethodGet, "/api/v1/nothing", at, withBearer(s.token)),
		request(http.MethodDelete, "/api/v1/meta", at, withBearer(s.token)),
		request(http.MethodOptions, "/api/v1/meta", asWorkbench),
		request(http.MethodGet, "/api/v1/meta", withHost("attacker.example"), cookie),
		request(http.MethodPost, "/api/v1/auth/session", at, withJSON(`{}`), withHeader("Origin", "https://attacker.example"), cookie),
		request(http.MethodGet, "/", at, cookie),
		request(http.MethodGet, "/assets/app-1a2b3c.js", at),
	}
	// worked holds the routes that gave an answer of success.
	worked := map[string]bool{}
	for _, req := range requests {
		rec := s.serve(req)
		wantNoCookie(t, rec.Header())
		if _, pattern := s.srv.mux.Handler(req); pattern != "" && rec.Code >= 200 && rec.Code <= 299 {
			worked[pattern] = true
		}
	}

	// The event stream has no end, so the test reads the headers of a stream
	// that runs.
	st := s.open("")
	wantNoCookie(t, st.resp.Header)
	st.nextEvent("hello")
	worked["GET /api/v1/events"] = true

	for pattern := range s.srv.access {
		if !worked[pattern] {
			t.Errorf("the test saw no answer of success of the route %s", pattern)
		}
	}
}

// The checks on the origin also guard the routes that need no sign-in.
func TestOriginCheckCoversOpenRoutes(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/ping", withHeader("Origin", "https://attacker.example")))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)
	rec = h.serve(request(http.MethodGet, "/api/v1/ping", withHeader("Sec-Fetch-Site", "cross-site")))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenOrigin)
}

// The files of the workbench are public and are not under the origin check:
// a link from another site may open the workbench.
func TestOriginCheckLeavesTheWorkbenchFilesAlone(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(request(http.MethodGet, "/", withHeader("Sec-Fetch-Site", "cross-site")))
	wantStatus(t, rec, http.StatusOK)
}

// A browser asks before it sends a request that a plain HTML form could not
// send. The server says no to every such question, and never sends a CORS
// header, so the browser sends none of those requests from another origin.
func TestPreflightIsRefused(t *testing.T) {
	h := newHarness(t)
	calls := changeRoute(h, "POST /api/v1/test/thing")
	tests := []struct {
		name   string
		path   string
		origin string
	}{
		{"preflight of a cross-site POST with JSON", "/api/v1/test/thing", "https://attacker.example"},
		{"preflight of a cross-site read with the token", "/api/v1/meta", "https://attacker.example"},
		{"preflight from another local app", "/api/v1/daemon/stop", "http://localhost:3000"},
		{"preflight from the workbench itself", "/api/v1/meta", testOrigin},
		{"preflight of the session route", "/api/v1/auth/session", "https://attacker.example"},
		{"preflight of a path with no route", "/api/v1/nothing", "https://attacker.example"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := h.serve(request(http.MethodOptions, tt.path,
				withHeader("Origin", tt.origin),
				withHeader("Access-Control-Request-Method", "POST"),
				withHeader("Access-Control-Request-Headers", "authorization, content-type"),
			))
			wantError(t, rec, http.StatusMethodNotAllowed, apitypes.CodeMethodNotAllowed)
		})
	}
	if calls() != 0 || h.daemon.Stops() != 0 {
		t.Error("a preflight reached a route")
	}
}

// smallWorkbench is a static handler that sets no security header: the
// server must put the full set on its answers. It serves a page for every
// address that is not a file, as the workbench does for an unknown address.
func smallWorkbench() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/assets/app-1a2b3c.js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = io.WriteString(w, "console.log('workbench')")
		case path.Ext(r.URL.Path) != "":
			http.NotFound(w, r)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<!doctype html><title>workbench</title>")
		}
	})
}

// Every class of answer carries the full set of security headers, and the
// server sets them: no file of the workbench depends on the static handler
// for one. The event stream has its own test, because a stream has no end.
func TestEveryAnswerCarriesTheSecurityHeaders(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Static = smallWorkbench() })
	h.srv.route("GET /api/v1/test/panic", session, func(http.ResponseWriter, *http.Request) { panic("the pan is on fire") })
	sessionToken := h.signIn()

	// The server puts no-store on every answer of the API and on every
	// answer that it writes itself. For a file of the workbench the static
	// handler decides what a browser may keep: a file with a hash in its
	// name can stay in the cache for a long time.
	const (
		noStore = "no-store"
		notSet  = ""
	)
	tests := []struct {
		name       string
		req        *http.Request
		wantStatus int
		api        bool
		wantCache  string
	}{
		{"an answer of the API", request(http.MethodGet, "/api/v1/meta", withBearer(h.token)), 200, true, noStore},
		{"an answer of the API for the workbench", request(http.MethodGet, "/api/v1/meta", withBearer(sessionToken), withHeader("Origin", testOrigin)), 200, true, noStore},
		{"an answer of an open route", request(http.MethodGet, "/api/v1/ping"), 200, true, noStore},
		{"an answer without a body", request(http.MethodPost, "/api/v1/daemon/stop", withBearer(h.token)), 202, true, noStore},
		{"an error of the API", request(http.MethodGet, "/api/v1/meta"), 401, true, noStore},
		{"a refused origin", request(http.MethodGet, "/api/v1/meta", withHeader("Origin", "https://attacker.example")), 403, true, noStore},
		{"a refused host on a path of the API", request(http.MethodGet, "/api/v1/meta", withHost("attacker.example:7776")), 403, true, noStore},
		{"a request of the API under localhost", request(http.MethodGet, "/api/v1/ping", withHost("localhost:7776")), 403, true, noStore},
		{"a refused preflight", request(http.MethodOptions, "/api/v1/meta", withHeader("Origin", "https://attacker.example")), 405, true, noStore},
		{"a refused body", request(http.MethodPost, "/api/v1/auth/session", withBody("text/plain", "{}")), 415, true, noStore},
		{"a path of the API without a route", request(http.MethodGet, "/api/v1/nothing", withBearer(h.token)), 404, true, noStore},
		{"a panic in a route", request(http.MethodGet, "/api/v1/test/panic", withBearer(h.token)), 500, true, noStore},

		{"the page of the workbench", request(http.MethodGet, "/"), 200, false, notSet},
		{"a script file", request(http.MethodGet, "/assets/app-1a2b3c.js"), 200, false, notSet},
		{"an unknown address", request(http.MethodGet, "/models/no-such-model"), 200, false, notSet},
		{"a file that does not exist", request(http.MethodGet, "/assets/no-such-file.js"), 404, false, notSet},
		{"the page opened from a link of another site", request(http.MethodGet, "/", withHeader("Sec-Fetch-Site", "cross-site")), 200, false, notSet},
		{"a refused host on a path of the workbench", request(http.MethodGet, "/", withHost("attacker.example:7776")), 403, false, noStore},
		{"a page load under localhost that is sent on", request(http.MethodGet, "/", withHost("localhost:7776")), 307, false, noStore},
		{"a change of a page under localhost", request(http.MethodPost, "/", withHost("localhost:7776")), 403, false, noStore},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.srv.Handler().ServeHTTP(rec, tt.req)
			wantStatus(t, rec, tt.wantStatus)
			if tt.api {
				wantAPIHeaders(t, rec.Header())
			} else {
				wantDocumentHeaders(t, rec.Header())
			}
			got := rec.Header().Values("Cache-Control")
			if tt.wantCache == notSet && len(got) != 0 {
				t.Errorf("Cache-Control = %q, want none from the server", got)
			}
			if tt.wantCache != notSet && (len(got) != 1 || got[0] != tt.wantCache) {
				t.Errorf("Cache-Control = %q, want the one value %q", got, tt.wantCache)
			}
		})
	}

	// On the network, a page load over plain HTTP from another machine is
	// sent on to HTTPS, and an API request from there is refused. Both carry
	// the full set.
	network, _ := newNetworkHarness(t)
	networkTests := []struct {
		name       string
		req        *http.Request
		wantStatus int
		api        bool
	}{
		{"a page load over plain HTTP from another machine", request(http.MethodGet, "/", withHost(testMachineAddr+":7776"), withRemote(testRemote)), http.StatusTemporaryRedirect, false},
		{"an API request over plain HTTP from another machine", request(http.MethodGet, "/api/v1/meta", withHost(testMachineAddr+":7776"), withRemote(testRemote)), http.StatusForbidden, true},
	}
	for _, tt := range networkTests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			network.srv.Handler().ServeHTTP(rec, tt.req)
			wantStatus(t, rec, tt.wantStatus)
			if tt.api {
				wantAPIHeaders(t, rec.Header())
			} else {
				wantDocumentHeaders(t, rec.Header())
			}
		})
	}
}

// Without a workbench the server answers every path outside the API itself.
// These answers carry the full set as well, and so does the answer to a
// panic of the static handler.
func TestAnswersWithoutAWorkbenchCarryTheSecurityHeaders(t *testing.T) {
	none := newHarness(t, func(o *Options) { o.Static = nil })
	rec := none.serve(request(http.MethodGet, "/"))
	wantError(t, rec, http.StatusNotFound, apitypes.CodeNotFound)
	wantDocumentHeaders(t, rec.Header())

	broken := newHarness(t, func(o *Options) {
		o.Static = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("no plates") })
	})
	rec = broken.serve(request(http.MethodGet, "/assets/app-1a2b3c.js"))
	wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
	wantDocumentHeaders(t, rec.Header())
}

// The server sets the headers before the static handler runs. So a value
// that the static handler sets itself wins, and the headers that it leaves
// alone stay.
func TestStaticHandlerCanSetItsOwnHeaders(t *testing.T) {
	const ownPolicy = "default-src 'self'; img-src 'self' data:"
	h := newHarness(t, func(o *Options) {
		o.Static = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Security-Policy", ownPolicy)
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			w.Header().Set("Referrer-Policy", "same-origin")
			_, _ = io.WriteString(w, "a file of the workbench")
		})
	})
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, request(http.MethodGet, "/assets/print-pattern.svg"))
	wantStatus(t, rec, http.StatusOK)
	wantHeaders(t, rec.Header(), map[string]string{
		"Content-Security-Policy":      ownPolicy,
		"Cache-Control":                "public, max-age=31536000, immutable",
		"Referrer-Policy":              "same-origin",
		"X-Frame-Options":              "DENY",
		"X-Content-Type-Options":       "nosniff",
		"Cross-Origin-Resource-Policy": "same-origin",
	})
}

// An answer of the API must not stay in a cache, unless its route says
// otherwise.
func TestRouteCanSetItsOwnCacheControl(t *testing.T) {
	h := newHarness(t)
	h.srv.route("GET /api/v1/test/cached", session, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, max-age=60")
		w.WriteHeader(http.StatusNoContent)
	})
	rec := httptest.NewRecorder()
	h.srv.Handler().ServeHTTP(rec, request(http.MethodGet, "/api/v1/test/cached", withBearer(h.token)))
	wantStatus(t, rec, http.StatusNoContent)
	wantHeaders(t, rec.Header(), map[string]string{
		"Cache-Control":           "private, max-age=60",
		"Content-Security-Policy": wantAPIPolicy,
	})
}

// The workbench is tested in a browser against the policy that this server
// sets for every answer outside the API. This test holds the constants to
// the text of the tests, and it runs the paths of a build through the server.
// Every answer carries the full set, each header once.
func TestTheRealWorkbenchCarriesTheDocumentPolicy(t *testing.T) {
	if documentContentSecurityPolicy != wantDocumentPolicy || apiContentSecurityPolicy != wantAPIPolicy {
		t.Error("a policy of this package differs from the text in the tests")
	}
	build := webui.NewHandler(fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><title>workbench</title>")},
		"favicon.svg":          {Data: []byte("<svg/>")},
		"assets/app-1a2b3c.js": {Data: []byte("console.log('workbench')")},
	})
	h := newHarness(t, func(o *Options) { o.Static = build })
	for path, status := range map[string]int{
		"/":                        http.StatusOK,
		"/index.html":              http.StatusOK,
		"/favicon.svg":             http.StatusOK,
		"/assets/app-1a2b3c.js":    http.StatusOK,
		"/models/no-such-model":    http.StatusOK,
		"/assets/no-such-file.js":  http.StatusNotFound,
		"/api/v1/meta":             http.StatusUnauthorized,
		"/api/v1/no-such-route.js": http.StatusUnauthorized,
	} {
		rec := h.serve(request(http.MethodGet, path))
		wantStatus(t, rec, status)
		if isAPIPath(path) {
			wantAPIHeaders(t, rec.Header())
		} else {
			wantDocumentHeaders(t, rec.Header())
		}
	}
}

// A workbench that is not built still answers with the policy of the
// workbench. The notice is a page of its own, so it is held to the same text.
func TestEmptyBuildAnswersWithTheDocumentPolicy(t *testing.T) {
	h := newHarness(t, func(o *Options) {
		o.Static = webui.NewHandler(fstest.MapFS{".gitkeep": {Data: []byte("keep")}})
	})
	rec := h.serve(request(http.MethodGet, "/"))
	wantStatus(t, rec, http.StatusOK)
	wantDocumentHeaders(t, rec.Header())
}

// The document policy names only the origin of the workbench. It allows no
// source from anywhere else, and no directive shows twice.
func TestDocumentPolicyNamesOnlyTheOwnOrigin(t *testing.T) {
	seen := map[string]bool{}
	for _, directive := range strings.Split(documentContentSecurityPolicy, ";") {
		fields := strings.Fields(directive)
		if len(fields) == 0 {
			t.Fatalf("the policy has an empty directive: %q", documentContentSecurityPolicy)
		}
		name := fields[0]
		if seen[name] {
			t.Errorf("the policy names %s twice", name)
		}
		seen[name] = true
		for _, source := range fields[1:] {
			if source != "'self'" && source != "'none'" {
				t.Errorf("%s allows %s, which is not the origin of the workbench", name, source)
			}
		}
	}
	for _, name := range []string{"default-src", "script-src", "style-src", "img-src", "font-src", "connect-src", "worker-src", "base-uri", "form-action", "frame-ancestors"} {
		if !seen[name] {
			t.Errorf("the policy lacks %s", name)
		}
	}
}

// echoInput is the body that the echo route of the tests takes.
type echoInput struct {
	Name  string   `json:"name"`
	Count int      `json:"count"`
	Tags  []string `json:"tags"`
	Inner struct {
		Flag bool `json:"flag"`
	} `json:"inner"`
}

// echoRoute adds a route that decodes its body and answers with it.
func echoRoute(h *harness) (calls func() int) {
	count := 0
	h.srv.route("POST /api/v1/test/echo", session, func(w http.ResponseWriter, r *http.Request) {
		count++
		var in echoInput
		if !DecodeJSON(w, r, &in) {
			return
		}
		WriteJSON(w, http.StatusOK, in)
	})
	return func() int { return count }
}

func TestBodyMustBeJSON(t *testing.T) {
	const body = `{"name":"spatula","count":2}`
	tests := []struct {
		name        string
		contentType string
		body        string
		wantStatus  int
	}{
		{"JSON", "application/json", body, http.StatusOK},
		{"JSON with a charset", "application/json; charset=utf-8", body, http.StatusOK},
		{"JSON with the type in capitals", "Application/JSON", body, http.StatusOK},

		// An HTML form can send these three types to any site without a
		// preflight. With text/plain it can even send a body that reads as
		// JSON.
		{"a form post with text/plain", "text/plain", `{"name":"spatula","count":2,"pad":"="}`, http.StatusUnsupportedMediaType},
		{"a form post with URL encoding", "application/x-www-form-urlencoded", "name=spatula&count=2", http.StatusUnsupportedMediaType},
		{"a form post with multipart", "multipart/form-data; boundary=x", "--x\r\n\r\n" + body + "\r\n--x--\r\n", http.StatusUnsupportedMediaType},
		{"an empty form post", "application/x-www-form-urlencoded", "", http.StatusUnsupportedMediaType},
		{"an empty post with text/plain", "text/plain", "", http.StatusUnsupportedMediaType},

		{"a body without a content type", "", body, http.StatusUnsupportedMediaType},
		{"a type that starts like JSON", "application/jsonp", body, http.StatusUnsupportedMediaType},
		{"a JSON patch", "application/json-patch+json", body, http.StatusUnsupportedMediaType},
		{"text/plain that names JSON as a parameter", "text/plain; application/json", body, http.StatusUnsupportedMediaType},
		{"two types in one header", "text/plain, application/json", body, http.StatusUnsupportedMediaType},
		{"a broken content type", "application/", body, http.StatusUnsupportedMediaType},
	}

	h := newHarness(t)
	calls := echoRoute(h)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := calls()
			rec := h.serve(request(http.MethodPost, "/api/v1/test/echo", withBearer(h.token), withBody(tt.contentType, tt.body)))
			if tt.wantStatus == http.StatusOK {
				wantStatus(t, rec, http.StatusOK)
				return
			}
			wantError(t, rec, http.StatusUnsupportedMediaType, apitypes.CodeUnsupportedMediaType)
			if calls() != before {
				t.Error("the refused body reached the route")
			}
		})
	}
}

// A request without a body and without a content type is fine: the routes
// that take no input are called like that.
func TestNoBodyNeedsNoContentType(t *testing.T) {
	h := newHarness(t)
	calls := changeRoute(h, "POST /api/v1/test/thing")
	rec := h.serve(request(http.MethodPost, "/api/v1/test/thing", withBearer(h.token)))
	wantStatus(t, rec, http.StatusNoContent)
	if calls() != 1 {
		t.Errorf("the route ran %d times, want 1", calls())
	}
}

// jsonOfSize returns a JSON body for the echo route of exactly size bytes.
func jsonOfSize(size int) string {
	const frame = `{"name":""}`
	return `{"name":"` + strings.Repeat("a", size-len(frame)) + `"}`
}

func TestBodyLimit(t *testing.T) {
	h := newHarness(t)
	calls := echoRoute(h)

	t.Run("a body of exactly the limit", func(t *testing.T) {
		rec := h.serve(request(http.MethodPost, "/api/v1/test/echo", withBearer(h.token), withJSON(jsonOfSize(maxBodyBytes))))
		wantStatus(t, rec, http.StatusOK)
	})

	t.Run("a body over the limit that says its length", func(t *testing.T) {
		before := calls()
		rec := h.serve(request(http.MethodPost, "/api/v1/test/echo", withBearer(h.token), withJSON(jsonOfSize(maxBodyBytes+1))))
		info := wantError(t, rec, http.StatusRequestEntityTooLarge, apitypes.CodeBodyTooLarge)
		if got, ok := info.Detail["limit_bytes"].(float64); !ok || got != maxBodyBytes {
			t.Errorf("detail = %v, want the limit in bytes", info.Detail)
		}
		if calls() != before {
			t.Error("the body that is too large reached the route")
		}
	})

	t.Run("a body over the limit that hides its length", func(t *testing.T) {
		req := request(http.MethodPost, "/api/v1/test/echo", withBearer(h.token), withJSON(jsonOfSize(maxBodyBytes+1)))
		// A client that sends the body in chunks does not announce a length.
		req.ContentLength = -1
		rec := h.serve(req)
		wantError(t, rec, http.StatusRequestEntityTooLarge, apitypes.CodeBodyTooLarge)
	})

	t.Run("white space after the value that crosses the limit", func(t *testing.T) {
		req := request(http.MethodPost, "/api/v1/test/echo", withBearer(h.token), withJSON(`{"name":"a"}`+strings.Repeat(" ", maxBodyBytes)))
		req.ContentLength = -1
		rec := h.serve(req)
		wantError(t, rec, http.StatusRequestEntityTooLarge, apitypes.CodeBodyTooLarge)
	})
}

func TestRequestLog(t *testing.T) {
	h := newHarness(t)
	tests := []struct {
		name string
		req  *http.Request
		want string
	}{
		{
			"a call of the API",
			request(http.MethodGet, "/api/v1/meta", withBearer(h.token)),
			"level=INFO msg=request method=GET path=/api/v1/meta status=200 duration=0s",
		},
		{
			"a call without a sign-in names its code",
			request(http.MethodGet, "/api/v1/meta"),
			"level=INFO msg=request method=GET path=/api/v1/meta status=401 duration=0s code=unauthorized",
		},
		// Any web page can send these two without end, so they must not
		// fill the log of the daemon.
		{
			"a refused host is noise",
			request(http.MethodGet, "/api/v1/ping", withHost("attacker.example")),
			"level=DEBUG msg=request method=GET path=/api/v1/ping status=403 duration=0s code=forbidden_host",
		},
		{
			"a refused host on a path of the workbench is noise",
			request(http.MethodGet, "/", withHost("attacker.example")),
			"level=DEBUG msg=request method=GET path=/ status=403 duration=0s code=forbidden_host",
		},
		{
			"a request of the API under localhost is noise",
			request(http.MethodGet, "/api/v1/ping", withHost("localhost:7776")),
			"level=DEBUG msg=request method=GET path=/api/v1/ping status=403 duration=0s code=forbidden_host",
		},
		{
			"a page load under localhost that is sent on is noise",
			request(http.MethodGet, "/models/some-model?tab=QUERYMARK", withHost("localhost:7776")),
			"level=DEBUG msg=request method=GET path=/models/some-model status=307 duration=0s\n",
		},
		{
			"a refused origin is noise",
			request(http.MethodPost, "/api/v1/daemon/stop", withHeader("Origin", "https://attacker.example")),
			"level=DEBUG msg=request method=POST path=/api/v1/daemon/stop status=403 duration=0s code=forbidden_origin",
		},
		{
			"a refused origin with the admin token is noise",
			request(http.MethodPost, "/api/v1/daemon/stop", withBearer(h.token), withHeader("Sec-Fetch-Site", "cross-site")),
			"level=DEBUG msg=request method=POST path=/api/v1/daemon/stop status=403 duration=0s code=forbidden_origin",
		},
		{
			"a file of the workbench is noise",
			request(http.MethodGet, "/assets/app-1a2b3c.js"),
			"level=DEBUG msg=request method=GET path=/assets/app-1a2b3c.js status=200 duration=0s",
		},
		{
			"an answer without a body",
			request(http.MethodPost, "/api/v1/daemon/stop", withBearer(h.token)),
			"level=INFO msg=request method=POST path=/api/v1/daemon/stop status=202 duration=0s",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h.logs.Reset()
			h.serve(tt.req)
			got := h.logs.String()
			if !strings.Contains(got, tt.want) {
				t.Errorf("log = %q, want it to hold %q", got, tt.want)
			}
			if strings.Contains(got, "QUERYMARK") {
				t.Errorf("log = %q, which holds the query of the request", got)
			}
		})
	}
}

// The log must hold no query string: the query of a ping is its challenge,
// and somebody can put a login code into a query by mistake. It must hold no
// header and no body either.
func TestRequestLogLeavesOutTheQueryTheHeadersAndTheBody(t *testing.T) {
	h := newHarness(t)
	echoRoute(h)
	h.logs.Reset()

	h.serve(request(http.MethodGet, "/api/v1/meta?filter=QUERYMARK", withBearer(h.token), withHeader("X-Extra", "HEADERMARK")))
	h.serve(request(http.MethodPost, "/api/v1/test/echo?x=QUERYMARK", withBearer(h.token), withJSON(`{"name":"BODYMARK"}`)))
	h.serve(request(http.MethodPost, "/api/v1/test/echo", withBearer(h.token), withJSON(`{"BODYMARK":1}`)))
	h.serve(request(http.MethodGet, "/api/v1/ping?challenge=QUERYMARK"))
	h.serve(request(http.MethodGet, "/?code=QUERYMARK"))

	log := h.logs.String()
	if strings.Count(log, "msg=request") != 5 {
		t.Fatalf("log = %q, want five request records", log)
	}
	for _, mark := range []string{"QUERYMARK", "HEADERMARK", "BODYMARK", "filter", "challenge", h.token} {
		if strings.Contains(log, mark) {
			t.Errorf("the log holds %q: %s", mark, log)
		}
	}
}

func TestRequestLogCutsALongPath(t *testing.T) {
	h := newHarness(t)
	h.logs.Reset()
	h.serve(request(http.MethodGet, "/"+strings.Repeat("a", 5000)))
	log := h.logs.String()
	if len(log) > 1000 {
		t.Errorf("the log record of a long path has %d bytes", len(log))
	}
	if !strings.Contains(log, strings.Repeat("a", maxLoggedPath-1)+"...") {
		t.Errorf("log = %q, want the start of the path and a mark of the cut", log)
	}
}

// A request whose client left and whose work ended with context.Canceled is a
// request that the client ended, and not a failure of the daemon. Only when all
// three conditions hold does the log give it that status: the request context
// has ended, the error is context.Canceled, and the status is 500 or above.
// The answer on the wire never changes.
func TestRequestLogOfAClientThatLeft(t *testing.T) {
	tests := []struct {
		name  string
		leave bool
		err   error
		// answer is the status that the handler writes. Zero means that the
		// handler calls writeFailure, which answers 500.
		answer    int
		wantLevel string
		wantLog   string
	}{
		{
			"the client left and the error is a cancel",
			true,
			fmt.Errorf("read the models: %w", context.Canceled),
			0,
			"level=INFO",
			"status=499 duration=0s code=client_closed",
		},
		{
			"the client is still there and the error is a cancel",
			false,
			fmt.Errorf("read the models: %w", context.Canceled),
			0,
			"level=ERROR",
			"status=500 duration=0s code=internal_error",
		},
		{
			"the client left and the error is another fault",
			true,
			errors.New("the disk is gone"),
			0,
			"level=ERROR",
			"status=500 duration=0s code=internal_error",
		},
		{
			"the client left and the error is a deadline",
			true,
			fmt.Errorf("read the models: %w", context.DeadlineExceeded),
			0,
			"level=ERROR",
			"status=500 duration=0s code=internal_error",
		},
		{
			"the client left and the handler answered 409",
			true,
			fmt.Errorf("read the models: %w", context.Canceled),
			http.StatusConflict,
			"level=INFO",
			"status=409 duration=0s code=busy",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h.srv.route("GET /api/v1/test/fail", session, func(w http.ResponseWriter, _ *http.Request) {
				if tt.leave {
					cancel()
				}
				if tt.answer == 0 {
					writeFailure(w, tt.err, "Spork could not do it.")
					return
				}
				noteError(w, tt.err)
				WriteError(w, tt.answer, apitypes.CodeBusy, "Spork is busy.")
			})
			h.logs.Reset()

			wantWire := tt.answer
			if wantWire == 0 {
				wantWire = http.StatusInternalServerError
			}
			req := request(http.MethodGet, "/api/v1/test/fail", withBearer(h.token)).WithContext(ctx)
			rec := h.serve(req)
			if rec.Code != wantWire {
				t.Errorf("the answer has status %d, want %d: the wire does not change", rec.Code, wantWire)
			}
			want := tt.wantLevel + " msg=request method=GET path=/api/v1/test/fail status="
			if got := h.logs.String(); !strings.Contains(got, want) || !strings.Contains(got, tt.wantLog) {
				t.Errorf("log = %q, want it to hold %q and %q", got, want, tt.wantLog)
			}
		})
	}
}

func TestPanicBecomesA500(t *testing.T) {
	h := newHarness(t)
	h.srv.route("GET /api/v1/test/panic", session, func(http.ResponseWriter, *http.Request) {
		panic("the pan is on fire")
	})
	h.logs.Reset()

	rec := h.serve(request(http.MethodGet, "/api/v1/test/panic", withBearer(h.token)))
	info := wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
	if strings.Contains(info.Message, "pan is on fire") {
		t.Errorf("the answer tells the caller the panic: %q", info.Message)
	}

	log := h.logs.String()
	for _, want := range []string{
		"level=ERROR",
		"panic in a request handler",
		"the pan is on fire",
		// The stack names the function that panicked.
		"TestPanicBecomesA500",
		"msg=request method=GET path=/api/v1/test/panic status=500",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q: %s", want, log)
		}
	}

	// The server works after the panic.
	rec = h.serve(request(http.MethodGet, "/api/v1/ping"))
	wantStatus(t, rec, http.StatusOK)
}

// A panic of the workbench handler is caught as well: the recovery is the
// outermost step.
func TestPanicOfTheStaticHandlerBecomesA500(t *testing.T) {
	h := newHarness(t, func(o *Options) {
		o.Static = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("no plates") })
	})
	rec := h.serve(request(http.MethodGet, "/"))
	wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
}

// When the answer has started, the status is out already. The recovery
// must not write a second answer into the first one.
func TestPanicAfterTheAnswerStartedOnlyLogs(t *testing.T) {
	h := newHarness(t)
	h.srv.route("GET /api/v1/test/late-panic", session, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("first part"))
		panic("too late")
	})
	h.logs.Reset()

	rec := h.serve(request(http.MethodGet, "/api/v1/test/late-panic", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)
	if got := rec.Body.String(); got != "first part" {
		t.Errorf("body = %q, want only the part that the route wrote", got)
	}
	if !strings.Contains(h.logs.String(), "too late") {
		t.Errorf("the log lacks the panic: %s", h.logs.String())
	}
	// The head went out, so the request log tells that the reply broke off.
	// The answer on the wire is the one that the route wrote.
	if !strings.Contains(h.logs.String(), "code=reply_aborted") {
		t.Errorf("the request log lacks the broken reply: %s", h.logs.String())
	}
}

// readDeadlineWriter keeps the read deadlines that a handler sets on its
// connection, as net/http does. The recorder itself keeps none.
type readDeadlineWriter struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

// SetReadDeadline keeps the deadline that the handler sets.
func (w *readDeadlineWriter) SetReadDeadline(deadline time.Time) error {
	w.deadlines = append(w.deadlines, deadline)
	return nil
}

// wantLimit checks the first deadline of a body: it is the body time after
// the start of the call.
func wantLimit(t *testing.T, deadlines []time.Time, before, after time.Time) {
	t.Helper()
	if len(deadlines) == 0 {
		t.Fatal("no read deadline was set for a body")
	}
	first := deadlines[0]
	if first.Before(before.Add(bodyTime)) || first.After(after.Add(bodyTime)) {
		t.Errorf("the first deadline is %v, want %s after the call", first, bodyTime)
	}
}

// A request with a body gets a read deadline before any check runs. The
// deadline is cleared when the body ends. A request that a check refuses
// keeps its deadline, which net/http uses for the rest of the body. A request
// without a body keeps none, and so does the event stream.
func TestABodyHasATimeLimit(t *testing.T) {
	h := newHarness(t)
	echoRoute(h)
	serve := func(req *http.Request) (*readDeadlineWriter, time.Time, time.Time) {
		w := &readDeadlineWriter{ResponseRecorder: httptest.NewRecorder()}
		before := time.Now()
		h.srv.Handler().ServeHTTP(w, req)
		return w, before, time.Now()
	}

	t.Run("a body", func(t *testing.T) {
		w, before, after := serve(request(http.MethodPost, "/api/v1/test/echo", withBearer(h.token), withJSON(`{"name":"spatula"}`)))
		wantStatus(t, w.ResponseRecorder, http.StatusOK)
		wantLimit(t, w.deadlines, before, after)
		if last := w.deadlines[len(w.deadlines)-1]; !last.IsZero() {
			t.Errorf("the last deadline is %v, want it cleared at the end of the body", last)
		}
	})
	t.Run("a refused host with a body", func(t *testing.T) {
		w, before, after := serve(request(http.MethodPost, "/api/v1/test/echo", withHost("evil.example"), withJSON(`{"name":"spatula"}`)))
		wantError(t, w.ResponseRecorder, http.StatusForbidden, apitypes.CodeForbiddenHost)
		wantLimit(t, w.deadlines, before, after)
		if len(w.deadlines) != 1 {
			t.Errorf("deadlines = %v, want one: the body is not read", w.deadlines)
		}
	})
	t.Run("no body", func(t *testing.T) {
		w, _, _ := serve(request(http.MethodPost, "/api/v1/test/echo", withBearer(h.token)))
		if len(w.deadlines) != 0 {
			t.Errorf("a request without a body got deadlines %v", w.deadlines)
		}
	})
	t.Run("the event stream", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		w, _, _ := serve(request(http.MethodGet, "/api/v1/events", withBearer(h.token)).WithContext(ctx))
		for _, deadline := range w.deadlines {
			if !deadline.IsZero() {
				t.Errorf("the event stream got the deadline %v, want none", deadline)
			}
		}
	})
	t.Run("the event stream with a body", func(t *testing.T) {
		// The stream reads no body, so the limit of the body stays on it: the
		// stream does not clear the deadline that a declared body set.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		w, before, after := serve(request(http.MethodGet, "/api/v1/events", withBearer(h.token), withJSON(`{}`)).WithContext(ctx))
		wantLimit(t, w.deadlines, before, after)
		if len(w.deadlines) != 1 {
			t.Errorf("deadlines = %v, want the one that the body set", w.deadlines)
		}
	})
}

// listenControl serves the handler of the control listener on a real
// loopback port, as the daemon does. The body time of the server is set
// before it serves. The echo route is registered on it.
func listenControl(t *testing.T, limit time.Duration) (*harness, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	h := newHarness(t, func(o *Options) { o.ControlPort = port })
	echoRoute(h)
	workRoute(h)
	h.srv.bodyTime = limit
	ts := httptest.NewUnstartedServer(h.srv.Handler())
	ts.Listener.Close()
	ts.Listener = ln
	ts.Start()
	t.Cleanup(ts.Close)
	return h, port
}

// workTime is how long the work route runs after it has read its body. It is
// longer than the body time of the listener tests.
const workTime = 600 * time.Millisecond

// workRoute adds a route that reads its body, then works longer than the
// body time, and answers "alive" when its request context is still open.
func workRoute(h *harness) {
	h.srv.route("POST /api/v1/test/work", session, func(w http.ResponseWriter, r *http.Request) {
		var in echoInput
		if !DecodeJSON(w, r, &in) {
			return
		}
		time.Sleep(workTime)
		if r.Context().Err() != nil {
			WriteError(w, http.StatusInternalServerError, apitypes.CodeInternalError, "the request was canceled")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]string{"state": "alive"})
	})
}

// A handler that works longer than the body time, after it has read its
// body, keeps its request context, and its late answer arrives. The test
// guards against a change of net/http that would cancel the context.
func TestALongHandlerKeepsItsContext(t *testing.T) {
	h, port := listenControl(t, 200*time.Millisecond)
	req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:"+strconv.Itoa(port)+"/api/v1/test/work",
		strings.NewReader(`{"name":"spatula"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+h.token)
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("no answer to the request: %v", err)
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(answer), "alive") {
		t.Fatalf("status = %d, answer = %s; want 200 and alive", resp.StatusCode, answer)
	}
}

// A second request on the same kept-alive connection, sent after the body
// time has passed, gets its answer. The test guards against a change of
// net/http that would leave the first request's limit on the connection.
func TestASecondRequestOnAKeptAliveConnectionIsNotCut(t *testing.T) {
	h, port := listenControl(t, 200*time.Millisecond)
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	send := func(body string) {
		t.Helper()
		head := fmt.Sprintf("POST /api/v1/test/echo HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nAuthorization: Bearer %s\r\n"+
			"Content-Type: application/json\r\nContent-Length: %d\r\n\r\n", port, h.token, len(body))
		if _, err := io.WriteString(conn, head+body); err != nil {
			t.Fatal(err)
		}
	}
	read := func() *http.Response {
		t.Helper()
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatalf("no answer on the connection: %v", err)
		}
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			t.Fatalf("read the answer: %v", err)
		}
		resp.Body.Close()
		return resp
	}

	send(`{"name":"first"}`)
	if resp := read(); resp.StatusCode != http.StatusOK || resp.Close {
		t.Fatalf("first answer: status %d, close %v", resp.StatusCode, resp.Close)
	}
	// The pause is longer than the body time of the listener, so the first
	// request's limit has run out before the second request starts.
	time.Sleep(workTime)
	send(`{"name":"second"}`)
	if resp := read(); resp.StatusCode != http.StatusOK {
		t.Fatalf("second answer: status %d, want 200", resp.StatusCode)
	}
}

// partialBody sends the head of a request to the echo route, with a body of
// 100 bytes of which 10 arrive, and returns the answer and its body. The
// outer bound of the connection is generous: the answer comes when the body
// time ends.
func partialBody(t *testing.T, port int, auth string) (*http.Response, []byte) {
	t.Helper()
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	head := fmt.Sprintf("POST /api/v1/test/echo HTTP/1.1\r\nHost: 127.0.0.1:%d\r\n%sContent-Type: application/json\r\nContent-Length: 100\r\n\r\n", port, auth)
	if _, err := io.WriteString(conn, head+`{"name":"sp`); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("no answer to the request: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read the answer: %v", err)
	}
	return resp, body
}

// A body that stops on the control listener ends with 408 after the body
// time. A request that a check refuses is limited too: it gets 401 when its
// body stops, and the connection closes.
func TestABodyThatStopsEndsOnTheControlListener(t *testing.T) {
	h, port := listenControl(t, 200*time.Millisecond)

	resp, body := partialBody(t, port, "Authorization: Bearer "+h.token+"\r\n")
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("status = %d, want 408; body: %s", resp.StatusCode, body)
	}
	var got apitypes.ErrorBody
	if err := json.Unmarshal(body, &got); err != nil || got.Error.Code != apitypes.CodeRequestTimeout {
		t.Errorf("the answer = %s, want the code %s", body, apitypes.CodeRequestTimeout)
	}
	if !resp.Close {
		t.Errorf("the connection stays open after a 408")
	}

	resp, body = partialBody(t, port, "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body: %s", resp.StatusCode, body)
	}
	if !resp.Close {
		t.Errorf("the connection stays open after a refused request with a stopped body")
	}
}

// wantRedirectToHTTPS checks the answer that the transport check gives a page

// The net/http server drops a connection without a log entry for this
// panic value. The recovery must pass it on.
func TestAbortPanicIsPassedOn(t *testing.T) {
	h := newHarness(t)
	h.srv.route("GET /api/v1/test/abort", session, func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	})
	defer func() {
		v := recover()
		if err, ok := v.(error); !ok || !errors.Is(err, http.ErrAbortHandler) {
			t.Errorf("recovered %v, want http.ErrAbortHandler", v)
		}
	}()
	h.serve(request(http.MethodGet, "/api/v1/test/abort", withBearer(h.token)))
	t.Error("the abort panic was swallowed")
}

// wantRedirectToHTTPS checks the answer that the transport check gives a page
// load of another machine: a 307 to the same address over https://.
func wantRedirectToHTTPS(t *testing.T, rec *httptest.ResponseRecorder, location string) {
	t.Helper()
	wantStatus(t, rec, http.StatusTemporaryRedirect)
	if got := rec.Header().Get("Location"); got != location {
		t.Errorf("Location = %q, want %q", got, location)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

// TestPlainHTTPFromTheNetworkIsSentToHTTPS: a page load over plain HTTP from
// another machine goes to the same address over HTTPS, with its path and query.
func TestPlainHTTPFromTheNetworkIsSentToHTTPS(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	host := testMachineAddr + ":" + strconv.Itoa(testPort)
	rec := h.serve(request(http.MethodGet, "/models?x=1", withHost(host), withRemote(testRemote)))
	wantRedirectToHTTPS(t, rec, "https://"+host+"/models?x=1")

	head := h.serve(request(http.MethodHead, "/", withHost(host), withRemote(testRemote)))
	wantRedirectToHTTPS(t, head, "https://"+host+"/")
}

// TestPlainHTTPFromTheNetworkCannotSignIn: the password and the session tokens
// never cross the network in the clear. A plain request of another machine that
// is not a page load gets https_required, and a sign-in over plain HTTP does
// not count as a wrong try.
func TestPlainHTTPFromTheNetworkCannotSignIn(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	fastPasswords(h)
	setPassword(t, h, testPassword)

	wantError(t, h.serve(request(http.MethodGet, "/api/v1/ping", withRemote(testRemote))), http.StatusForbidden, apitypes.CodeHTTPSRequired)
	wantError(t, h.signInWith(testPassword, withRemote(testRemote)), http.StatusForbidden, apitypes.CodeHTTPSRequired)
	wantError(t, h.serve(request(http.MethodPost, "/api/v1/auth/password", withRemote(testRemote), withJSON(`{"password":"x"}`))),
		http.StatusForbidden, apitypes.CodeHTTPSRequired)

	// The refused tries are not counted: the right password over HTTPS works.
	wantStatus(t, h.signInWith(testPassword, withRemote(testRemote), withTLS()), http.StatusOK)
}

// TestPlainHTTPFromThisMachinePasses: plain HTTP from loopback and from an
// address of the machine is served as before.
func TestPlainHTTPFromThisMachinePasses(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	for _, remote := range []string{"127.0.0.1:4000", testMachineAddr + ":4000"} {
		wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/ping", withRemote(remote))), http.StatusOK)
	}
}

// TestLoopbackModeHasNoTransportGate: loopback mode has one listener on
// 127.0.0.1, so no request is another machine's, and no redirect applies.
func TestLoopbackModeHasNoTransportGate(t *testing.T) {
	h := newHarness(t)
	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/ping", withRemote(testRemote))), http.StatusOK)
	rec := h.serve(request(http.MethodGet, "/models", withRemote(testRemote)))
	if rec.Code == http.StatusTemporaryRedirect || rec.Header().Get("Location") != "" {
		t.Errorf("loopback mode answered a page load of another address with %d to %q", rec.Code, rec.Header().Get("Location"))
	}
}

// TestNetworkWithoutACertificateRefusesOtherMachines: when the certificate could
// not be made, the workbench serves this machine only and refuses the others
// with https_required. It never answers a page load with a redirect that has no
// TLS behind it.
func TestNetworkWithoutACertificateRefusesOtherMachines(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, func(o *Options) { o.ControlHost = "0.0.0.0"; o.Addrs = m.Addrs })
	host := testMachineAddr + ":" + strconv.Itoa(testPort)
	rec := h.serve(request(http.MethodGet, "/models", withHost(host), withRemote(testRemote)))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeHTTPSRequired)
	wantStatus(t, h.serve(request(http.MethodGet, "/api/v1/ping", withRemote(testLocal))), http.StatusOK)
}

// TestPageLoadsAndAPIGetsOverPlainHTTPFromTheNetwork: a page load keeps its
// host, port, path and query on the redirect. An API read is refused, not
// redirected. A request whose Host fails the Host check gets 403 and no
// redirect.
func TestPageLoadsAndAPIGetsOverPlainHTTPFromTheNetwork(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	host := testMachineAddr + ":" + strconv.Itoa(testPort)

	wantRedirectToHTTPS(t, h.serve(request(http.MethodGet, "/models/a%20b?x=1&y=2", withHost(host), withRemote(testRemote))),
		"https://"+host+"/models/a%20b?x=1&y=2")

	api := h.serve(request(http.MethodGet, "/api/v1/meta", withHost(host), withRemote(testRemote)))
	wantError(t, api, http.StatusForbidden, apitypes.CodeHTTPSRequired)
	if api.Header().Get("Location") != "" {
		t.Errorf("an API read got a Location header: %q", api.Header().Get("Location"))
	}

	bad := h.serve(request(http.MethodGet, "/models", withHost("attacker.example:"+strconv.Itoa(testPort)), withRemote(testRemote)))
	wantError(t, bad, http.StatusForbidden, apitypes.CodeForbiddenHost)
	if bad.Header().Get("Location") != "" {
		t.Errorf("a request with a refused Host got a Location header: %q", bad.Header().Get("Location"))
	}
}

// TestPlainPostAndOptionsFromTheNetworkAreRefused: a plain POST to a page path,
// and a plain OPTIONS to a page or an API path, are not page loads. They get
// https_required.
func TestPlainPostAndOptionsFromTheNetworkAreRefused(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	host := testMachineAddr + ":" + strconv.Itoa(testPort)
	for _, req := range []*http.Request{
		request(http.MethodPost, "/models", withHost(host), withRemote(testRemote)),
		request(http.MethodOptions, "/models", withHost(host), withRemote(testRemote)),
		request(http.MethodOptions, "/api/v1/meta", withHost(host), withRemote(testRemote)),
	} {
		wantError(t, h.serve(req), http.StatusForbidden, apitypes.CodeHTTPSRequired)
	}
}

// wantNoForeignLocation checks that a redirect, if there is one, keeps the Host
// of the request: a Location with another host is never sent.
func wantNoForeignLocation(t *testing.T, rec *httptest.ResponseRecorder, host string) {
	t.Helper()
	loc := rec.Header().Get("Location")
	if loc == "" {
		return
	}
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("Location %q does not parse: %v", loc, err)
	}
	if u.Host != host {
		t.Errorf("Location %q names host %q, want the request's host %q", loc, u.Host, host)
	}
}

// TestRedirectsNeverNameAnotherHost: a path that starts with two slashes, a Host
// with user information, an absolute-form target and a GET with a body do not
// produce a Location of another host.
func TestRedirectsNeverNameAnotherHost(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	host := testMachineAddr + ":" + strconv.Itoa(testPort)

	slashes := h.serve(request(http.MethodGet, "//evil.example/x", withHost(host), withRemote(testRemote)))
	wantRedirectToHTTPS(t, slashes, "https://"+host+"//evil.example/x")
	wantNoForeignLocation(t, slashes, host)

	userInfo := h.serve(request(http.MethodGet, "/models", withHost("evil.example@"+host), withRemote(testRemote)))
	wantError(t, userInfo, http.StatusForbidden, apitypes.CodeForbiddenHost)
	if userInfo.Header().Get("Location") != "" {
		t.Errorf("a Host with user information got a Location: %q", userInfo.Header().Get("Location"))
	}

	absReq := httptest.NewRequest(http.MethodGet, "http://evil.example/models", nil)
	absReq.Host = host
	absReq.RemoteAddr = testRemote
	absolute := h.serve(absReq)
	wantRedirectToHTTPS(t, absolute, "https://"+host+"/models")
	wantNoForeignLocation(t, absolute, host)

	withBody := h.serve(request(http.MethodGet, "/models", withHost(host), withRemote(testRemote), withBody("text/plain", "payload")))
	wantError(t, withBody, http.StatusForbidden, apitypes.CodeHTTPSRequired)
	if withBody.Header().Get("Location") != "" {
		t.Errorf("a GET with a body got a Location: %q", withBody.Header().Get("Location"))
	}
}

// TestALocalhostAliasIsNotSentToThisMachineFromTheNetwork: a device that sends
// the alias localhost gets no redirect to this machine's loopback address. The
// alias redirect is for a page of this machine.
func TestALocalhostAliasIsNotSentToThisMachineFromTheNetwork(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	rec := h.serve(request(http.MethodGet, "/models", withHost("localhost:"+strconv.Itoa(testPort)), withRemote(testRemote)))
	wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
	if rec.Header().Get("Location") != "" {
		t.Errorf("the alias from the network got a Location: %q", rec.Header().Get("Location"))
	}
}

// TestHTTPSRequiredIsLoggedAtDebug: a refusal of the transport check is logged
// at debug, so a device on the network cannot fill the log at the default level.
func TestHTTPSRequiredIsLoggedAtDebug(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, onEveryAddress(m))
	host := testMachineAddr + ":" + strconv.Itoa(testPort)
	h.serve(request(http.MethodPost, "/api/v1/auth/password", withHost(host), withRemote(testRemote)))
	found := false
	for _, line := range strings.Split(h.logs.String(), "\n") {
		if strings.Contains(line, "https_required") {
			found = true
			if !strings.Contains(line, "level=DEBUG") {
				t.Errorf("the refusal is not logged at debug: %s", line)
			}
		}
	}
	if !found {
		t.Errorf("the refusal is not in the log:\n%s", h.logs.String())
	}
}

// A request under a further address is never local, so it needs HTTPS: a
// page load goes to the same address over HTTPS, and every other plain
// request is refused. A sign-in over TLS works, and its session is a session
// of the network, also when the request comes from loopback.
func TestAForwardedPortNeedsHTTPS(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, withFurther(m, testFurtherAddr))
	fastPasswords(h)
	setPassword(t, h, testPassword)
	host := testFurtherAddr + ":" + strconv.Itoa(testPort)

	for _, remote := range []string{testLocal, testRemote} {
		wantRedirectToHTTPS(t, h.serve(request(http.MethodGet, "/models", withHost(host), withRemote(remote))), "https://"+host+"/models")
		wantError(t, h.signInWith(testPassword, withRemote(remote), withHost(host)), http.StatusForbidden, apitypes.CodeHTTPSRequired)
	}

	wantStatus(t, h.signInWith(testPassword, withRemote(testLocal), withHost(host), withTLS()), http.StatusOK)
	h.srv.auth.sessions.mu.Lock()
	defer h.srv.auth.sessions.mu.Unlock()
	networks := 0
	for _, e := range h.srv.auth.sessions.list {
		if e.network && e.tls {
			networks++
		}
	}
	if networks != 1 {
		t.Errorf("sessions of the network over TLS = %d, want 1", networks)
	}
}

// The refusal of a Host names no address of the machine and no further
// address, and it names the setting. A page under DNS rebinding can read it.
func TestTheRefusedHostLearnsNoAddress(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, withFurther(m, testFurtherAddr))
	for _, host := range []string{"198.51.100.99:7776", "workbench-host:7776", testFurtherAddr + ":7777"} {
		rec := h.serve(request(http.MethodGet, "/api/v1/ping", withHost(host), withRemote(testRemote)))
		wantError(t, rec, http.StatusForbidden, apitypes.CodeForbiddenHost)
		body := rec.Body.String()
		for _, addr := range []string{testMachineAddr, testMachineAddr2, "2001:db8::5", testFurtherAddr} {
			if strings.Contains(body, addr) {
				t.Errorf("Host %s: the refusal names %s: %s", host, addr, body)
			}
		}
		if !strings.Contains(body, "network.addresses") {
			t.Errorf("Host %s: the refusal does not name the setting: %s", host, body)
		}
	}
}

// A valid login code traded over TLS under a further address, from loopback,
// makes a session of the network. The request is not local, so the session
// keeps the network mark and the TLS mark.
func TestALoginCodeUnderAFurtherAddressIsANetworkSession(t *testing.T) {
	m := newNetworkMachine()
	h := newHarness(t, withFurther(m, testFurtherAddr))
	host := testFurtherAddr + ":" + strconv.Itoa(testPort)

	code := h.nonce().Nonce
	wantStatus(t, h.serve(tradeRequest(code, withHost(host), withRemote(testLocal), withTLS())), http.StatusOK)

	h.srv.auth.sessions.mu.Lock()
	defer h.srv.auth.sessions.mu.Unlock()
	networks := 0
	for _, e := range h.srv.auth.sessions.list {
		if e.network && e.tls {
			networks++
		}
	}
	if networks != 1 {
		t.Errorf("sessions of the network over TLS = %d, want 1", networks)
	}
}
