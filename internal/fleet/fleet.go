package fleet

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/bambash/spork/internal/advisor"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/recipe"
	"github.com/bambash/spork/internal/store"
)

const (
	// engineHost is the address that every engine listens on. An engine is
	// never reachable from another machine: the gateway is the only door.
	engineHost = "127.0.0.1"
	// stopHelperCommand is the hidden command of the Spork program that
	// sends the stop request on Windows.
	stopHelperCommand = "proc-signal"
	// keptEnded is the number of ended instances that stay in the list.
	keptEnded = 10
	// failureLogLines is the number of log lines that a failure keeps.
	failureLogLines = 40
	// closeReserve is the part of the time of Close that a stop keeps for
	// the hard end: ending the process tree and seeing it gone. The end goes
	// to every process at the start of it, so a few seconds are enough to
	// send it and to see an engine go. It is also the limit of the hard end
	// when Close runs out of time, and the time that Close waits for it.
	closeReserve = 3 * time.Second
)

// Processes is the part of the process manager that the fleet uses.
// *proc.Manager has these methods, and a test passes a fake.
type Processes interface {
	// Start starts a process and returns its identity.
	Start(ctx context.Context, spec proc.Spec) (proc.Identity, error)
	// Stop stops the process and every process that descends from it. It
	// returns nil when all of them are gone.
	Stop(ctx context.Context, id proc.Identity, opts proc.StopOptions) error
	// Wait blocks until the process has ended, and returns its exit code
	// when the code is known.
	Wait(ctx context.Context, id proc.Identity) (exitCode int, known bool, err error)
	// Alive reports whether the process runs. It reports true when the
	// system cannot say.
	Alive(id proc.Identity) bool
	// Processes lists the processes that run, with the file name of each
	// program. The fleet reads it once at start, to confirm the saved
	// identity of an engine process and, where the boot ID does not prove
	// the process, the saved program.
	Processes() ([]proc.Info, error)
}

// Deps is what New needs to build a Manager.
type Deps struct {
	// Engines holds the adapters. The fleet reaches every engine through
	// it.
	Engines *engine.Registry
	// Models lists the models that can be served.
	Models ModelSource
	// Installs gives the copy of an engine to start.
	Installs Installs
	// Procs starts and stops the engine processes.
	Procs Processes
	// Events gets an event for every change of an instance. Nil means that
	// no event is sent.
	Events events.Publisher
	// Layout gives the paths under the home directory. The folders of the
	// layout must exist: call Layout.Ensure first.
	Layout config.Layout
	// Ports is the range of TCP ports for the engine processes.
	Ports config.Engines
	// Self is the absolute path of the Spork program. With the hidden
	// command "proc-signal" it is the stop helper on Windows.
	Self string
	// Clock is the time source. Nil means the real time.
	Clock Clock
	// Rand gives the random bytes of the instance IDs and of the engine
	// keys. Nil means crypto/rand.Reader.
	Rand io.Reader
	// PortFree reports whether a port is free on 127.0.0.1. Nil means that
	// the fleet tries to listen on the port.
	PortFree func(port int) bool
	// Environ returns the environment of the Spork process. An adapter
	// keeps an allow-list of it for the engine process. Nil means
	// os.Environ.
	Environ func() []string
	// BootID returns the text that names this run of the system, or an empty
	// text when the system needs none. Nil means proc.BootID.
	BootID func() (string, error)
	// ReadFile reads the state file. Nil means the system. A test gives a
	// function that fails.
	ReadFile func(path string) ([]byte, error)
	// Logger takes the messages of the fleet. Nil means slog.Default.
	Logger *slog.Logger
	// InFlight returns the number of gateway requests that an instance
	// answers now. Idle unload and Swap leave an instance alone while it
	// answers one, and InFlightChanged puts it into the snapshot. Nil means
	// that no request is ever in flight. InFlightChanged calls it with the
	// mutex of the Manager held, so it must take no lock that is held while
	// the fleet is called.
	InFlight func(instanceID string) int
	// StopOnClose makes Close stop every instance that has not ended, a
	// ready one too. Without it Close stops only an instance whose model is
	// not ready yet, and leaves a ready engine running for the next daemon
	// to take over. Tests of the daemon set it, so that no engine outlives
	// a test.
	StopOnClose bool
	// NoRestore makes New skip the content of the state file. The fleet
	// starts empty: it neither takes over nor stops a process that an
	// earlier daemon started, and it leaves the folder of the instances as
	// it is. A state file that exists and cannot be read still refuses the
	// start. A demo daemon sets it, because its home folder belongs to one
	// run.
	NoRestore bool
	// Machine reads the profile of the machine, for the launch settings
	// that Spork proposes. The fleet calls it only for a model of an engine
	// that a rule covers. Nil means that Spork proposes nothing: such a
	// model gets the status machine_unknown.
	Machine func(ctx context.Context) (machine.Profile, error)
	// Advise gives the advice of a failure. It is nil for advisor.Advise.
	// A test replaces it to check that a fault in the advisor is contained.
	Advise func(advisor.Input) advisor.Advice
	// Recipes are the rules that propose launch settings. Nil means
	// recipe.Builtin().
	Recipes *recipe.Rules
	// FitCoefficients is the table of the fit model. Nil turns the fit
	// routes off: FitList and Fit then fail, and the daemon does not offer
	// them.
	FitCoefficients *fit.Coefficients
	// Samples returns the vitals samples, oldest first. The fit model reads
	// the window of samples since the last instance ended. Nil means that
	// no sample is ever read, so every verdict is machine_settling.
	Samples func() []apitypes.Vitals
	// MachineKept returns the machine profile that any caller read last.
	// The fit route uses it for the proposed launch settings, so it never
	// reads the machine itself. Nil, or a false result, means that no
	// profile is kept, and the proposal gives no value.
	MachineKept func() (machine.Profile, bool)
	// GPUOnlyBytes returns the weights that the engine keeps in the GPU memory,
	// or 0. Nil means not known.
	GPUOnlyBytes func(fit.Model) int64
	// LoadBytes returns the size of the weights that the engine loads, when the
	// catalog holds a smaller one than the files, or 0. Nil means not known.
	LoadBytes func(fit.Model) int64
	// KnownFailures returns the known failures of a model of the catalog, for
	// every kind of GPU memory. Nil means that none is known.
	KnownFailures func(fit.Model) []apitypes.CatalogKnownFailure
	// CacheReads returns the measured sizes of the conversation cache, or nil.
	// Nil means not known.
	CacheReads func(fit.Model) []fit.CacheRead
	// Hold keeps new gateway requests away from an instance until release is
	// called. A load that replaces the instance calls it before it counts the
	// requests in flight. It is called with no lock of the Manager held. Nil
	// means that there is no gateway.
	Hold func(instanceID string) (release func())
	// HeldMemory reads the GPU memory and the RAM that the processes hold
	// together. A nil number has no reading. Nil means that nothing is read.
	HeldMemory func(ids []proc.Identity) (gpu, ram *int64, err error)
}

