package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// dialTimeout is how long the gateway waits for a connection to an engine.
// An engine listens on loopback, so a connection that takes longer is a
// failure. A reply has no time limit: a long prompt can take minutes before
// the first token.
const dialTimeout = 2 * time.Second

// credentialHeaders are the headers that carry the credentials of the
// caller. They never reach an engine. The gateway does not accept Api-Key
// or X-Goog-Api-Key as its own key: it only removes them.
var credentialHeaders = []string{"Authorization", "X-Api-Key", "Api-Key", "X-Goog-Api-Key", "Cookie", "Proxy-Authorization"}

// upstream is the engine that one request goes to.
type upstream struct {
	base *url.URL
	key  engine.Secret
}

type upstreamKey struct{}

// upstreamOf checks that a target can receive a request. A target without a
// key, or with a masked key, is not a target: the gateway never sends an
// empty or a masked key.
func upstreamOf(t Target) (*upstream, error) {
	if t.Endpoint.Key.IsZero() || t.Endpoint.Key.IsMasked() {
		return nil, errors.New("the instance has no usable engine key")
	}
	u, err := url.Parse(t.Endpoint.BaseURL)
	if err != nil || u.Scheme != "http" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.User != nil {
		return nil, errors.New("the instance has no usable engine address")
	}
	// The host is an IP literal on loopback. A name could lead elsewhere.
	ap, err := netip.ParseAddrPort(u.Host)
	if err != nil || !ap.Addr().Unmap().IsLoopback() {
		return nil, errors.New("the instance has no usable engine address")
	}
	return &upstream{base: &url.URL{Scheme: u.Scheme, Host: u.Host}, key: t.Endpoint.Key}, nil
}

// refuseNonLoopback is the Control function of the dialer of the gateway. It
// runs for each resolved address, so a name cannot lead the gateway to
// another machine.
func refuseNonLoopback(_ context.Context, _, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !ap.Addr().Unmap().IsLoopback() {
		return errors.New("the gateway connects to loopback addresses only")
	}
	return nil
}

