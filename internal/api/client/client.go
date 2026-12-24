// Package client is the Go client of the admin API. The command line and the
// tray use it to talk to the running daemon. It also holds the run file,
// which tells them where the daemon is.
//
// The client sends the admin token in the Authorization header and nowhere
// else. It talks to a loopback address only, without a proxy, and it follows
// no redirect. So the token cannot leave the machine.
//
// The token also goes to no other program on the machine. A run file can
// outlive its daemon, and any program of any user can then listen on the
// port and say that it is Spork. So the daemon proves that it knows the
// admin token before the client sends it. The client asks on every new
// connection, inside its dialer: it sends a random challenge to the open
// ping route, and checks the answer with a key that it derives from the
// token (package proof). The transport gets a connection only after that
// check, so the token never travels on a connection that was not proved.
package client

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/proof"
	"github.com/bambash/spork/internal/config"
)

const (
	// connectTimeout is the longest wait for a connection to the daemon. The
	// daemon is on this machine. A port with a listener takes a connection
	// at once, and a port without one refuses it at once. On Windows the
	// refusal comes at once because Go asks the system not to repeat the
	// first packet of a loopback connection. So a connection that does not
	// open in this time has a listener that takes no connection.
	connectTimeout = 500 * time.Millisecond
	// proofTimeout is the longest wait for the proof on a new connection. A
	// daemon answers at once, unless the machine is very busy. So a proof
	// that does not come in time is ErrNoAnswer and not ErrNotRunning.
	proofTimeout = 2 * time.Second

	// pingPath is the path of the ping route.
	pingPath = "/api/v1/ping"
	// maxPingBytes is more than the body of any answer of the ping route
	// holds.
	maxPingBytes = 4096
	// maxProofBytes is more than a daemon sends on a new connection before
	// its proof is checked: the answer of the ping route with its headers.
	maxProofBytes = 16 << 10
	// maxAnswerBytes is more than any answer of the admin API holds. It
	// keeps a program that is not Spork from filling the memory.
	maxAnswerBytes = 64 << 20
	// maxErrorBytes is more than any error answer holds.
	maxErrorBytes = 1 << 20
	// maxTokenFile is more than a token file ever holds.
	maxTokenFile = 4096
)

// ErrNotRunning says that there is no daemon to talk to: there is no run
// file, or nothing listens at the address in the run file, or the program
// that answers there is not the daemon of this home. Such a program gives a
// wrong proof or no proof, or its answer is not an answer of Spork. Test for
// the error with errors.Is.
//
// Tell the user that Spork is not running. The caller can offer to start
// the daemon. When another program holds the address, the text of the error
// says so: a new daemon cannot take that port while the program is there.
//
// A client holds the admin token that it read when it was made. A daemon
// that has made a new token since then cannot give this client its proof.
// Make a new client after this error, so the files are read again.
var ErrNotRunning = errors.New("the Spork daemon is not running")

// ErrNoAnswer says that a program holds the address in the run file and did
// not answer in time. The client waits half a second for a connection and
// two seconds for the proof. Test for the error with errors.Is. It is not
// ErrNotRunning, and the admin token was not sent.
//
// The program is most likely the daemon on a machine that is very busy: the
// load of a model can make the machine page for many seconds. Tell the user
// that Spork does not answer at the moment, and that they can try again. Do
// not offer to start a daemon: one probably runs, and a second one could
// not take its port.
//
// A call whose context ends earlier returns the error of the context. That
// error does not tell whether a daemon runs.
var ErrNoAnswer = errors.New("the Spork daemon did not answer in time")

// ErrOtherProgram says that a program answers at the address of the run file
// and is not the daemon of this home: it gives a wrong proof or none, or its
// answer is not an answer of Spork. Test for the error with errors.Is.
//
// It also matches ErrNotRunning, because no daemon of this home runs there.
// A caller that tells the user why can test for ErrOtherProgram first: a new
// daemon cannot take that port while the program holds it.
var ErrOtherProgram error = otherProgramError{}

// otherProgramError is the type of ErrOtherProgram. Its text is the text of
// ErrNotRunning, so the words of an error stay the same for the user.
type otherProgramError struct{}