// StartRequest names the model to start and its launch settings.
type StartRequest struct {
	// Model is the ID of the model, as the ModelSource knows it.
	Model string
	// Options are the launch settings by option name, as decoded JSON: a
	// value is a string, a number or a boolean.
	Options map[string]any
	// IgnoreUnsupported skips the check that the engine copy knows the
	// architecture of the model. A load on demand never sets it.
	IgnoreUnsupported bool
	// Replace is the ID of the loaded instance that this load replaces. With
	// it the start waits for the replies of that instance, then unloads it.
	// The answer is an instance in the state queued. Empty means a plain
	// start.
	Replace string
	// ReplacePinned lets Replace unload a pinned model.
	ReplacePinned bool
	// Recipe is the name of a recipe of the model. A start with it sends the
	// settings of the recipe. The request names the options or the recipe,
	// and the API refuses both; with both, the options win (launchChoice).
	// Empty means no recipe.
	Recipe string
}

// Serving describes one instance in the state ready, for the gateway.
//
// A Serving holds the engine key in its endpoint. Never log it, never save
// it, and never send it to a client.
type Serving struct {
	// InstanceID is the ID of the instance.
	InstanceID string
	// ModelID is the ID of the model.
	ModelID string
	// ServedName is the name under which the engine serves the model.
	ServedName string
	// Recipe is the recipe that the instance was loaded with, or empty.
	Recipe string
	// Endpoint is where the engine listens, with the key that it asks of
	// its callers.
	Endpoint engine.Endpoint
}

// Use names the copy of an engine that an instance runs from.
type Use struct {
	// InstanceID is the ID of the instance.
	InstanceID string
	// Engine is the ID of the engine.
	Engine engine.ID
	// Root is the folder of the copy: the Root of its engine.Installation.
	Root string
}

