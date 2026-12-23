// Package api is the control plane of the daemon: the admin API under
// /api/v1, the sign-in of the workbench, the event stream, and the checks
// that stand in front of them and of the workbench files.
//
// Loopback is not private. Every browser tab on the machine can send a
// request to 127.0.0.1, a web page can point a DNS name at 127.0.0.1, and
// other users of the machine can connect. So a request passes these steps,
// outermost first:
//
//  1. Panic recovery, the security headers and the request log.
//  2. The Host check, for every path. It stops DNS rebinding. On loopback
//     the server has one host, 127.0.0.1 with the control port, and one
//     origin. On every address it also has each IPv4 address of the machine,
//     each with the port (hosts.go).
//  3. The transport check, on every address. The listener serves TLS and
//     plain HTTP on one port. Plain HTTP from another machine is answered
//     only with a page load that goes to the https address, and with the
//     error https_required for every other request. Neither reaches a handler.
//  4. For /api/: the Origin and Sec-Fetch-Site checks, which stop a page of
//     another origin, also one on another port of this machine.
//  5. The body check: JSON only, and one mebibyte at most. A form of
//     another site cannot send JSON without a preflight, and the API
//     refuses every preflight.
//  6. Authentication: a bearer token, which is the admin token or the
//     session token of a workbench. Only the routes that routes.go marks as
//     open do without.
//
// The API sets and reads no cookie. A browser sends a cookie to every port
// of a host, so another server on the loopback address would receive it. A
// workbench keeps its session in the storage of its origin, which is one
// port, and sends a credential in the Authorization header. A browser
// adds that header to no request by itself, so a request that another site
// forges carries no credential.
//
// A credential must also not go to another program that has taken the port.
// So the ping route proves that this server knows a secret before a caller
// sends that secret: the admin token to the Go client, and a session to the
// workbench. A session credential works for one run of the daemon, and the
// ping route gives the run challenge of that run. Package proof defines the
// proofs and the credential.
//
// No answer carries a CORS header. Every answer carries the security
// headers. An answer of the API carries a content security policy that
// lets nothing load or run. Every other answer carries the policy of the
// workbench. The static handler sets none of these headers.
//
// The package starts no listener. The daemon serves Server.Handler on
// 127.0.0.1, or on every IPv4 address when Options.ControlHost says so. The
// handler works with any timeouts of the http.Server:
// the event stream sets its own deadlines.
//
// The http.Server must keep a connection open between two requests, which
// is its default. The Go client asks for the proof on a new connection and
// then sends its request over the same connection. It reads a server that
// closes the connection after the proof as a daemon that shuts down.
package api

import (
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/bench"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/version"
)

// Options is what New needs to build a Server.
type Options struct {
	// Layout gives the paths of the admin token file and of the session
	// file. The folders of the layout must exist: call Layout.Ensure first.
	Layout config.Layout
	// ControlPort is the TCP port that the control listener is bound to.
	ControlPort int
	// ControlHost is the address that the control listener binds:
	// 127.0.0.1, or 0.0.0.0 for every IPv4 address of the machine. Empty
	// means 127.0.0.1. On every address the Host and Origin checks also take
	// each IPv4 address of the machine and its host name, and a session
	// records whether it was made from another machine.
	ControlHost string
	// ControlFallback says that the config file names every address, but no
	// workbench password was set at the start, so the listener holds
	// 127.0.0.1. The settings of the workbench address report it.
	ControlFallback bool
	// ControlFallbackReason says why the settings name every address while the
	// listener does not hold them: apitypes.LANFallbackNoPassword or
	// apitypes.LANFallbackCertificate. Empty without a fallback.
	ControlFallbackReason string
	// Certificates tells about the certificate of the workbench on the
	// network. Nil when the listener serves no TLS: in loopback mode, and when
	// the certificate could not be made or read.
	Certificates Certificates
	// Addrs returns the addresses of the machine, for the checks on every
	// address. Nil means gateway.SystemAddrs. A test passes its own.
	Addrs func() ([]netip.Addr, error)
	// FurtherAddrs are the further addresses of network.addresses: the
	// addresses at which other devices reach this machine through a forwarded
	// port, and that no interface holds. On the network they join the hosts,
	// the origins and the URLs of the workbench. A request under one of them
	// never counts as a request of this machine, also from loopback.
	FurtherAddrs []netip.Addr
	// EndSessions makes New end every session of the workbench that an
	// earlier daemon left. The daemon sets it when the daemon before it did
	// not stop cleanly: a program that took the port in between may hold a
	// session token.
	EndSessions bool
	// seams hold the reads and the writes of the session file and the setup
	// state file. The zero value is the system. A test holds a file with them.
	seams storeSeams
	// GatewayPort is the TCP port of the gateway at the start. The API only
	// reports it. When Services.GatewaySettings is set, the meta route
	// reports the port that it gives instead, because the gateway can bind
	// again while the daemon runs.
	GatewayPort int
	// Version is the identity of this build.
	Version version.Info
	// PrivateWords returns the words that a device report must not hold.
	// Nil means bench.SystemPrivateWords. A test passes its own.
	PrivateWords func() []string
	// Demo says that the daemon runs in demo mode. The API only reports it.
	Demo bool
	// Logger takes the request log and the warnings. Nil means
	// slog.Default.
	Logger *slog.Logger
	// Static serves the workbench: webui.Handler(). With nil, every path
	// outside the API answers 404.
	Static http.Handler
	// Events is the hub that the event stream reads. With nil, the route of
	// the event stream answers with the code not_available, and
	// Meta.Features does not name "events".
	Events *events.Hub
	// Now is the clock. Nil means time.Now. A test passes its own clock.
	Now func() time.Time
	// Rand gives the random bytes of the admin token, of the login codes
	// and of the session tokens. Nil means crypto/rand.Reader. A test
	// passes its own source.
	Rand io.Reader
	// Services are the services that the routes call.
	Services Services
}

