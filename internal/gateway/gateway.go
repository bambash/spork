package gateway

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bambash/spork/internal/engine"
)

// DefaultBodyLimit is the largest request body that the gateway reads, in
// bytes: 64 MiB. A long prompt or an image in a data URL can be large.
const DefaultBodyLimit = 64 << 20

// DefaultBodyGrace is how long a request body may take before its size gives it more time.
const DefaultBodyGrace = 30 * time.Second

// DefaultBodyIdle is how long one read of a request body may take (see pacedBody): 30
// seconds. It equals DefaultBodyGrace, so the idle limit refuses nothing in
// the first 30 seconds of a body.
const DefaultBodyIdle = 30 * time.Second

// DefaultBufferLimit is the most bytes of request bodies that the gateway holds
// at one time, all requests together: 256 MiB. One eighth of it is kept for
// bodies of at most 1 MiB, so a few large bodies cannot keep small requests
// out.
const DefaultBufferLimit = 256 << 20

// Target is one ready instance that the gateway can send a request to.
type Target struct {
	// InstanceID identifies the instance. The log names it.
	InstanceID string
	// ModelID is the ID of the model that the instance serves.
	ModelID string
	// Recipe is the recipe that the instance was loaded with, or empty.
	Recipe string
	// Names are the texts in the "model" field of a request that route to
	// this instance: the served name first, then the model ID.
	Names []string
	// Endpoint is where the engine of the instance listens, and its key.
	Endpoint engine.Endpoint
}

// Want is what a request asks for: a model, and a recipe or an empty text.
type Want struct {
	ModelID string
	Recipe  string
}

// metBy reports whether a model that is loaded with the recipe is what w
// asks for. A request without a recipe takes the model as it is loaded.
func (w Want) metBy(modelID, recipe string) bool {
	return modelID == w.ModelID && (w.Recipe == "" || recipe == w.Recipe)
}

// Targets is what the gateway asks of the fleet. The daemon adapts the
// fleet to it, so the gateway does not import the fleet.
type Targets interface {
	// Targets returns the ready instances. It is called for every request,
	// so it must be cheap and safe for concurrent use.
	Targets() []Target
}

// Clock is the time source of the gateway. fake.ManualClock fits it.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
	// Sleep waits for d, or until ctx ends. It returns the error of ctx
	// when ctx ended first.
	Sleep(ctx context.Context, d time.Duration) error
}

type systemClock struct{}

// Now returns the real time.
func (systemClock) Now() time.Time { return time.Now() }

// Sleep waits for d of real time, or until ctx ends.
func (systemClock) Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Options is what New needs to build a Gateway.
type Options struct {
	// Targets lists the ready instances. It is required. When it is a
	// *Demand, the gateway also loads a model on demand and counts the
	// requests in flight of each instance.
	Targets Targets
	// Logger takes one line for each request. Nil means slog.Default.
	Logger *slog.Logger
	// BodyLimit is the largest request body in bytes. 0 means
	// DefaultBodyLimit.
	BodyLimit int64
	// BodyGrace is the time that every request body gets, before its size
	// counts. 0 means DefaultBodyGrace. New refuses a negative value.
	BodyGrace time.Duration
	// BodyIdle is how long one read of a request body may take (see pacedBody). 0 means
	// DefaultBodyIdle. New refuses a negative value.
	BodyIdle time.Duration
	// BufferLimit is the most bytes of request bodies that the gateway holds
	// at one time, all requests together. A request that needs more gets 503
	// with the code gateway_busy. A body larger than smallBody can use the
	// limit less one eighth of it, so the rest stays for small bodies. 0 means
	// DefaultBufferLimit, or twice BodyLimit when that is more. New refuses a
	// negative value and one whose limit less its reserve is not larger than
	// BodyLimit.
	BufferLimit int64
	// Clock is the time source. Nil means the system clock.
	Clock Clock
	// Addrs returns the addresses of the machine. The Host check of a
	// listener on every address (0.0.0.0) admits each of them with the
	// port, as Serve finds them. Nil means SystemAddrs.
	Addrs func() ([]netip.Addr, error)
	// Further are further addresses at which other machines reach a listener
	// that is not on loopback. The Host and Origin checks admit each of them
	// with the port of the listener. An address that no interface holds, such
	// as the address of Windows in front of WSL2, belongs here.
	Further []netip.Addr
	// Keys holds the API keys. Nil turns the key check off: every request
	// passes it. The daemon always sets it.
	Keys *Keys
	// RequireKey makes every request of the public listener but the health
	// route need a key, also while no key exists. The daemon sets it for a
	// host that other machines can reach, so a key file that was removed
	// opens nothing.
	RequireKey bool
	// Observer, when not nil, takes one record for each request that the
	// gateway passed to an engine, when its reply has ended. The record
	// holds counts and times, never a text of the request or the reply.
	Observer Observer
}