// Manager starts, watches and stops the instances. New builds it. Its
// methods are safe for use by several goroutines.
type Manager struct {
	engines  *engine.Registry
	models   ModelSource
	installs Installs
	procs    Processes
	events   events.Publisher
	layout   config.Layout
	ports    config.Engines
	helper   []string
	clock    Clock
	random   io.Reader
	portFree func(port int) bool
	environ  func() []string
	// stateFile holds the state file. New reads it, and a save writes it
	// only once the read has settled the content.
	stateFile *store.File
	// boot names this run of the system. It is empty when it is not known.
	// New sets it, and it never changes.
	boot string
	// bootless says that the system needs no boot ID: its creation stamps are
	// dates. It is false when the boot ID could not be read. New sets it.
	bootless    bool
	log         *slog.Logger
	stopOnClose bool
	inFlight    func(instanceID string) int
	// hold keeps new gateway requests away from an instance. It returns the
	// release. It is never nil: New sets a function with no effect.
	hold func(instanceID string) (release func())
	// heldMemory reads the memory of the processes of a ready engine. It is
	// nil when nothing is read: then no watcher reads.
	heldMemory func(ids []proc.Identity) (gpu, ram *int64, err error)
	// readMachine reads the machine profile for the proposed launch
	// settings. It is nil when the fleet proposes nothing.
	readMachine func(ctx context.Context) (machine.Profile, error)
	// advise gives the advice of a failure. It is advisor.Advise unless a
	// test replaces it.
	advise func(advisor.Input) advisor.Advice
	// factsTimeout bounds the read of readMachine for the advice of a
	// failure. Zero means adviceFactsTimeout.
	factsTimeout time.Duration
	// recipes are the rules of the proposed launch settings.
	recipes recipe.Rules
	// saved holds the launch settings that were saved for each model.
	saved *savedSettings
	// facts holds the facts that the owner set for each model, for the
	// model list of the gateway.
	facts *savedFacts
	// archs reads the architecture names of the engine copies. It keeps
	// what it read in memory.
	archs *engine.ArchitectureReader

	// ctx ends when the Manager closes. The watchers run under it.
	ctx    context.Context
	cancel context.CancelFunc
	// work counts the watchers, the starts that are under way, the queued loads,
	// and the saves that SetPolicy and requestStop make in the goroutine of
	// their caller. Close waits for all of them.
	work sync.WaitGroup
	// copySearch runs one search for an engine copy at a time for the fit of
	// the catalog. It has its own lock and never takes m.mu.
	copySearch copySearch

	// saveMu lets one goroutine at a time write the state file, so the file
	// that is written last holds the newest state. It guards no memory.
	saveMu sync.Mutex
	// afterSave, when it is not nil, gets each state file that save has
	// written, in the order of the writes, with saveMu held. A test sets it
	// before the first start. The daemon leaves it nil.
	afterSave func(stateFile)

	// mu guards the fields below, and the fields of an instance that the
	// comment of instance names. Hold it for a short time only. Never hold
	// it across a call to an adapter, to procs, to events or to a file.
	mu sync.Mutex
	// list holds the instances, newest first.
	list []*instance
	// reserved is true while a start is under way. It makes a second start
	// fail as busy before the first one has an instance to show.
	reserved bool
	// pending is the instance of a start whose process runs and whose state
	// is not saved yet. It is in the state file and in no list.
	pending *instance
	closed  bool
	// refusingReplace is set when a stop begins: CancelQueued sets it under mu.
	// From then on no replacement starts, so the stop ends with the loaded
	// model in place.
	refusingReplace bool
	// closeBy is when the context of Close ends. A stop that the watcher
	// begins while the Manager closes must be over by then. It is zero when
	// that context has no deadline.
	closeBy time.Time
	// policy is the idle time and the pinned models. policyCtx ends when the
	// policy changes, and endPolicyCtx ends it: a watcher that waits on it
	// looks at the policy again.
	policy       apitypes.FleetPolicy
	policyCtx    context.Context
	endPolicyCtx context.CancelFunc
	// outbox holds the events that wait to be published, oldest first.
	// flushing is true while a goroutine publishes them.
	outbox   []queued
	flushing bool
	// queuedSeq numbers the events in the order of the changes. savedSeq is
	// the number of the last event whose change a finished save covers.
	queuedSeq, savedSeq uint64
	// startSeq is the number of the last start that took the place. reserve
	// counts it up.
	startSeq uint64
	// marks holds the failed loads on demand that the fleet remembers, by
	// model and recipe. See CheckLoad. They live in memory only.
	marks map[Want]loadMark
	// prepCheck reports whether a prep job is reserved or runs, and the ID of
	// that job. It is nil until the daemon sets it. reserve, CheckLoad and
	// Swap call it with mu held, so it must take no lock that is held while
	// the fleet is called.
	prepCheck func() (busy bool, job string)
	// fitKept is the machine reading that the start of the instance kept. The
	// state file holds a copy of it, so a daemon that takes the engine over has
	// it too (D1517). The fit route reads it while an instance has not
	// ended, and it is dropped when none may still run. After the last end it
	// stays for fitHoldAfterEnd, so a quick start can use it.
	fitKept *fit.Machine
	// are off.
	fitCoef *fit.Coefficients
	// fitSamples, fitMachineKept and fitEvaluate are the inputs of the fit
	// route. Each is set by New. fitEvaluate is fit.Evaluate unless a test
	// replaces it.
	fitSamples     func() []apitypes.Vitals
	fitMachineKept func() (machine.Profile, bool)
	fitGPUOnly     func(fit.Model) int64
	fitLoadBytes   func(fit.Model) int64
	fitCacheReads  func(fit.Model) []fit.CacheRead
	// knownFailures is Deps.KnownFailures. knownFailuresOf reads it.
	knownFailures func(fit.Model) []apitypes.CatalogKnownFailure
	fitEvaluate   func(fit.Input, fit.Coefficients) fit.Verdict
	// fitGap, when it is set, runs in the gap of a start that works out its
	// reading, with the lock released. Tests use it to ask the routes meanwhile.
	fitGap func()
	// fitStage, when it is set, runs at each stage of a fit check with the model
	// ID. Tests use it to make one stage fail.
	fitStage func(model, stage string)
}