// Certificates gives what the API shows of the certificate of the workbench.
// It never gives a key.
type Certificates interface {
	WorkbenchCertificate() apitypes.WorkbenchCertificate
}

// Services holds the services that the routes call, one field for each
// service. A field is an interface that this package defines, and the daemon
// sets it to the real service.
//
// A field that is nil means that this daemon does not have the service. Its
// routes answer 503 with the code not_available, and Meta.Features does not
// name it. Leave the field nil for that: an interface that holds a nil
// pointer counts as a service.
//
// The feature tag of a field is the name of the service in Meta.Features.
// Every field needs one.
type Services struct {
	// Daemon is the daemon process itself.
	Daemon Daemon `feature:"daemon"`
	// Machine reads the profile of the machine.
	Machine Machine `feature:"machine"`
	// Fleet starts, watches and stops the engine processes.
	Fleet Fleet `feature:"fleet"`
	// Chat takes a chat completion for the workbench. It is the gateway's
	// internal handler, which streams its reply and holds no key of its own.
	Chat http.Handler `feature:"chat"`
	// Vitals holds the samples of the vitals sampler.
	Vitals Vitals `feature:"vitals"`
	// Fit says whether the models fit the machine, before a load. It is nil
	// when the fit model has no table, and the routes then answer
	// not_available.
	Fit Fit `feature:"fit"`
	// GatewaySettings reads and changes the address, the port and the
	// engines of the load on demand of the gateway while the daemon runs.
	GatewaySettings GatewaySettings `feature:"gateway_settings"`
	// Doctor runs the health checks and applies and undoes their fixes.
	Doctor Doctor `feature:"doctor"`
	// ModelFolders reads and changes the folders that the model library
	// scans, while the daemon runs.
	ModelFolders ModelFolders `feature:"model_folders"`
	// GatewayKeys lists, creates and revokes the API keys of the gateway.
	GatewayKeys GatewayKeys `feature:"gateway_keys"`
	// Usage holds the request log and the usage history.
	Usage Usage `feature:"usage"`
	// Engines lists the engines that this daemon knows, each with the copy
	// that Spork found.
	Engines Engines `feature:"engines"`
	// EngineFolders reads and changes engines.dirs, the folders of the
	// engine copies of the user, while the daemon runs.
	EngineFolders EngineFolders `feature:"engine_folders"`
	// Bench runs the benchmarks of the loaded model and keeps their
	// results.
	Bench Bench `feature:"bench"`
	// Hub searches the Hugging Face Hub and reads the detail and the model
	// card of a repo. It sends a request only when a caller asks.
	Hub Hub `feature:"hub"`
	// Integrations points other programs at the gateway: preview, apply,
	// undo and test of a change to their settings files.
	Integrations Integrations `feature:"integrations"`
	// Downloads queues and runs the downloads of the Hub into the managed
	// models folder: one at a time, with pause, resume, retry and cancel.
	Downloads HubDownloads `feature:"downloads"`
	// ModelDelete previews and runs the delete of a model of the managed
	// models folder.
	ModelDelete ModelDelete `feature:"model_delete"`
	// ModelStorage measures the space of the models of the model folders,
	// and gives the last use of each model.
	ModelStorage ModelStorage `feature:"model_storage"`
	// ModelNotes names the items of the model folders that the model list
	// leaves out, such as a link, and the reason of each.
	ModelNotes ModelNotes `feature:"model_notes"`
	// EngineCopies makes a copy of an engine the default, checks a copy
	// again, and takes a copy out of Spork.
	EngineCopies EngineCopies `feature:"engine_copies"`
	// Catalog gives the catalog of the models that Spork knows to run, with
	// the source of every claim. It is data inside the binary.
	Catalog Catalog `feature:"catalog"`
	// ModelSettings saves and clears the launch settings of each model. A
	// start that names no settings uses them.
	ModelSettings ModelSettings `feature:"model_settings"`
	// Notifications lists, reads and dismisses the notifications of the
	// workbench. A session of the network may read and dismiss them.
	Notifications Notifications `feature:"notifications"`
	// Chats keeps the conversations of the workbench Chat, and the setting
	// that turns the keeping on and off. A session may read, save and delete
	// them, also from another device.
	Chats Chats `feature:"chats"`
	// EngineInstalls lists the releases of the engines that have a channel,
	// and installs a release beside the copies that exist. Starting and
	// cancelling an install needs the admin token or a session of this
	// machine.
	EngineInstalls EngineInstalls `feature:"engine_install"`
	// Prep converts models to Basalt packs.
	Prep Prep `feature:"prep"`
	// UpdateCheck reports the daily check of the engine releases. The
	// settings route reads and writes updates.check beside it.
	UpdateCheck UpdateCheck `feature:"update_check"`
}