// Error returns the text of ErrNotRunning.
func (otherProgramError) Error() string { return ErrNotRunning.Error() }

// Is makes ErrOtherProgram match ErrNotRunning.
func (otherProgramError) Is(target error) bool { return target == ErrNotRunning }

// errNotAPI marks an answer that is not the JSON of the admin API.
var errNotAPI = errors.New("the answer is not the JSON of the admin API")

// errTooLong says that a program sent more bytes than a daemon sends before
// its proof is checked.
var errTooLong = errors.New("the answer to the ping is too long")

// Error is an error answer of the admin API.
type Error struct {
	// Status is the HTTP status of the answer.
	Status int
	// Code is the stable code of the error, such as "unauthorized". It is
	// empty when the answer was not in the error shape of the API.
	Code string
	// Message is the text for people.
	Message string
	// Detail holds the values that belong to the code. It can be empty.
	Detail map[string]any
}

// Error returns the message with the status and the code.
func (e *Error) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("the daemon answered %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("the daemon answered %d (%s): %s", e.Status, e.Code, e.Message)
}

// Client talks to the admin API of the running daemon. It is safe for use by
// many goroutines at once.
//
// Pass a context with a deadline to every call. The client limits the wait
// for a connection and for the proof of the daemon. After the proof, only
// the context ends a request that the daemon is slow to answer.
type Client struct {
	// addr is the address of the daemon: the host and the port that the
	// client connects to, and that the proof of the daemon must name.
	addr string
	http *http.Client
	// authorize puts the admin token on a request. The token is held by the
	// function and is in no field: a formatter or a logger that gets hold of
	// the client can print every field, and it cannot look into a function.
	authorize func(*http.Request)
	// key checks the proof of the daemon. It is derived from the admin
	// token, and its bytes are in no field either.
	key *proof.Key

	// The random source of the challenges and the two waits of a new
	// connection. Tests replace them before the first request.
	rand           io.Reader
	connectTimeout time.Duration
	proofTimeout   time.Duration
}

// New returns a client for the daemon that the run file of the layout
// describes. It reads the run file and the admin token file, and it sends
// nothing.
//
// When there is no run file, the error is ErrNotRunning. A run file can
// outlive its daemon, so a later call can return ErrNotRunning as well.
func New(layout config.Layout) (*Client, error) {
	info, err := ReadRunInfo(layout)
	if err != nil {
		return nil, err
	}
	// The run file is the only thing that tells the client where to send
	// the token. Hold it to this machine.
	addr, err := netip.ParseAddrPort(info.ControlAddr)
	if err != nil || !addr.Addr().IsLoopback() || addr.Port() == 0 {
		return nil, fmt.Errorf("read the run file: the control address %q is not a loopback address with a port", info.ControlAddr)
	}
	token, err := readToken(layout.AdminTokenFile())
	if err != nil {
		return nil, err
	}
	key, err := proof.ServerKey(token)
	if err != nil {
		return nil, err
	}
	c := &Client{
		addr:           addr.String(),
		authorize:      func(req *http.Request) { req.Header.Set("Authorization", "Bearer "+token) },
		key:            key,
		rand:           rand.Reader,
		connectTimeout: connectTimeout,
		proofTimeout:   proofTimeout,
	}
	// The proof belongs to one connection of HTTP/1.1, which carries one
	// request after the other and stays open between them.
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	c.http = &http.Client{
		Transport: &http.Transport{
			// No proxy: the token goes to the daemon and to nothing in
			// between.
			Proxy: nil,
			// Every connection of the client comes from dial, which checks
			// the proof of the daemon before the connection carries a
			// request.
			DialContext:     c.dial,
			Protocols:       protocols,
			MaxIdleConns:    2,
			IdleConnTimeout: 30 * time.Second,
		},
		// The API sends no redirect to a program. A redirect could take the
		// token to another address.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return c, nil
}

// readToken reads the admin token for the Authorization header. The errors
// never quote the file.
func readToken(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("read the admin token file: %w", noPath(err))
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxTokenFile+1))
	if err != nil {
		return "", fmt.Errorf("read the admin token file: %w", noPath(err))
	}
	token := strings.TrimSpace(string(data))
	notForHeader := func(r rune) bool { return r <= ' ' || r > '~' }
	if token == "" || len(data) > maxTokenFile || strings.ContainsFunc(token, notForHeader) {
		return "", errors.New("read the admin token file: it does not hold a token; restart the Spork daemon to get a new one")
	}
	return token, nil
}