// queued is one event in the outbox.
type queued struct {
	snap apitypes.Instance
	seq  uint64
	// durable says that the event carries a change of the state. It leaves
	// only after the state file holds that change, so a client that saw the
	// event and a daemon that starts again agree.
	durable bool
}

// instance is one engine start.
//
// The mutex of the Manager guards snap, stopAsked, stopErr, retrying,
// changed, lastEvent, inFlightDue, tree and record. The other fields are set
// before any other goroutine can reach the instance, and they never change.
type instance struct {
	// id is the ID of the instance, and started is when its process
	// started. The snapshot holds both too. These two can be read with no
	// lock.
	id      string
	started time.Time

	// snap is the public form of the instance.
	snap apitypes.Instance
	// stopAsked is true when a caller or Close asked for the stop.
	stopAsked bool
	// stopErr is why the stop failed: the process may still run. The
	// watcher sets it before it closes done. While it is set, the instance
	// blocks a new start and stays in the list, and a stop tries again.
	stopErr error
	// retrying is closed when a stop that tries again is over. It is nil
	// while no such stop runs.
	retrying chan struct{}
	// changed is true while the progress, the detail or the context length
	// has a value that no event has carried yet.
	changed bool
	// lastEvent is when the last event of this instance entered the queue.
	lastEvent time.Time
	// inFlightDue is true while a later event of a new count of requests in
	// flight is planned.
	inFlightDue bool

	engineID engine.ID
	adapter  engine.Engine
	// root is the folder of the engine copy that the instance runs from.
	root string
	// Key is the engine key, and Endpoint holds it too. The fields are
	// exported as engine.Secret asks: fmt then prints the mask for them, and
	// not the text, whatever prints the instance.
	Key      engine.Secret
	Endpoint engine.Endpoint

	identity proc.Identity
	// program is the file name of the program of the engine process.
	program string
	// boot names the run of the system in which the process started, or is
	// empty.
	boot string
	// tree holds the processes that descend from the first process, as
	// recordTree read them last. The slice is replaced and never changed.
	tree []proc.Identity
	// fromStart says that identity is a root that Procs.Start made.
	fromStart    bool
	stopRule     engine.StopRule
	readyTimeout time.Duration
	logFile      string
	// dir is the instance folder, and files are the files of the plan in
	// it and the key file of the fleet.
	dir   string
	files []string
	// restored is true for an instance that was read from the state file
	// and that the fleet did not take over. It has no key and no watcher.
	restored bool
	// record is the record of the state file while the key file of a ready
	// engine cannot be read, and nil otherwise. The state file keeps it as it
	// is, so that the next daemon finds a ready engine. See awaitKey.
	record *savedInstance
	// attached is true for an instance whose engine the fleet took over at
	// its start, and attachedAt is when. Such an engine is ready already.
	attached   bool
	attachedAt time.Time
	// options are the launch settings that the start sent. They are nil for
	// an instance that this daemon did not start.
	options engine.Options
	// basis is what the load depended on, for the mark of a failed load on
	// demand.
	basis loadBasis
	// onDemand says that the gateway asked for the load.
	onDemand bool
	// comeback is the model to start again when this load fails before its
	// model is ready, or nil.
	comeback *comebackTarget
	// nudge asks followFaults to look at the engine log. It holds one entry.
	nudge chan struct{}
	// seq is the number of the start among the starts that took the place.
	seq uint64
	// queued says that the instance waits to load and has no process. It is
	// set before the instance is in the list and never changes. The start
	// that follows the wait replaces the whole record: see replace.go.
	queued bool

	// wakeCtx ends when the watcher must stop its wait: the process has
	// ended, somebody asked for the stop, or the Manager closes. wake ends
	// it.
	wakeCtx context.Context
	wake    context.CancelFunc
	// done is closed when the watcher has returned: the instance has ended,
	// or the Manager closes.
	done chan struct{}
}