// newProxy builds the reverse proxy and its transport. The transport is
// made for engines on loopback: it takes no proxy from the environment,
// follows no redirect, neither asks for nor decodes compression, and has no
// time limit on a reply.
func (g *Gateway) newProxy() (*httputil.ReverseProxy, interface{ CloseIdleConnections() }) {
	dialer := &net.Dialer{Timeout: dialTimeout, ControlContext: refuseNonLoopback}
	transport := &http.Transport{
		Proxy:               nil,
		DialContext:         dialer.DialContext,
		DisableCompression:  true,
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     90 * time.Second,
	}
	proxy := &httputil.ReverseProxy{
		Rewrite:        rewrite,
		Transport:      transport,
		FlushInterval:  -1,
		ModifyResponse: watchEnd,
		ErrorHandler:   g.upstreamFailed,
		// The default logger would write to the standard error.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	return proxy, transport
}

// rewrite points the outgoing request at the engine and swaps the
// credentials. With Rewrite, the proxy has removed the headers of the
// connection and every X-Forwarded header before this runs.
func rewrite(pr *httputil.ProxyRequest) {
	up := pr.In.Context().Value(upstreamKey{}).(*upstream)
	pr.SetURL(up.base)
	h := pr.Out.Header
	for _, name := range credentialHeaders {
		h.Del(name)
	}
	// The body is sent whole, so the engine has no use for the wait.
	h.Del("Expect")
	h.Set("Authorization", "Bearer "+up.key.Reveal())
}

// queryNames are the names in the query of a request that go on to an engine.
// Clients of the Anthropic API send beta=true. The gateway drops every other
// name, because an engine can log the address of a request.
var queryNames = []string{"beta"}

// engineQuery returns the part of a query that goes to an engine: the values
// of the names in queryNames, in the order that url.Values.Encode gives. A
// pair that does not parse is dropped and the others stay. A query with more
// than 10,000 pairs gives nothing.
func engineQuery(raw string) string {
	query, _ := url.ParseQuery(raw)
	kept := url.Values{}
	for _, name := range queryNames {
		if values, ok := query[name]; ok {
			kept[name] = values
		}
	}
	return kept.Encode()
}

// refuseUpgrade turns the switch of a protocol into an error. No route of
// the allow-list takes one.
func refuseUpgrade(res *http.Response) error {
	if res.StatusCode == http.StatusSwitchingProtocols {
		return errors.New("the engine tried to switch protocols")
	}
	return nil
}

// forward sends the request to the target and streams its reply back. The
// path that goes to the engine is the one of the allow-list, never the text
// that the client sent. CutAll of the Demand cuts the request: the reply
// then ends as endCut says.
func (g *Gateway) forward(w http.ResponseWriter, r *http.Request, c *call, route string, body *heldBody, t Target) {
	_, started := w.(startedWriter)
	up, err := upstreamOf(t)
	if err != nil {
		if _, seen := g.warned.LoadOrStore(t.InstanceID, true); !seen {
			g.log.Warn("the gateway cannot use an instance", "instance", t.InstanceID, "reason", err.Error())
		}
		endLoad(w, r, c, started, unreachable)
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	var cut atomic.Bool
	if g.demand != nil {
		stop := context.AfterFunc(g.demand.cutCtx, func() {
			cut.Store(true)
			cancel()
		})
		defer stop()
	}
	f := &flow{call: c, started: started}
	out := r.Clone(context.WithValue(context.WithValue(ctx, upstreamKey{}, up), flowKey{}, f))
	out.URL.Path, out.URL.RawPath = route, ""
	// Only the names of queryNames reach the engine. ForceQuery stays false, so
	// an empty query adds no bare "?".
	out.URL.RawQuery, out.URL.ForceQuery = engineQuery(r.URL.RawQuery), false
	// The proxy keeps an Upgrade header that it finds after Rewrite. The
	// engine contract has no upgrade.
	out.Header.Del("Upgrade")
	// It also keeps "Te: trailers" for gRPC. That header belongs to one
	// connection too.
	out.Header.Del("Te")
	// The body is read once, by the transport. Its chunks go back as it reads
	// them, and the close of the request gives back the rest.
	out.Body = body
	out.ContentLength = body.size
	out.TransferEncoding = nil

	ew := &eventWriter{ResponseWriter: w, isEnd: endMarkerOf(route), responses: route == responsesRoute}
	// A server timeout must not cut a stream that is still running.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	aborted := g.serveUpstream(ew, out)
	// When an error took the place of the reply, the failure event on the
	// Responses API is the gateway's own, and the record is complete already.
	if ew.failed && (c.failed == 0 || !ew.responses) {
		c.code = codeEngineError
	}
	cutBeforeEnd := cut.Load() && !f.ended.Load()
	if !cutBeforeEnd {
		if aborted {
			// The copy of the reply failed. The connection must break, so
			// the client does not take a part of the reply for the whole.
			panic(http.ErrAbortHandler)
		}
		ew.flushHeld()
		return
	}
	if ew.complete {
		// The reply was whole already: its end marker went out. The cut
		// adds nothing, and the reply counts as ended. A part of an event
		// after the marker is dropped, and the abort of the copy is not an
		// error of the reply.
		ew.held = nil
		return
	}
	g.endCut(ew, r, c, route, started)
}

var unreachable = problem{http.StatusBadGateway, codeUpstreamUnreach,
	"Spork could not reach the model. It may have stopped. Check the instance in the Spork workbench or with the spork command."}

// upstreamFailed answers when the request to the engine failed before any
// part of the reply was written.
func (g *Gateway) upstreamFailed(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		// The caller went away. Nobody reads an answer.
		return
	}
	// The text of a url.Error holds the whole address with its query. Log
	// the cause alone.
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	g.log.Warn("the request to an engine failed", "error", fmt.Sprint(err))
	f, ok := r.Context().Value(flowKey{}).(*flow)
	if !ok {
		writeProblem(w, r, unreachable)
		return
	}
	endLoad(w, r, f.call, f.started, unreachable)
}