// Close frees the idle connections of the client. The client still works
// afterwards.
func (c *Client) Close() {
	c.http.CloseIdleConnections()
}

// dial opens a connection to the daemon for the transport. It hands the
// connection over only after the program at the other end has proved that it
// knows the admin token. So no request with the token goes over a connection
// to another program, also when the transport opens a connection by itself
// in place of one that broke.
//
// The transport names the address of the request. dial does not use it: the
// client has one address.
func (c *Client) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: c.connectTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", c.addr)
	if err != nil {
		if ctxErr := context.Cause(ctx); ctxErr != nil {
			return nil, ctxErr
		}
		// A port without a listener refuses a connection at once. A
		// connection that does not open in time has a listener, which may
		// be a daemon that is too busy to take it.
		if isTimeout(err) {
			return nil, fmt.Errorf("%w: no connection to %s opened within %s", ErrNoAnswer, c.addr, c.connectTimeout)
		}
		return nil, fmt.Errorf("%w: nothing listens at %s", ErrNotRunning, c.addr)
	}
	proved, err := c.prove(ctx, conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return proved, nil
}

// provedConn is a connection whose other end has given the proof. The answer
// to the ping came through a buffered reader, which can hold bytes that
// follow the answer. So the connection goes on reading through that reader.
type provedConn struct {
	net.Conn
	reader *bufio.Reader
}

// Read reads the next bytes of the connection through the buffered reader.
func (c *provedConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}

// proofReader reads the bytes of a new connection. Until the proof is
// checked it takes no more than a budget of bytes: the answer to the ping is
// short, and a program that sends bytes without end must not fill the
// memory of the caller. The headers of an answer have no limit of their own.
type proofReader struct {
	conn net.Conn
	// left is the number of bytes that the reader still takes. It is
	// negative when the proof has passed and the budget is off.
	left int
}

// Read reads from the connection, within the budget while there is one.
func (r *proofReader) Read(p []byte) (int, error) {
	if r.left < 0 {
		return r.conn.Read(p)
	}
	if r.left == 0 {
		return 0, errTooLong
	}
	if len(p) > r.left {
		p = p[:r.left]
	}
	n, err := r.conn.Read(p)
	r.left -= n
	return n, err
}

// prove asks the program at the other end of a new connection for the proof
// and checks it. It sends no token. The wait ends after proofTimeout, or
// with the context.
func (c *Client) prove(ctx context.Context, conn net.Conn) (net.Conn, error) {
	challenge, err := proof.NewChallenge(c.rand)
	if err != nil {
		return nil, err
	}
	// The deadline belongs to the connection, so it uses the real clock.
	if err := conn.SetDeadline(time.Now().Add(c.proofTimeout)); err != nil {
		return nil, fmt.Errorf("ask the daemon for its proof: %w", err)
	}
	// A deadline in the past wakes a read that waits.
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	budget := &proofReader{conn: conn, left: maxProofBytes}
	reader := bufio.NewReader(budget)
	ping, closes, err := c.pingOn(ctx, conn, reader, challenge)
	if !stop() {
		// The context ended, and the deadline of the connection is spent.
		return nil, context.Cause(ctx)
	}
	if err != nil {
		return nil, err
	}
	// The proof names the address that the client connected to. A proof
	// that another daemon gave for its own address fails here.
	if ping.App != apitypes.AppName || !c.key.Check(challenge, c.addr, ping.Proof) {
		return nil, c.otherProgram("it did not prove that it knows the admin token of this home")
	}
	if closes {
		// The proof is right, so this is the daemon. A daemon keeps a
		// connection open after an answer, until it shuts down.
		return nil, fmt.Errorf("%w: the daemon at %s is shutting down", ErrNotRunning, c.addr)
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return nil, fmt.Errorf("ask the daemon for its proof: %w", err)
	}
	// The transport reads the connection only after dial has returned it, so
	// nothing reads while the budget goes off.
	budget.left = -1
	return &provedConn{Conn: conn, reader: reader}, nil
}