// New builds the fleet and reads the state file of the home directory,
// unless Deps.NoRestore is set.
//
// An instance that the state file names as running belongs to an earlier
// daemon. New takes a ready engine over when it can prove that the engine is
// its own and serves, and ends the other ones: see takeOver. That can take
// as long as an engine takes to stop, and probeLimit for the question to a
// ready engine.
//
// When the state file exists and cannot be read, New fails with ErrStateNotRead
// and changes nothing.
func New(deps Deps) (*Manager, error) {
	switch {
	case deps.Engines == nil:
		return nil, errors.New("build the fleet: there is no engine registry")
	case deps.Models == nil:
		return nil, errors.New("build the fleet: there is no model source")
	case deps.Installs == nil:
		return nil, errors.New("build the fleet: there is no source of engine copies")
	case deps.Procs == nil:
		return nil, errors.New("build the fleet: there is no process manager")
	case !filepath.IsAbs(deps.Layout.Home):
		return nil, fmt.Errorf("build the fleet: the home directory %q is not a full path", deps.Layout.Home)
	case !filepath.IsAbs(deps.Self):
		return nil, fmt.Errorf("build the fleet: the path of the Spork program %q is not a full path", deps.Self)
	case deps.Ports.PortMin < 1 || deps.Ports.PortMax > 65535 || deps.Ports.PortMin > deps.Ports.PortMax:
		return nil, fmt.Errorf("build the fleet: %d to %d is not a range of ports", deps.Ports.PortMin, deps.Ports.PortMax)
	}
	m := &Manager{
		engines:     deps.Engines,
		models:      deps.Models,
		installs:    deps.Installs,
		procs:       deps.Procs,
		events:      deps.Events,
		layout:      deps.Layout,
		ports:       deps.Ports,
		helper:      []string{deps.Self, stopHelperCommand},
		clock:       deps.Clock,
		random:      deps.Rand,
		portFree:    deps.PortFree,
		environ:     deps.Environ,
		log:         deps.Logger,
		stopOnClose: deps.StopOnClose,
		inFlight:    deps.InFlight,
		readMachine: deps.Machine,
		advise:      deps.Advise,
		marks:       map[Want]loadMark{},
		archs:       engine.NewArchitectureReader(),
	}
	if m.advise == nil {
		m.advise = advisor.Advise
	}
	if m.clock == nil {
		m.clock = systemClock{}
	}
	if m.random == nil {
		m.random = rand.Reader
	}
	if m.portFree == nil {
		m.portFree = loopbackPortFree
	}
	if m.environ == nil {
		m.environ = os.Environ
	}
	if m.log == nil {
		m.log = slog.Default()
	}
	readBoot := deps.BootID
	if readBoot == nil {
		readBoot = proc.BootID
	}
	boot, err := readBoot()
	if err != nil {
		m.log.Warn("the fleet cannot read the boot ID; after a restart of the daemon it checks an engine by its program name",
			"error", err.Error())
		boot = ""
	}
	m.boot = boot
	m.bootless = err == nil && boot == ""
	m.stateFile = store.NewFile(m.statePath(), store.FileOptions{Now: m.clock.Now, ReadFile: deps.ReadFile})
	if m.inFlight == nil {
		m.inFlight = func(string) int { return 0 }
	}
	m.heldMemory = deps.HeldMemory
	m.hold = deps.Hold
	if m.hold == nil {
		m.hold = func(string) func() { return func() {} }
	}
	m.saved = openSavedSettings(filepath.Join(deps.Layout.StateDir(), savedSettingsFile), m.clock.Now, m.log)
	m.facts = openSavedFacts(filepath.Join(deps.Layout.StateDir(), factsFile), m.clock.Now, m.log)
	m.recipes = recipe.Builtin()
	if deps.Recipes != nil {
		m.recipes = *deps.Recipes
	}
	m.fitCoef = deps.FitCoefficients
	m.fitSamples = deps.Samples
	m.fitMachineKept = deps.MachineKept
	m.fitGPUOnly = deps.GPUOnlyBytes
	m.fitLoadBytes = deps.LoadBytes
	m.fitCacheReads = deps.CacheReads
	m.knownFailures = deps.KnownFailures
	m.fitEvaluate = fit.Evaluate
	// The watchers outlive every call that starts one, so no context of a
	// caller covers them.
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.policy = apitypes.FleetPolicy{Pinned: []string{}}
	m.policyCtx, m.endPolicyCtx = context.WithCancel(m.ctx)
	if deps.NoRestore {
		err = m.settleStateFile()
	} else {
		err = m.restore()
	}
	if err != nil {
		m.cancel()
		return nil, fmt.Errorf("build the fleet: %w", err)
	}
	return m, nil
}