// Gateway routes the requests of OpenAI and Anthropic clients to the ready
// instances.
type Gateway struct {
	targets Targets
	// demand is Targets as a *Demand, or nil.
	demand    *Demand
	log       *slog.Logger
	limit     int64
	bodyGrace time.Duration
	bodyIdle  time.Duration
	// buffers charges the chunks of the request bodies that the gateway holds.
	buffers    bodyBudget
	clock      Clock
	addrs      func() ([]netip.Addr, error)
	further    []netip.Addr
	keys       *Keys
	requireKey bool
	proxy      *httputil.ReverseProxy
	transport  interface{ CloseIdleConnections() }
	observer   Observer

	// held is what the public handler accepts as its own address. It is
	// empty, and so refuses every Host, until Serve sets it.
	held atomic.Pointer[held]
	// warned holds the instance IDs whose bad key was logged already.
	warned sync.Map

	mu     sync.Mutex
	srv    *http.Server
	closed bool
}

// New builds a gateway. It listens on nothing: Listen and Serve do that.
func New(opts Options) (*Gateway, error) {
	if opts.Targets == nil {
		return nil, errors.New("build the gateway: Targets is required")
	}
	if opts.BodyLimit < 0 {
		return nil, errors.New("build the gateway: the body limit must not be negative")
	}
	if opts.BodyGrace < 0 {
		return nil, errors.New("build the gateway: the body grace must not be negative")
	}
	if opts.BodyIdle < 0 {
		return nil, errors.New("build the gateway: the body idle time must not be negative")
	}
	if opts.BufferLimit < 0 {
		return nil, errors.New("build the gateway: the buffer limit must not be negative")
	}
	if opts.RequireKey && opts.Keys == nil {
		return nil, errors.New("build the gateway: RequireKey needs Keys")
	}
	g := &Gateway{
		targets:    opts.Targets,
		log:        opts.Logger,
		limit:      opts.BodyLimit,
		bodyGrace:  opts.BodyGrace,
		bodyIdle:   opts.BodyIdle,
		clock:      opts.Clock,
		addrs:      opts.Addrs,
		further:    opts.Further,
		keys:       opts.Keys,
		requireKey: opts.RequireKey,
		observer:   opts.Observer,
	}
	g.demand, _ = opts.Targets.(*Demand)
	if g.log == nil {
		g.log = slog.Default()
	}
	if g.limit == 0 {
		g.limit = DefaultBodyLimit
	}
	if g.bodyGrace == 0 {
		g.bodyGrace = DefaultBodyGrace
	}
	if g.bodyIdle == 0 {
		g.bodyIdle = DefaultBodyIdle
	}
	g.buffers.limit = opts.BufferLimit
	if g.buffers.limit == 0 {
		g.buffers.limit = max(DefaultBufferLimit, 2*g.limit)
	}
	g.buffers.reserve = g.buffers.limit / reserveShare
	// A body of the full limit must pass on an idle gateway, so the part
	// that large bodies can use must hold one.
	if g.buffers.limit-g.buffers.reserve <= g.limit {
		return nil, errors.New("build the gateway: the buffer limit less its reserve must be larger than the body limit")
	}
	if g.clock == nil {
		g.clock = systemClock{}
	}
	if g.addrs == nil {
		g.addrs = SystemAddrs
	}
	g.proxy, g.transport = g.newProxy()
	return g, nil
}

// Handler returns the handler of the public listener. It checks the Host
// and Origin headers and the content type before it routes a request.
func (g *Gateway) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { g.serve(w, r, true) })
}

// Internal returns the same routing for a caller inside the daemon, such as
// the control API. It skips the checks that belong to the public listener,
// the API key check included: the caller made them already. The workbench
// Chat uses it behind the session of the control API, so it needs no key of
// its own. It still removes the credentials of the request and adds the key
// of the engine.
//
// The request path is the path of the engine contract, such as
// /v1/chat/completions.
func (g *Gateway) Internal() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { g.serve(w, r, false) })
}