// pingOn sends the ping with the challenge over the connection and reads
// the whole answer through the reader. It also reports whether the other
// end closes the connection after the answer.
func (c *Client) pingOn(ctx context.Context, conn net.Conn, reader *bufio.Reader, challenge string) (ping apitypes.Ping, closes bool, err error) {
	target := "http://" + c.addr + pingPath + "?" + apitypes.PingChallengeParameter + "=" + url.QueryEscape(challenge)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return apitypes.Ping{}, false, fmt.Errorf("ask the daemon for its proof: %w", bare(err))
	}
	req.Header.Set("Accept", "application/json")
	if err := req.Write(conn); err != nil {
		return apitypes.Ping{}, false, c.noAnswer(err)
	}
	resp, err := http.ReadResponse(reader, req)
	if err != nil {
		return apitypes.Ping{}, false, c.noAnswer(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPingBytes+1))
	if err != nil {
		return apitypes.Ping{}, false, c.noAnswer(err)
	}
	if resp.StatusCode != http.StatusOK || len(body) > maxPingBytes || json.Unmarshal(body, &ping) != nil {
		return apitypes.Ping{}, false, c.noAnswer(nil)
	}
	return ping, resp.Close, nil
}

// otherProgram returns the error for a program at the address of the run
// file that is not the daemon of this home.
func (c *Client) otherProgram(what string) error {
	return fmt.Errorf("%w: another program answers at %s: %s", ErrOtherProgram, c.addr, what)
}

// noAnswer returns the error for a program that does not answer the ping as
// a daemon does. The cause is the error of the connection, or nil for an
// answer that is not the answer of the ping route.
//
// A program that is only slow can be the daemon, so its error is
// ErrNoAnswer. A program that answers something else is not the daemon.
func (c *Client) noAnswer(cause error) error {
	if isTimeout(cause) {
		return fmt.Errorf("%w: the program at %s gave no proof within %s", ErrNoAnswer, c.addr, c.proofTimeout)
	}
	return c.otherProgram("it does not answer as a Spork daemon does")
}

// isTimeout reports whether err says that a wait of a connection ran out.
func isTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// Ping checks that the daemon of this home answers at the address of the
// run file. It sends no token. The connection that carries the ping has
// given the proof that the program at the other end knows the admin token.
// When nothing listens there, or a program that cannot give the proof, the
// error is ErrNotRunning. When the program there does not answer in time,
// the error is ErrNoAnswer.
func (c *Client) Ping(ctx context.Context) error {
	var ping apitypes.Ping
	if err := c.do(ctx, http.MethodGet, pingPath, nil, &ping, false); err != nil {
		return err
	}
	if ping.App != apitypes.AppName {
		return c.noAnswer(nil)
	}
	return nil
}

// Meta returns what the daemon is and what it can do.
func (c *Client) Meta(ctx context.Context) (apitypes.Meta, error) {
	var meta apitypes.Meta
	err := c.Do(ctx, http.MethodGet, "/api/v1/meta", nil, &meta)
	return meta, err
}

// Nonce returns a login code and the address that signs a workbench in with
// it. The address holds the code in its fragment, which a browser sends to
// no server. The code works once, for a short time.
func (c *Client) Nonce(ctx context.Context) (apitypes.NonceResponse, error) {
	var nonce apitypes.NonceResponse
	err := c.Do(ctx, http.MethodPost, "/api/v1/auth/nonce", nil, &nonce)
	return nonce, err
}

// EndSessions signs every workbench out. A workbench signs in again with a
// new login code.
func (c *Client) EndSessions(ctx context.Context) error {
	return c.Do(ctx, http.MethodPost, "/api/v1/auth/logout", apitypes.LogoutRequest{All: true}, nil)
}