// loopbackPortFree reports whether a program can listen on the port on
// 127.0.0.1 now.
func loopbackPortFree(port int) bool {
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", net.JoinHostPort(engineHost, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// Models returns the models of the model source, drafts and files of an
// unknown type included, in the order of the source. Each has its kind, never
// empty. The result is never nil.
func (m *Manager) Models(ctx context.Context) ([]apitypes.Model, error) {
	// A facts file that was not read is tried again, as Advertised does. known
	// returns from memory when the file was read, so a usual call reads nothing.
	_ = m.facts.known()
	list := m.models.List
	if full, ok := m.models.(FullSource); ok {
		list = full.ListAll
	}
	entries, err := list(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the models: %w", err)
	}
	unsupported := m.unsupportedAmong(ctx, entries)
	out := make([]apitypes.Model, 0, len(entries))
	for _, e := range entries {
		model := apitypes.Model{
			ID:            e.Ref.ID,
			Name:          e.Title,
			Engine:        string(e.Engine),
			Format:        string(e.Ref.Format),
			SizeBytes:     e.SizeBytes,
			ContextLength: e.Ref.ContextLength,
			Vision:        e.Ref.Vision,
			Demo:          e.Demo,
			Path:          e.Ref.Path,
			Kind:          wireKind(e.Kind),
			GeneralType:   e.GeneralType,
			Architecture:  e.Architecture,
		}
		if !e.Kind.IsOther() {
			model.ServedName = e.Ref.Name
		}
		// A draft takes no short name (D1064). A short name that a file holds for
		// it is not stated, as the gateway does not use it.
		if !e.Kind.IsOther() && !e.Kind.IsDraft() {
			model.Alias = m.facts.get(e.Ref.ID).Alias
		}
		if u := unsupported[e.Ref.ID]; u != nil {
			model.Unsupported = u.wire()
		}
		out = append(out, model)
	}
	return out, nil
}

// wireKind returns the kind of a model for the wire. The zero value and every
// kind that is neither a draft nor KindOther are a model.
func wireKind(k ModelKind) apitypes.ModelKind {
	switch {
	case k.IsDraft():
		return apitypes.ModelKindDraft
	case k.IsOther():
		return apitypes.ModelKindOther
	default:
		return apitypes.ModelKindModel
	}
}

// List returns the instances, newest first: the one that runs, and the last
// ones that ended. The result is never nil.
func (m *Manager) List() []apitypes.Instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]apitypes.Instance, 0, len(m.list))
	for _, in := range m.list {
		out = append(out, cloneSnapshot(in.snap))
	}
	return out
}

// Get returns the instance with the given ID. It returns false when the
// fleet knows no such instance.
func (m *Manager) Get(id string) (apitypes.Instance, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in := m.findLocked(id)
	if in == nil {
		return apitypes.Instance{}, false
	}
	return cloneSnapshot(in.snap), true
}

// Serving returns every instance in the state ready, with the endpoint of
// its engine. The gateway sends its requests there.
//
// The result holds the engine keys. Never log it, never save it, and never
// send it to a client.
func (m *Manager) Serving() []Serving {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Serving
	for _, in := range m.list {
		if in.snap.State != apitypes.InstanceReady {
			continue
		}
		out = append(out, Serving{
			InstanceID: in.snap.ID,
			ModelID:    in.snap.Model,
			ServedName: in.snap.ServedName,
			Recipe:     in.snap.Recipe,
			Endpoint:   in.Endpoint,
		})
	}
	return out
}

// InUse names the engine copy of every instance that has not ended, and of
// every instance whose end a stop could not confirm. The engine manager
// asks it before it removes or replaces a copy.
func (m *Manager) InUse() []Use {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Use
	for _, in := range m.list {
		if mayRun(in) {
			out = append(out, Use{InstanceID: in.snap.ID, Engine: in.engineID, Root: in.root})
		}
	}
	return out
}

// Occupied returns the number of instances that may run, plus one while a start
// is under way and has no instance in the list yet. Prep asks it before a
// conversion starts, so a start that reserved the slot first is seen.
func (m *Manager) Occupied() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, in := range m.list {
		if mayRun(in) {
			n++
		}
	}
	if m.reserved || m.pending != nil {
		n++
	}
	return n
}

// SetPrepCheck gives the fleet the question whether a prep job runs. While the
// answer is yes, the fleet starts no engine and refuses a load on demand. check
// is called with the mutex of the Manager held, so it must take no lock that is
// held while the fleet is called. Nil removes the check.
func (m *Manager) SetPrepCheck(check func() (busy bool, job string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prepCheck = check
}

// prepRunningLocked returns the job that the prep check names, and whether a
// job runs. The caller holds the mutex. It is false when no check is set.
//
// Lock order: the fleet calls the check with m.mu held, and the check is
// prep's Running, which reads an atomic and takes no lock. Prep calls the fleet
// (Occupied) only with its own mutex released, so no cycle of locks can form.
func (m *Manager) prepRunningLocked() (job string, busy bool) {
	if m.prepCheck == nil {
		return "", false
	}
	busy, job = m.prepCheck()
	return job, busy
}

// LogTail returns the last lines of the engine log of an instance, oldest
// first, with the engine key masked. The result is never nil.
//
// For an instance of an earlier run of the daemon that the fleet did not
// take over, LogTail gives only the lines that its failure kept. The key of
// that engine is gone, so nothing can mask a line that is read now.
func (m *Manager) LogTail(id string, lines int) ([]string, error) {
	m.mu.Lock()
	in := m.findLocked(id)
	if in == nil {
		m.mu.Unlock()
		return nil, errInstanceNotFound(id)
	}
	var kept []string
	if in.restored && in.snap.Failure != nil {
		kept = slices.Clone(in.snap.Failure.LogTail)
	}
	m.mu.Unlock()

	if lines <= 0 {
		return []string{}, nil
	}
	// A queued instance has no log: its process has not started.
	if !in.restored && in.logFile == "" {
		return []string{}, nil
	}
	if in.restored {
		if len(kept) > lines {
			kept = kept[len(kept)-lines:]
		}
		return append([]string{}, kept...), nil
	}
	got, err := readTail(in.logFile, lines)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// The engine wrote nothing yet, or the log was removed.
		return []string{}, nil
	case err != nil:
		return nil, fmt.Errorf("read the log of the instance %s: %w", id, err)
	}
	return maskLines(in.Key, got), nil
}