// Daemon is what the API asks of the daemon process.
type Daemon interface {
	// RequestStop asks the daemon to shut down. It decides the wait at once:
	// it refuses new gateway requests, reads the requests in flight, and
	// returns that count with the wait that the daemon will use. The wait is
	// 0 when nothing is in flight, or when a stop waits already: a request
	// while a stop waits ends that wait. With engines, the daemon unloads
	// every instance after the wait. The daemon stops later; the answer to
	// the caller is on its way before the API calls the daemon again.
	RequestStop(wait time.Duration, engines bool) (inFlight int, waitFor time.Duration)
}

// features returns the value of Meta.Features: the names of the services
// that are set, in the order of the fields, and then the event stream when
// the server has a hub. The result is never nil, so it is a list in JSON.
func features(services Services, hasEvents bool) []string {
	out := []string{}
	v := reflect.ValueOf(services)
	for i := range v.NumField() {
		if !v.Field(i).IsNil() {
			out = append(out, v.Type().Field(i).Tag.Get("feature"))
		}
	}
	if hasEvents {
		out = append(out, eventsFeature)
	}
	return out
}

// Server is the control plane. New builds it, Handler serves it, and Close
// ends its event streams.
type Server struct {
	log      *slog.Logger
	now      func() time.Time
	static   http.Handler
	hub      *events.Hub
	services Services
	meta     apitypes.Meta
	// hosts are what the Host and Origin checks accept, and they tell a
	// request of this machine from one of the network.
	hosts *hostRules
	// certs gives the certificate of the workbench on the network. Nil when
	// the listener serves no TLS.
	certs Certificates
	// controlFallbackReason says why the settings name every address while
	// the listener does not hold them. Empty without a fallback.
	controlFallbackReason string
	// origin is the one origin of the server, such as
	// "http://127.0.0.1:8765".
	origin string
	// aliases are the hosts that a person may type in place of the host of
	// the server: localhost with the control port. A request for a page
	// under an alias is sent on to the origin. Nothing else is answered
	// under an alias.
	aliases []string

	// configFile is the config file, which the settings of the workbench
	// address read and write.
	configFile string
	// controlHost and controlPort are where the control listener is bound.
	controlHost string
	controlPort int
	// controlFallback is Options.ControlFallback.
	controlFallback bool

	auth *authenticator

	// setup keeps the choices of the first-run setup in the state folder.
	setup *setupStore

	// version is the identity of this build. The device report writes it.
	version version.Info
	// privateWords returns the words that a device report must not hold.
	privateWords func() []string

	mux     *http.ServeMux
	access  map[string]access
	handler http.Handler

	closeOnce sync.Once
	closed    chan struct{}
	// streams is the number of event streams that run on this server.
	streams atomic.Int64

	// bodyTime is how long a request may take to send its body. Tests
	// shorten it.
	bodyTime time.Duration

	// The settings of the event stream. Tests replace them.
	heartbeat   time.Duration
	eventBuffer int
	newTicker   func(time.Duration) (ticks <-chan time.Time, stop func())
}