// StopDaemon asks the daemon to shut down. The daemon first lets the gateway
// requests in flight run for up to wait, in whole seconds rounded up, and
// then cuts the rest; 0 cuts them at once. A request while a stop waits ends
// that wait. It returns when the daemon has taken the request, not when the
// daemon is gone. With engines, the daemon unloads every instance after the
// wait. A daemon of an earlier version answers with no body: the answer is
// then empty.
func (c *Client) StopDaemon(ctx context.Context, wait time.Duration, engines bool) (apitypes.DaemonStopAnswer, error) {
	seconds := int((wait + time.Second - 1) / time.Second)
	in := apitypes.DaemonStopRequest{WaitSeconds: &seconds, Engines: engines}
	var out apitypes.DaemonStopAnswer
	err := c.Do(ctx, http.MethodPost, "/api/v1/daemon/stop", in, &out)
	if errors.Is(err, io.EOF) {
		return apitypes.DaemonStopAnswer{}, nil
	}
	return out, err
}

// Do sends one request to the admin API with the admin token. The path
// starts with a slash, such as "/api/v1/meta", and can have a query. When in
// is not nil, it is the body, as JSON. When out is not nil, the JSON of the
// answer is read into it.
//
// An error answer of the API is a *Error with the status, the code and the
// message. When nothing listens at the address of the run file, or a program
// that cannot prove that it knows the admin token of this home, the error is
// ErrNotRunning. When the program there does not open a connection or give
// its proof in time, the error is ErrNoAnswer. The token was not sent in
// either case.
//
// After the proof only ctx ends a request that the daemon is slow to
// answer.
//
// A connection can break between two requests, for example when the daemon
// starts again. The request is then sent again on a new connection, which
// gives its proof first, when the request is a GET or when no byte of it
// was written. Any other request fails, because the daemon may have acted
// on it: the caller knows whether the request can be sent twice.
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	return c.do(ctx, method, path, in, out, true)
}

// send builds and sends one request with the given Accept header. It returns
// the answer, whatever its status, and the caller closes its body. A failure
// to reach the daemon is ErrNotRunning, ErrNoAnswer, or an error that names
// the route.
func (c *Client) send(ctx context.Context, method, path string, in any, accept string, withToken bool) (*http.Response, error) {
	route, _, _ := strings.Cut(path, "?")
	what := method + " " + route

	// Without the slash the path would become a part of the host name, and
	// the token would go to that host.
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("%s: the path of a request must start with a slash", what)
	}
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return nil, fmt.Errorf("%s: encode the request: %w", what, err)
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+c.addr+path, body)
	if err != nil {
		return nil, fmt.Errorf("%s: build the request: %w", what, bare(err))
	}
	if req.URL.Host != c.addr {
		return nil, fmt.Errorf("%s: the request would not go to the daemon", what)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", accept)
	if withToken {
		c.authorize(req)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, ErrNotRunning) || errors.Is(err, ErrNoAnswer) {
			// The error of dial says all there is to say.
			return nil, bare(err)
		}
		return nil, fmt.Errorf("%s: %w", what, bare(err))
	}
	return resp, nil
}

func (c *Client) do(ctx context.Context, method, path string, in, out any, withToken bool) error {
	// The words of an error name the route without its query.
	route, _, _ := strings.Cut(path, "?")
	what := method + " " + route

	resp, err := c.send(ctx, method, path, in, "application/json", withToken)
	if err != nil {
		return err
	}
	defer func() {
		// Read a short rest, so the connection can serve the next request.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return readError(resp)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAnswerBytes)).Decode(out); err != nil {
		return fmt.Errorf("%s: %w: %w", what, errNotAPI, err)
	}
	return nil
}

// bare takes the address of the request off an error of package http. The
// address can hold a query, and the words around the error name the route
// already.
func bare(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

// readError turns an answer that is not a success into a *Error.
func readError(resp *http.Response) error {
	e := &Error{Status: resp.StatusCode, Message: http.StatusText(resp.StatusCode)}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
	var body apitypes.ErrorBody
	if err == nil && json.Unmarshal(data, &body) == nil && body.Error.Code != "" {
		e.Code = body.Error.Code
		e.Message = body.Error.Message
		e.Detail = body.Error.Detail
	}
	return e
}