// Close ends the work of the Manager: no start is taken any more, and the
// watchers return. It waits for a stop that is under way, and for the
// watchers, until ctx ends. Close can be called more than once.
//
// Close leaves a ready engine running: the next daemon takes it over (see
// takeOver), so a restart of the daemon or an update of Spork does not
// unload a model. An engine that has not finished its load cannot be taken
// over, so Close stops it. With StopOnClose, Close stops every engine.
//
// A stop that begins while the Manager closes gets the grace time of its
// stop rule, cut to the time that ctx has left less closeReserve. When ctx
// ends before a stop is over, Close cuts the stop short: the watcher ends
// the process tree at once, and Close waits up to closeReserve more for
// that. So an engine that Close stops does not outlive the call, also when
// ctx has ended before the call.
func (m *Manager) Close(ctx context.Context) error {
	now := m.clock.Now()
	m.mu.Lock()
	m.closed = true
	if deadline, ok := ctx.Deadline(); ok {
		m.closeBy = deadline
	}
	if ctx.Err() != nil {
		m.closeBy = now
	}
	var stopping, kept []*instance
	dirty := false
	for _, in := range m.list {
		if !isActive(in.snap.State) {
			continue
		}
		// A ready engine outlives the daemon, and the next daemon takes it
		// over. An engine that has not finished its load cannot be taken
		// over, so it stops here.
		// An instance that waits for its key file is kept too: its record
		// stays as it was read. See awaitKey.
		keep := (in.snap.State == apitypes.InstanceReady || in.record != nil) && !m.stopOnClose
		if !keep && !in.stopAsked {
			m.markStopLocked(in, now)
			dirty = true
		}
		// A held record is not read again: the next daemon reads its tree.
		if keep && !in.stopAsked && in.record == nil {
			kept = append(kept, in)
		}
		if in.stopAsked {
			stopping = append(stopping, in)
		}
	}
	m.mu.Unlock()

	// The next daemon needs the processes of now: a child can start after ready.
	if ctx.Err() == nil {
		for _, in := range kept {
			if m.recordTree(in) {
				dirty = true
			}
		}
	}
	if dirty {
		m.commit()
	}
	var err error
	for _, in := range stopping {
		in.wake()
		if waitErr := m.waitStopped(ctx, in); waitErr != nil {
			err = waitErr
		}
	}

	m.cancel()
	idle := make(chan struct{})
	go func() {
		m.work.Wait()
		close(idle)
	}()
	select {
	case <-idle:
	case <-ctx.Done():
		if err == nil {
			err = fmt.Errorf("close the fleet: wait for the watchers: %w", ctx.Err())
		}
	}
	return err
}

// waitStopped waits until the watcher of an instance that stops has
// returned. When ctx ends first, it cancels the context of the Manager. The
// stop under way then returns, and the watcher ends the process tree at
// once under a context of its own (see stopEngine). waitStopped waits up to
// closeReserve more for that, and returns the error of ctx.
func (m *Manager) waitStopped(ctx context.Context, in *instance) error {
	select {
	case <-in.done:
		return nil
	case <-ctx.Done():
	}
	m.cancel()
	// A timer of the system, as the limit of the hard end in stopEngine.
	timer := time.NewTimer(closeReserve)
	defer timer.Stop()
	select {
	case <-in.done:
	case <-timer.C:
		m.log.Warn("the fleet closes and could not confirm that the engine has ended",
			"instance", in.id, "pid", in.identity.PID)
	}
	return fmt.Errorf("close the fleet: wait for the stop of the instance %s: %w", in.id, ctx.Err())
}

// findLocked returns the instance with the given ID, or nil. The caller
// holds the mutex.
func (m *Manager) findLocked(id string) *instance {
	for _, in := range m.list {
		if in.snap.ID == id {
			return in
		}
	}
	return nil
}

// activeLocked returns the instance that has not ended, or nil. A queued
// instance has no engine, so it is skipped: its callers ask for an engine. The
// caller holds the mutex.
func (m *Manager) activeLocked() *instance {
	for _, in := range m.list {
		if !in.queued && isActive(in.snap.State) {
			return in
		}
	}
	return nil
}