// New builds the control plane. It reads the admin token from the token
// file of the layout, and creates the file when there is none. It reads the
// sessions of the workbenches from the session file, so a session survives
// a restart of the daemon.
//
// A token file that does not hold a token of the right form is replaced by
// a new token, and so is a token file that other users of the machine can
// read. A new token ends every session, and so does Options.EndSessions.
// New fails when it must end the sessions and can neither replace nor
// remove the session file.
func New(opts Options) (*Server, error) {
	if !filepath.IsAbs(opts.Layout.Home) {
		return nil, fmt.Errorf("build the admin API: the home directory %q is not a full path", opts.Layout.Home)
	}
	if opts.ControlPort < 1 || opts.ControlPort > 65535 {
		return nil, fmt.Errorf("build the admin API: the control port %d is not a port from 1 to 65535", opts.ControlPort)
	}
	controlHost := opts.ControlHost
	if controlHost == "" {
		controlHost = "127.0.0.1"
	}
	if controlHost != "127.0.0.1" && controlHost != "0.0.0.0" {
		return nil, fmt.Errorf("build the admin API: the control host %q is not 127.0.0.1 or 0.0.0.0", opts.ControlHost)
	}
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	random := opts.Rand
	if random == nil {
		random = rand.Reader
	}
	addrs := opts.Addrs
	if addrs == nil {
		addrs = gateway.SystemAddrs
	}
	privateWords := opts.PrivateWords
	if privateWords == nil {
		privateWords = bench.SystemPrivateWords
	}

	auth, err := newAuthenticator(opts.Layout, opts.EndSessions, now, random, log, opts.seams)
	if err != nil {
		return nil, fmt.Errorf("build the admin API: %w", err)
	}
	// The control listener binds this one address. A name such as localhost
	// can lead to another program, so it is no host of the server.
	host := "127.0.0.1:" + strconv.Itoa(opts.ControlPort)

	hosts := newHostRules(opts.ControlPort, controlHost == "0.0.0.0", addrs, now, log)
	hosts.https = opts.Certificates != nil
	hosts.further = opts.FurtherAddrs
	s := &Server{
		log:      log,
		now:      now,
		static:   opts.Static,
		hub:      opts.Events,
		services: opts.Services,
		certs:    opts.Certificates,
		meta: apitypes.Meta{
			Version:     opts.Version.Version,
			Commit:      opts.Version.Commit,
			Demo:        opts.Demo,
			ControlPort: opts.ControlPort,
			GatewayPort: opts.GatewayPort,
			Home:        opts.Layout.Home,
			Features:    features(opts.Services, opts.Events != nil),
		},
		hosts:                 hosts,
		configFile:            opts.Layout.ConfigFile(),
		controlHost:           controlHost,
		controlPort:           opts.ControlPort,
		controlFallback:       opts.ControlFallback,
		controlFallbackReason: opts.ControlFallbackReason,
		origin:                "http://" + host,
		aliases:               []string{"localhost:" + strconv.Itoa(opts.ControlPort)},
		auth:                  auth,
		setup:                 newSetupStore(opts.Layout, now, log, opts.seams),
		version:               opts.Version,
		privateWords:          privateWords,
		mux:                   http.NewServeMux(),
		access:                make(map[string]access),
		closed:                make(chan struct{}),
		bodyTime:              bodyTime,
		heartbeat:             heartbeatInterval,
		eventBuffer:           eventQueueSize,
		newTicker:             systemTicker,
	}
	s.routes()

	api := s.checkOrigin(s.checkBody(http.HandlerFunc(s.dispatch)))
	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isAPIPath(r.URL.Path) {
			api.ServeHTTP(w, r)
			return
		}
		s.serveStatic(w, r)
	})
	s.handler = s.recoverPanics(secureAnswers(s.logRequests(s.limitBodyTime(s.checkHost(s.checkTransport(root))))))
	return s, nil
}

// Handler returns the whole handler of the control listener: the admin API
// and the workbench files, behind the security checks.
func (s *Server) Handler() http.Handler {
	return s.handler
}

// Close ends every event stream, and every later one at its start. The
// other routes keep working.
//
// An event stream never ends by itself, and http.Server.Shutdown waits for
// it. So the daemon calls Close before Shutdown, or registers it with
// http.Server.RegisterOnShutdown. Close can be called more than once.
func (s *Server) Close() {
	s.closeOnce.Do(func() { close(s.closed) })
}

// systemTicker is the ticker of the heartbeat outside of tests.
func systemTicker(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}