// queuedLoadLocked returns the queued instance whose load has not ended, or
// nil. A queued load is canceled by a stop, so a stop that is under way still
// counts. The caller holds the mutex.
func (m *Manager) queuedLoadLocked() *instance {
	for _, in := range m.list {
		if in.queued && isActive(in.snap.State) {
			return in
		}
	}
	return nil
}

// trimLocked drops the oldest ended instances, so that keptEnded of them
// stay. An instance whose process may still run is never dropped: its
// record is the only way to stop that process. The caller holds the mutex.
func (m *Manager) trimLocked() {
	ended := 0
	m.list = slices.DeleteFunc(m.list, func(in *instance) bool {
		if mayRun(in) {
			return false
		}
		ended++
		return ended > keptEnded
	})
}

// queueLocked puts the snapshot of the instance into the queue of events.
// now is the time of the change. durable says that the event carries a
// change of the state: the caller then calls commit, which saves the state
// file before the event leaves. The caller holds the mutex, so the events
// have the order of the changes.
func (m *Manager) queueLocked(in *instance, now time.Time, durable bool) {
	in.changed = false
	in.lastEvent = now
	m.queuedSeq++
	m.outbox = append(m.outbox, queued{snap: cloneSnapshot(in.snap), seq: m.queuedSeq, durable: durable})
}

// commit saves the state file and then publishes the queued events. A
// change of the state calls it after it has released the mutex.
func (m *Manager) commit() {
	if err := m.save(); err != nil {
		m.log.Warn("the fleet could not save its state file; a daemon that starts now may not find the engine",
			"error", err.Error())
	}
	m.flush()
}

// flush publishes the queued events, oldest first. One goroutine at a time
// publishes: a second caller returns at once, and the first one publishes
// its events too. So the events keep their order with no lock held while
// the publisher runs.
//
// A durable event waits until a save covers its change, and every event
// behind it waits too. The goroutine that queued it calls commit, and that
// save publishes it.
func (m *Manager) flush() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.flushing {
		return
	}
	m.flushing = true
	defer func() { m.flushing = false }()
	for len(m.outbox) > 0 {
		next := m.outbox[0]
		if next.durable && next.seq > m.savedSeq {
			return
		}
		m.outbox = m.outbox[1:]
		m.publish(next.snap)
	}
}

// publish sends one event with the mutex released. The caller holds the
// mutex, and holds it again when publish returns.
func (m *Manager) publish(snap apitypes.Instance) {
	m.mu.Unlock()
	defer m.mu.Lock()
	if m.events != nil {
		m.events.Publish(apitypes.TopicFleetInstance, snap)
	}
}

// mayRun reports whether the process of the instance may still run: the
// instance has not ended, or a stop could not confirm its end. The caller
// holds the mutex.
func mayRun(in *instance) bool {
	return isActive(in.snap.State) || in.stopErr != nil
}

// isActive reports whether an instance in this state has not ended.
func isActive(state apitypes.InstanceState) bool {
	switch state {
	case apitypes.InstanceQueued, apitypes.InstanceStarting, apitypes.InstanceLoading,
		apitypes.InstanceReady, apitypes.InstanceStopping:
		return true
	}
	return false
}

// cloneSnapshot returns a copy that shares no memory with snap. A reader of
// the copy and a later change of the instance cannot meet.
func cloneSnapshot(snap apitypes.Instance) apitypes.Instance {
	snap.Progress = clonePtr(snap.Progress)
	snap.ReadyAt = clonePtr(snap.ReadyAt)
	snap.StoppedAt = clonePtr(snap.StoppedAt)
	snap.LastUsedAt = clonePtr(snap.LastUsedAt)
	snap.LoadSeconds = clonePtr(snap.LoadSeconds)
	snap.Settings = maps.Clone(snap.Settings)
	snap.SettingSources = maps.Clone(snap.SettingSources)
	snap.LeftOut = slices.Clone(snap.LeftOut)
	snap.Replaces = clonePtr(snap.Replaces)
	snap.StopUnconfirmed = clonePtr(snap.StopUnconfirmed)
	if fault := snap.EngineFault; fault != nil {
		copied := *fault
		if fault.Advice != nil {
			advice := *fault.Advice
			advice.HarmlessLines = append([]int{}, advice.HarmlessLines...)
			copied.Advice = &advice
		}
		snap.EngineFault = &copied
	}
	// The memory is a fact of an engine that serves. Another state shows none.
	if snap.State != apitypes.InstanceReady {
		snap.GPUMemoryBytes, snap.RAMBytes = nil, nil
	}
	snap.GPUMemoryBytes, snap.RAMBytes = clonePtr(snap.GPUMemoryBytes), clonePtr(snap.RAMBytes)
	if snap.Failure != nil {
		failure := *snap.Failure
		failure.LogTail = append([]string{}, failure.LogTail...)
		if failure.Advice != nil {
			advice := *failure.Advice
			advice.HarmlessLines = append([]int{}, advice.HarmlessLines...)
			failure.Advice = &advice
		}
		snap.Failure = &failure
	}
	return snap
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
