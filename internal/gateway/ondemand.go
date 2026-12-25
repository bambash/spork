package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/modelname"
	"github.com/bambash/spork/internal/store"
)

// The defaults of DemandOptions.
const (
	// DefaultLoadWait is how long a request that does not stream waits for
	// a load before it gets the retry answer.
	DefaultLoadWait = 2 * time.Minute
	// DefaultDrainWait is how long a swap waits for the requests in flight
	// of the model that it stops.
	DefaultDrainWait = 30 * time.Second
	// DefaultKeepAlive is the time between two keep-alive comments of a
	// streaming request that waits for a load.
	DefaultKeepAlive = 5 * time.Second
	// DefaultPoll is the time between two questions to the fleet while a
	// load or a drain runs.
	DefaultPoll = 100 * time.Millisecond
)

const (
	// loadLimit bounds one load. The fleet ends a load that takes longer
	// than the ready timeout of its engine, so this is a guard only.
	loadLimit = time.Hour
	// retryAfterSeconds is the Retry-After header of a retry answer.
	retryAfterSeconds = "10"
	// prepRunningClass is the failure class that the fleet gives a load on demand
	// that a model conversion refuses.
	prepRunningClass = "prep_running"
	// prepRetryAfterSeconds is the Retry-After header of a load that a model
	// conversion refuses. Spork does not know when a conversion ends, and one
	// can run for an hour. A retry each minute costs one answer from memory, and
	// the client gets the model within a minute of the end.
	prepRetryAfterSeconds = "60"
	// unsupportedClass is the class of a load that the engine copy cannot run,
	// because it does not know the architecture of the model.
	unsupportedClass = "model_not_supported"
	// pinnedClass is the class of a load that the pin of the loaded model
	// refuses. No load failed, and nothing was unloaded.
	pinnedClass = "model_pinned"
	// pinnedText is the message of that refusal. It names no model: the model
	// list shows which one is loaded.
	pinnedText = "The loaded model is pinned, so Spork does not unload it to load the model in the model field. " +
		"Unpin or unload the loaded model on the Models page, then send the request again."
	// wontFitClass is the class of a load that the fit check refuses, because
	// the model has the label "will not fit". No load ran, and nothing was
	// unloaded.
	wontFitClass = "model_wont_fit"
	// wontFitText is the first part of the message of that refusal. The reason
	// of the fleet follows it.
	wontFitText = "With its launch settings, the model in the model field does not fit on the machine that runs Spork, " +
		"so Spork did not unload the loaded model."
	// knownFailureClass is the class of a load that a known failure of the
	// model on this kind of GPU memory refuses. No load ran, and nothing was
	// unloaded (D1557).
	knownFailureClass = "model_known_failure"
	// knownFailureText is the first part of the message of that refusal. The
	// reason of the fleet and knownFailureStep follow it.
	knownFailureText = "Spork knows a failure of the model in the model field on this kind of GPU memory, " +
		"so it did not unload the loaded model."
	knownFailureStep = " To use the model anyway, load it on the Models page of the Spork workbench, " +
		"then send the request again."
	// unconfirmedClass is the class of a load that is refused while the end of
	// an earlier engine is not confirmed. No load ran.
	unconfirmedClass = "stop_unconfirmed"
	// unconfirmedText is the message of that refusal. It names no model.
	unconfirmedText = "Spork could not confirm that the engine of an earlier model has ended, so it loads no model now. " +
		"On the machine that runs Spork, spork ps shows the model whose unload is not confirmed. " +
		"Unload that model with spork unload MODEL, then send the request again."
	// prepRunningText is the message of a load that a model conversion refuses.
	// It names no path, no log and no prompt.
	prepRunningText = "A model conversion is running, and Spork loads no model while it runs. Send the request again after the conversion ends. The Spork workbench shows the conversion."
	// The values of the field state in the model list.
	stateLoaded    = "loaded"
	stateNotLoaded = "not_loaded"
	// keepAliveComment is a comment line of the event stream format. Every
	// client skips it, and it keeps the connection busy.
	keepAliveComment = ": spork is loading the model\n\n"
)

// Model is one model that the fleet can serve.
type Model struct {
	// ID is the ID of the model in the library.
	ID string
	// Name is the served name of the model. Two models can share it.
	Name string
	// Alias is the short name that the owner set for the model, or empty.
	// It is one more name that a request can send, and it is the ID that the
	// model list shows when it is unique.
	Alias string
	// Engine is the ID of the engine that serves the model.
	Engine string
	// Format is the format of the model files.
	Format string
	// ContextLength is the context length in tokens that a request gets:
	// the context of the instance when the model is loaded or loading, else
	// the one that a start with no settings gives. It is 0 when it is not
	// known.
	ContextLength int
	// MaxOutputTokens is the longest reply in tokens that the model list
	// states, or 0 when it states none.
	MaxOutputTokens int
	// Vision says that the model takes images.
	Vision bool
	// Reasoning says whether the model reasons, or nil when it is not known.
	Reasoning *bool
	// ReasoningLevels are the reasoning levels of the model, such as "low".
	// The model list states them only when Reasoning is true.
	ReasoningLevels []string
	// Draft says that the model is a draft for speculative decoding. It runs
	// only beside another model, so the gateway never loads it, and it leaves
	// it out of the model list unless an instance of it is loaded.
	Draft bool
	// Unsupported says that the engine copy does not know the architecture
	// of the model, so a load of it fails. The gateway leaves it out of the
	// model list unless an instance of it is loaded.
	Unsupported bool
	// Recipes are the names of the recipes of the model. The model list
	// states them for a model that it shows.
	Recipes []string
	// KnownFailures are the codes of the failures that the catalog records for
	// the model on the kind of GPU memory of this machine, such as
	// "long_prompt". The model list states them.
	KnownFailures []string
}

// Fleet is what load on demand asks of the fleet. The daemon adapts the
// fleet to it, so the gateway does not import the fleet.
type Fleet interface {
	Targets
	// Models returns every model that the fleet can serve.
	Models(ctx context.Context) ([]Model, error)
	// Swap makes the model and recipe of want the ones that run, and returns
	// the ID of its instance. It does not wait for the load. When an instance
	// that want asks for has not ended, Swap starts nothing and returns it.
	// When an instance that want does not ask for has not ended, Swap stops
	// it and waits for its end first, but only when its ID is replace. For
	// any other instance it fails.
	Swap(ctx context.Context, want Want, replace string) (string, error)
	// Loading returns the ID of an instance that want asks for that is
	// queued, starting or loading, or an empty text when there is none: a
	// load that somebody started, such as in the workbench. It starts and
	// stops nothing.
	Loading(want Want) string
	// HasRecipe reports whether the model has a recipe with the name. The
	// error is a *store.NotReadError while the settings are unknown.
	HasRecipe(modelID, recipe string) (bool, error)
	// Ready reports whether the instance is ready. It returns an error when
	// the instance has ended or is not known: its load failed. The error
	// is a *LoadFailure when the fleet can name the failure.
	Ready(id string) (bool, error)
	// CheckLoad returns a *LoadFailure with Marked set when the fleet does
	// not try a load on demand of the model and recipe now: the same load
	// failed a short time before, and nothing has changed since. It returns
	// nil when the load is tried, and another error when the fleet cannot
	// tell. It starts and stops nothing.
	CheckLoad(ctx context.Context, want Want) error
	// PrepareLoad checks that a load of the model may unload the model that
	// runs, finds the engine copy that the load takes, and checks that the copy
	// can load the model, that the model can fit, and that the model has no
	// known failure on this kind of GPU memory. It can take seconds, and it
	// starts and stops no engine. It returns a *LoadFailure when the copy cannot
	// load the model, when the model will not fit, or when it has a known
	// failure here, another error when the load cannot start or a pin refuses
	// it, and nil when the fleet cannot tell. Swap checks again.
	PrepareLoad(ctx context.Context, want Want) error
	// AliasOwners returns the IDs of every model whose facts hold the short name
	// name. The facts of a removed model can be among them, so the gateway
	// checks which are listed. It must be cheap: the gateway asks it for each
	// request that names a model. The error is a *store.NotReadError while the
	// aliases are unknown.
	AliasOwners(name string) ([]string, error)
}

// ErrRecipeNotFound is the error of a load whose recipe was deleted after the
// request named it. The daemon wraps the error of the fleet with it.
var ErrRecipeNotFound = errors.New("the model has no such recipe")

// DemandOptions is what NewDemand needs.
type DemandOptions struct {
	// Fleet is the fleet. It is required.
	Fleet Fleet
	// Enabled turns load on demand on. Off, the Demand counts the requests in
	// flight and starts no load, and the gateway answers as it does without
	// one, except that a request that names a draft is told so.
	Enabled bool
	// OnDemandEngines are the IDs of the engines whose models load on demand,
	// such as "basalt". A request for a model of another engine that is not
	// loaded gets 409 with the code model_not_on_demand, and nothing starts
	// or stops. Empty means that no model loads on demand.
	// SetOnDemandEngines changes the list while the gateway runs.
	OnDemandEngines []string
	// EngineNames maps an engine ID to the name that people read, such as
	// "Basalt", for the answer to a request for a model of another engine.
	// An engine without a name shows its ID.
	EngineNames map[string]string
	// Changed, when not nil, is called after each change of the count of
	// requests in flight of an instance, with no lock of the Demand held. The
	// daemon passes the fleet, which publishes the count.
	Changed func(instanceID string)
	// Clock is the time source. Nil means the system clock.
	Clock Clock
	// Logger takes the messages of the loads. Nil means slog.Default.
	Logger *slog.Logger
	// LoadWait, DrainWait, KeepAlive and Poll are the times of the same
	// names in the constants. 0 means the default.
	LoadWait, DrainWait, KeepAlive, Poll time.Duration
}

// Demand loads a model when a request names a servable model that is not
// loaded, and counts the gateway requests in flight of each instance.
//
// The daemon builds one Demand and passes it to every gateway that it
// builds as Options.Targets, also to the gateway of a new bind, so the
// count and the load under way are shared.
//
// BeginStop and CutAll stop the gateway: the first refuses new requests and
// starts no load, the second ends the requests in flight.
type Demand struct {
	fleet   Fleet
	enabled bool
	// engineNames maps an engine ID to the name that people read. It does
	// not change after NewDemand.
	engineNames                          map[string]string
	clock                                Clock
	log                                  *slog.Logger
	loadWait, drainWait, keepAlive, poll time.Duration
	// changed is DemandOptions.Changed, or a function that does nothing.
	changed func(instanceID string)
	// stopping closes when BeginStop runs. A wait for a load ends then.
	stopping chan struct{}
	// cutCtx ends when CutAll runs. Each request in flight watches it.
	cutCtx context.Context
	cutAll context.CancelFunc

	// mu guards the fields below and the waiters of a load.
	mu sync.Mutex
	// inFlight counts the requests that an instance answers, by instance ID.
	inFlight map[string]int
	// retiring holds the instances that a swap is about to stop. No new
	// request reaches them.
	retiring map[string]bool
	// held counts the holds of each instance. No new request reaches a held
	// instance, and no swap starts while one exists. A swap of the gateway
	// uses retiring, and the two do not share their state, so the end of one
	// never ends the other. Demand.mu guards it.
	held map[string]int
	// current is the load under way, or nil.
	current *load
	// onDemandEngines are the IDs of the engines whose models load on
	// demand.
	onDemandEngines []string
	// stopped is true once BeginStop has run. No request is counted and no
	// load starts after that.
	stopped bool
}

// load is one load under way.
type load struct {
	want Want
	// done closes when the load is over. err is set before.
	done chan struct{}
	err  error
	// waiters counts the requests that wait for the load. Demand.mu guards
	// it.
	waiters int
}

var (
	// errInFlight is the end of a swap whose old model still answers a
	// request after DrainWait.
	errInFlight = errors.New("the loaded model still answers a request")
	// errLoadTooLong is the end of a load that ran past loadLimit.
	errLoadTooLong = errors.New("the load did not end within the limit")
	// ErrFleetBusy is the error of Fleet.Swap while another load has the place.
	ErrFleetBusy = errors.New("another load has the place")
	// errSwapping is the end of a swap that a replacement of the loaded model
	// holds back.
	errSwapping = errors.New("the loaded model is about to be replaced")
)

// endedInstance is the error of a load whose instance ended before it was
// ready. It names the instance, so the record of the request can name it.
type endedInstance struct {
	id  string
	err error
}

func (e *endedInstance) Error() string { return e.err.Error() }
func (e *endedInstance) Unwrap() error { return e.err }

// LoadFailure is the error of a load on demand whose failure the fleet can
// name: the engine failed before the model was ready, the fleet did not
// try the load because the same load failed a short time before, the pin of
// the loaded model refused the load, the model will not fit, or the model has
// a known failure on this kind of GPU memory. The daemon
// builds it from the error of the fleet. Every field is safe to show to a
// client: none holds a path, a host name or a line of the engine log.
type LoadFailure struct {
	// Class is why the engine ended, such as "refused_setting". A refusal for
	// a pin has the class model_pinned, one for the fit has the class
	// model_wont_fit, and one for a known failure has the class
	// model_known_failure (D1557).
	Class string
	// Code is the failure code of the fleet, such as "engine_exited".
	Code string
	// Reason is one sentence for people.
	Reason string
	// At is when the load failed. It is zero when it is not known.
	At time.Time
	// Marked says that nothing was loaded or unloaded, and that the same
	// request gets the same answer until something changes. The answer then
	// has no Retry-After, unless RetryAfter is set.
	Marked bool
	// RetryAfter is the time until the fleet tries the load again, or 0 when
	// the answer names no time. The fleet sets it on a marked load that ran
	// out of memory.
	RetryAfter time.Duration
}

// Error says what failed, for the log.
func (f *LoadFailure) Error() string {
	return "the load of the model failed with the code " + f.Code + " and the class " + f.Class
}

// The answers of load on demand.
var (
	swapping = problem{http.StatusServiceUnavailable, codeModelBusy,
		"Spork is about to swap the loaded model for another one. Send the request again in a moment."}
	busyModel = problem{http.StatusServiceUnavailable, codeModelBusy,
		"The loaded model still answers another request, so Spork cannot swap it for the model in the model field yet. Send the request again in a moment."}
	stillLoading = problem{http.StatusServiceUnavailable, codeModelLoading,
		"Spork is loading the model in the model field. Send the request again in a moment, or ask for a stream to wait for the load."}
	loadFailed = problem{http.StatusServiceUnavailable, codeLoadFailed,
		"Spork could not load the model in the model field. The Spork workbench shows why."}
	// unreadLoad is the answer of a load that a file which cannot be read
	// refused. Nothing was stopped and nothing was loaded.
	unreadLoad = problem{http.StatusServiceUnavailable, codeStateUnreadable,
		"Spork cannot read a file that a load of the model in the model field needs. It stopped nothing and loaded nothing. " +
			"Wait a minute and send the request again. The Spork workbench shows the log."}
)

// NewDemand builds a Demand.
func NewDemand(opts DemandOptions) (*Demand, error) {
	if opts.Fleet == nil {
		return nil, errors.New("build load on demand: Fleet is required")
	}
	d := &Demand{
		fleet:           opts.Fleet,
		enabled:         opts.Enabled,
		onDemandEngines: slices.Clone(opts.OnDemandEngines),
		engineNames:     maps.Clone(opts.EngineNames),
		clock:           opts.Clock,
		log:             opts.Logger,
		loadWait:        opts.LoadWait,
		drainWait:       opts.DrainWait,
		keepAlive:       opts.KeepAlive,
		poll:            opts.Poll,
		inFlight:        map[string]int{},
		retiring:        map[string]bool{},
		held:            map[string]int{},
		changed:         opts.Changed,
		stopping:        make(chan struct{}),
	}
	d.cutCtx, d.cutAll = context.WithCancel(context.Background())
	if d.changed == nil {
		d.changed = func(string) {}
	}
	if d.clock == nil {
		d.clock = systemClock{}
	}
	if d.log == nil {
		d.log = slog.Default()
	}
	if d.loadWait <= 0 {
		d.loadWait = DefaultLoadWait
	}
	if d.drainWait <= 0 {
		d.drainWait = DefaultDrainWait
	}
	if d.keepAlive <= 0 {
		d.keepAlive = DefaultKeepAlive
	}
	if d.poll <= 0 {
		d.poll = DefaultPoll
	}
	return d, nil
}

// Targets returns the ready instances of the fleet.
func (d *Demand) Targets() []Target { return d.fleet.Targets() }

// InFlight returns the number of gateway requests that the instance answers
// now.
func (d *Demand) InFlight(instanceID string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.inFlight[instanceID]
}

// acquire counts a request for the instance. It returns false when a swap
// is about to stop the instance, or when the gateway stops.
func (d *Demand) acquire(instanceID string) bool {
	d.mu.Lock()
	if d.retiring[instanceID] || d.held[instanceID] > 0 || d.stopped {
		d.mu.Unlock()
		return false
	}
	d.inFlight[instanceID]++
	d.mu.Unlock()
	d.changed(instanceID)
	return true
}

// release ends the count of a request that acquire counted.
func (d *Demand) release(instanceID string) {
	d.mu.Lock()
	if d.inFlight[instanceID]--; d.inFlight[instanceID] <= 0 {
		delete(d.inFlight, instanceID)
	}
	d.mu.Unlock()
	d.changed(instanceID)
}

// refusal returns the failure of the last load on demand of the model when
// the fleet does not try the load now, or nil.
func (d *Demand) refusal(ctx context.Context, want Want) *LoadFailure {
	var failed *LoadFailure
	if errors.As(d.fleet.CheckLoad(ctx, want), &failed) {
		return failed
	}
	return nil
}

// isNotRead reports whether err says that a file of the home folder exists and
// was not read, so the fleet refused the load.
func isNotRead(err error) bool {
	var unread *store.NotReadError
	return errors.As(err, &unread)
}

// draftRefusal is the answer to a request that names a draft. It is refused
// before any load, swap or drain, because the engine cannot serve a draft alone.
var draftRefusal = problem{http.StatusNotFound, codeModelNotFound,
	"The model in the model field is a draft model for speculative decoding. It runs only beside another model, so Spork does not load it alone. GET /v1/models lists the models."}

// SetOnDemandEngines changes the engines whose models load on demand. A load
// under way goes on. The next request and the next model list follow the new
// list.
func (d *Demand) SetOnDemandEngines(ids []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.onDemandEngines = slices.Clone(ids)
}

// onDemand reports whether the gateway loads the model on demand: load on
// demand is on, and the engine of the model is in the list. The request path
// and the model list both ask it, so the two cannot disagree.
func (d *Demand) onDemand(m Model) bool {
	if !d.enabled {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Contains(d.onDemandEngines, m.Engine)
}

// notOnDemand is the answer to a request for a model that is known and not
// loaded, of an engine whose models do not load on demand. It names the
// engines whose models do. A retry does not change it, so it has no
// Retry-After.
func (d *Demand) notOnDemand() problem {
	d.mu.Lock()
	names := make([]string, 0, len(d.onDemandEngines))
	for _, id := range d.onDemandEngines {
		name := d.engineNames[id]
		if name == "" {
			name = id
		}
		names = append(names, name)
	}
	d.mu.Unlock()
	first := "Spork loads no model on demand."
	if len(names) > 0 {
		first = "Spork does not load the model in the model field on demand: it loads only models of " +
			joinNames(names) + " that way."
	}
	return problem{http.StatusConflict, codeModelNotOnDemand,
		first + " Load the model in the Spork workbench, then send the request again."}
}

// joinNames joins names as a sentence does: "A", "A and B", "A, B and C".
func joinNames(names []string) string {
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// list returns the entries of GET /v1/models: each loaded model, and each
// servable model that is not loaded and loads on demand (see onDemand). A
// draft is listed only while an instance of it is loaded. A loaded model that
// the model list does not hold is in it too.
func (d *Demand) list(ctx context.Context, targets []Target, created int64) []map[string]any {
	models, err := d.fleet.Models(ctx)
	if err != nil {
		d.log.Warn("the gateway could not list the models", "error", err.Error())
		models = nil
	}
	// loaded maps the ID of each loaded model to the recipe it was loaded with.
	loaded := map[string]string{}
	for _, t := range targets {
		loaded[t.ModelID] = t.Recipe
	}
	// The ID of a model is the name that a request sends for it (see
	// modelname.Public). It does not change when the model loads or stops.
	ids := map[string]string{}
	for i, name := range modelname.Public(nameEntries(models)) {
		ids[models[i].ID] = name
	}
	known := map[string]bool{}
	data := []map[string]any{}
	for _, m := range models {
		known[m.ID] = true
		recipe, isLoaded := loaded[m.ID]
		if m.Draft && !isLoaded {
			continue
		}
		if m.Unsupported && !isLoaded {
			continue
		}
		if !isLoaded && !d.onDemand(m) {
			continue
		}
		state := stateNotLoaded
		if isLoaded {
			state = stateLoaded
		}
		entry := listEntry(m, ids[m.ID], state, created)
		if isLoaded && recipe != "" {
			entry["recipe"] = recipe
		}
		data = append(data, entry)
	}
	var others []Target
	for _, t := range targets {
		if !known[t.ModelID] {
			others = append(others, t)
		}
	}
	for _, entry := range loadedEntries(others, created) {
		entry["state"] = stateLoaded
		data = append(data, entry)
	}
	return data
}

// await waits until the model is loaded, or until ctx ends. A load of
// another model that runs first is waited for, and then this model loads.
// The load goes on when ctx ends: other requests may wait for it.
func (d *Demand) await(ctx context.Context, want Want) error {
	for {
		l := d.begin(want)
		select {
		case <-l.done:
		case <-ctx.Done():
			d.leave(l)
			return ctx.Err()
		}
		d.leave(l)
		// The end of this load is the answer when it is the same load, or when it
		// left the model ready for a request that takes it as it is loaded. The
		// failure of a recipe is no answer for a request without one.
		if l.want == want || (l.err == nil && want.metBy(l.want.ModelID, l.want.Recipe)) {
			return l.err
		}
	}
}

// maxFollowedInstances bounds how many instances one wait for a load follows.
const maxFollowedInstances = 3

// awaitReady waits until the instance is ready, or until ctx ends. It starts
// and stops nothing: the load is one that somebody else started, such as in
// the workbench, for a model that does not load on demand. When the instance
// fails and the model loads again at once, the wait follows the new instance,
// up to maxFollowedInstances instances. A load that runs past loadLimit ends
// the wait with errLoadTooLong, as a load on demand does.
func (d *Demand) awaitReady(ctx context.Context, want Want, instanceID string) error {
	start := d.clock.Now()
	instances := 1
	for {
		ready, err := d.fleet.Ready(instanceID)
		switch {
		case err != nil:
			next := d.fleet.Loading(want)
			if next == "" || next == instanceID || instances >= maxFollowedInstances {
				return fmt.Errorf("wait for the load: %w", &endedInstance{instanceID, err})
			}
			instanceID = next
			instances++
		case ready:
			return nil
		}
		if d.clock.Now().Sub(start) > loadLimit {
			return errLoadTooLong
		}
		if err := d.clock.Sleep(ctx, d.poll); err != nil {
			return err
		}
	}
}

// begin returns the load under way, or starts a load of the model when
// none runs. The caller waits for the load and calls leave after.
func (d *Demand) begin(want Want) *load {
	d.mu.Lock()
	defer d.mu.Unlock()
	l := d.current
	if l == nil {
		l = &load{want: want, done: make(chan struct{})}
		if d.stopped {
			// A gateway that stops starts no load.
			l.err = errStopping
			close(l.done)
		} else {
			d.current = l
			go d.run(l)
		}
	}
	l.waiters++
	return l
}

// leave ends the wait of one request for a load.
func (d *Demand) leave(l *load) {
	d.mu.Lock()
	defer d.mu.Unlock()
	l.waiters--
}

// run does one load and ends it. No request owns it, so a client that goes
// away cancels nothing.
func (d *Demand) run(l *load) {
	// The log names the model, and the recipe when the request names one. It
	// never holds a setting, a prompt or a reply.
	attrs := []any{"model", l.want.ModelID}
	if l.want.Recipe != "" {
		attrs = append(attrs, "recipe", l.want.Recipe)
	}
	d.log.Info("the gateway loads a model on demand", attrs...)
	err := d.swap(l.want)
	if err != nil {
		var failed *LoadFailure
		switch {
		case errors.As(err, &failed) && failed.Class == pinnedClass:
			// No load ran and nothing was unloaded, so this is no failure.
			d.log.Info("a load on demand was refused: the loaded model is pinned", append(attrs, "error", err.Error())...)
		case errors.As(err, &failed) && failed.Class == wontFitClass:
			// No load ran and nothing was unloaded, so this is no failure.
			d.log.Info("a load on demand was refused: the model does not fit", append(attrs, "reason", failed.Reason)...)
		case errors.As(err, &failed) && failed.Class == knownFailureClass:
			// No load ran and nothing was unloaded, so this is no failure.
			d.log.Info("a load on demand was refused: the model has a known failure on this kind of GPU memory", append(attrs, "reason", failed.Reason)...)
		case errors.As(err, &failed) && failed.Class == unconfirmedClass:
			// No load ran. The same answer comes until an unload works.
			d.log.Info("a load on demand was refused: the end of an earlier engine is not confirmed", append(attrs, "error", err.Error())...)
		default:
			d.log.Warn("a load on demand failed", append(attrs, "error", err.Error())...)
		}
	}
	d.mu.Lock()
	l.err = err
	d.current = nil
	d.mu.Unlock()
	close(l.done)
}

// swap asks the fleet whether it tries the load and whether the engine copy
// can load the model, waits until the requests in flight of the model that
// runs have ended, has the fleet swap the models, and waits until the new
// instance is ready.
func (d *Demand) swap(want Want) error {
	ctx := context.Background()
	if d.isStopping() {
		return errStopping
	}
	// A load of the model that is queued or loading has the place: the
	// request waits for it. Nothing is drained for it.
	if id := d.fleet.Loading(want); id != "" {
		return d.awaitReady(ctx, want, id)
	}
	// A replacement holds the loaded model. No other swap starts meanwhile.
	if d.anyHeld() {
		return errSwapping
	}
	// A load that the fleet does not try must not drain the model that runs.
	if err := d.fleet.CheckLoad(ctx, want); err != nil {
		return err
	}
	// Only a load beside a ready model drains. The pin, the engine copy, the
	// architecture, the fit and the known failures are checked before the
	// drain, so a load that they refuse drains nothing.
	replace := d.otherReady(want)
	if replace != "" {
		if err := d.fleet.PrepareLoad(ctx, want); err != nil {
			return fmt.Errorf("prepare the load: %w", err)
		}
		// The search for a copy can take seconds, so the place is read again.
		if d.isStopping() {
			return errStopping
		}
		if id := d.fleet.Loading(want); id != "" {
			return d.awaitReady(ctx, want, id)
		}
		if d.anyHeld() {
			return errSwapping
		}
		// The running model can be gone, or be replaced by another one, during
		// the search. A new instance was not checked, so the swap does not drain
		// it: the client tries again.
		again := d.otherReady(want)
		if again != "" && again != replace {
			return errSwapping
		}
		replace = again
	}
	if replace != "" {
		defer d.unretire(replace)
		if err := d.drain(ctx, replace); err != nil {
			return err
		}
	}
	// The stop of the gateway can begin while the swap drains. The swap then
	// starts no load.
	if d.isStopping() {
		return errStopping
	}
	id, err := d.fleet.Swap(ctx, want, replace)
	if err != nil {
		return fmt.Errorf("swap the models: %w", err)
	}
	start := d.clock.Now()
	for {
		ready, err := d.fleet.Ready(id)
		switch {
		case err != nil:
			return fmt.Errorf("load the model: %w", &endedInstance{id, err})
		case ready:
			return nil
		case d.clock.Now().Sub(start) > loadLimit:
			return errLoadTooLong
		}
		if err := d.clock.Sleep(ctx, d.poll); err != nil {
			return err
		}
	}
}

// otherReady returns the ID of a ready instance that does not meet want: of
// another model, or of the same model with another recipe. It returns an
// empty text when there is none.
func (d *Demand) otherReady(want Want) string {
	for _, t := range d.fleet.Targets() {
		if !want.metBy(t.ModelID, t.Recipe) {
			return t.InstanceID
		}
	}
	return ""
}

// drain marks the instance as retiring and waits until it answers no
// request, up to DrainWait.
func (d *Demand) drain(ctx context.Context, instanceID string) error {
	d.mu.Lock()
	d.retiring[instanceID] = true
	d.mu.Unlock()
	start := d.clock.Now()
	for {
		if d.InFlight(instanceID) == 0 {
			return nil
		}
		if d.clock.Now().Sub(start) >= d.drainWait {
			return errInFlight
		}
		if err := d.clock.Sleep(ctx, d.poll); err != nil {
			return err
		}
	}
}

// unretire lets requests reach the instance again.
func (d *Demand) unretire(instanceID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.retiring, instanceID)
}

// Hold keeps new requests away from the instance until release is called. The
// requests in flight go on. A load that replaces the instance calls it, so the
// replaced model takes no new request while it waits for its replies. The
// result is safe to call more than once: only the first call ends the hold.
func (d *Demand) Hold(instanceID string) (release func()) {
	d.mu.Lock()
	d.held[instanceID]++
	d.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.held[instanceID]--; d.held[instanceID] <= 0 {
				delete(d.held, instanceID)
			}
		})
	}
}

// isHeld reports whether the instance has a hold.
func (d *Demand) isHeld(instanceID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.held[instanceID] > 0
}

// anyHeld reports whether any instance has a hold. While one does, no swap
// starts: the replacement that holds the instance has the place.
func (d *Demand) anyHeld() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.held) > 0
}

// serveLoad waits for a load with wait, then forwards the request. A
// streaming request gets the status 200 and a keep-alive comment at once,
// and one more every KeepAlive until the model is ready. Any other request
// waits up to LoadWait, then gets the retry answer. wait returns when the
// model is ready, when its load failed, or when its context ends.
func (g *Gateway) serveLoad(w http.ResponseWriter, r *http.Request, c *call, route string, body *heldBody, want Want, stream bool, wait func(ctx context.Context) error) {
	d := g.demand
	g.loadBegins(w)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// A server timeout must not end the wait.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	result := make(chan error, 1)
	go func() { result <- wait(ctx) }()

	var limit, tick <-chan struct{}
	if stream {
		startStream(w)
		if !keepAlive(w) {
			return
		}
		tick = afterOn(ctx, d.clock, d.keepAlive)
	} else {
		limit = afterOn(ctx, d.clock, d.loadWait)
	}
	for {
		select {
		case err := <-result:
			if r.Context().Err() != nil {
				return
			}
			if err != nil {
				var ended *endedInstance
				if errors.As(err, &ended) {
					c.instance = ended.id
				}
				var failed *LoadFailure
				switch {
				case errors.As(err, &failed):
					endFailedLoad(w, r, c, stream, failed)
				case errors.Is(err, errInFlight):
					endLoad(w, r, c, stream, busyModel)
				case errors.Is(err, errSwapping), errors.Is(err, ErrFleetBusy):
					// Another load has the place, so the model is busy: no load
					// failed.
					endLoad(w, r, c, stream, swapping)
				case errors.Is(err, errStopping):
					g.logCut(c, route)
					endLoad(w, r, c, stream, gatewayStopping)
				case errors.Is(err, ErrRecipeNotFound):
					// The recipe was deleted after the request named it.
					endLoad(w, r, c, stream, recipeNotFound)
				case isNotRead(err):
					endLoad(w, r, c, stream, unreadLoad)
				default:
					endLoad(w, r, c, stream, loadFailed)
				}
				return
			}
			g.forwardLoaded(w, r, c, route, body, want, stream)
			return
		case <-limit:
			if r.Context().Err() != nil {
				return
			}
			refuse(w, r, c, stillLoading)
			return
		case <-tick:
			if !keepAlive(w) {
				return
			}
			tick = afterOn(ctx, d.clock, d.keepAlive)
		case <-d.stopping:
			if r.Context().Err() != nil {
				return
			}
			g.logCut(c, route)
			endLoad(w, r, c, stream, gatewayStopping)
			return
		case <-r.Context().Done():
			// The load goes on for the requests that still wait for it.
			return
		}
	}
}

// forwardLoaded sends the request to the instance that the load made
// ready.
func (g *Gateway) forwardLoaded(w http.ResponseWriter, r *http.Request, c *call, route string, body *heldBody, want Want, stream bool) {
	g.loadEnds(w)
	t, ok := g.ready(want)
	if !ok || !g.demand.acquire(t.InstanceID) {
		if g.demand.isStopping() {
			g.logCut(c, route)
			endLoad(w, r, c, stream, gatewayStopping)
			return
		}
		// Another swap took the model away before this request reached it.
		endLoad(w, r, c, stream, swapping)
		return
	}
	defer g.demand.release(t.InstanceID)
	c.instance = t.InstanceID
	if stream {
		w = startedWriter{w}
	}
	g.forward(w, r, c, route, body, t)
}

// endLoad answers a request with a problem in place of a reply. A stream whose
// head is sent gets it as its last event.
func endLoad(w http.ResponseWriter, r *http.Request, c *call, stream bool, p problem) {
	c.failed = p.status
	if !stream {
		refuse(w, r, c, p)
		return
	}
	c.code = p.code
	writeStreamProblem(w, r, p)
}

// endFailedLoad answers a request whose load on demand failed, or that the
// fleet did not try, with the failure that the fleet names.
func endFailedLoad(w http.ResponseWriter, r *http.Request, c *call, stream bool, f *LoadFailure) {
	p := failedLoadProblem(f)
	c.failed = p.status
	c.code = p.code
	if !stream {
		writeProblemWith(w, r, p, f)
		return
	}
	writeStreamProblemWith(w, r, p, f)
}

// failedLoadProblem returns the answer for a failed load: the status and the
// code of every failed load, and a message with the class and the reason
// that the fleet gives. A marked failure says when the load failed, and that
// a load from the workbench tries again.
func failedLoadProblem(f *LoadFailure) problem {
	class := f.Class
	if class == "" {
		class = "unknown"
	}
	reason := strings.TrimSpace(f.Reason)
	if reason != "" {
		reason = " " + reason
	}
	if f.Class == prepRunningClass {
		return problem{http.StatusServiceUnavailable, codeLoadFailed, prepRunningText}
	}
	if f.Class == pinnedClass {
		return problem{http.StatusServiceUnavailable, codeLoadFailed, pinnedText}
	}
	if f.Class == wontFitClass {
		return problem{http.StatusServiceUnavailable, codeLoadFailed, wontFitText + reason}
	}
	if f.Class == knownFailureClass {
		return problem{http.StatusServiceUnavailable, codeLoadFailed, knownFailureText + reason + knownFailureStep}
	}
	if f.Class == unconfirmedClass {
		return problem{http.StatusServiceUnavailable, codeLoadFailed, unconfirmedText}
	}
	if f.Class == unsupportedClass {
		return problem{http.StatusServiceUnavailable, codeLoadFailed,
			"Spork cannot load the model in the model field." + reason +
				" Update the engine in the Spork workbench, or send the name of another model."}
	}
	if f.Marked {
		when := "a short time ago"
		if !f.At.IsZero() {
			when = "at " + f.At.UTC().Format(time.RFC3339)
		}
		if f.RetryAfter > 0 {
			return problem{http.StatusServiceUnavailable, codeLoadFailed,
				"The last load of the model in the model field failed " + when + ", with the failure class " + class + "." + reason +
					" The next try on demand is possible in " + retrySeconds(f.RetryAfter) + " s. " +
					"Close programs that use much memory on the machine that runs Spork, then send the request again after that time. " +
					"Load the model in the Spork workbench to try at once."}
		}
		return problem{http.StatusServiceUnavailable, codeLoadFailed,
			"The last load of the model in the model field failed " + when + ", with the failure class " + class + "." + reason +
				" Spork does not load it on demand again until the model files, the engine or the launch settings change. " +
				"Load the model in the Spork workbench to try again."}
	}
	return problem{http.StatusServiceUnavailable, codeLoadFailed,
		"Spork could not load the model in the model field: the failure class is " + class + "." + reason +
			" The Spork workbench shows the log."}
}

// startStream sends the head of a stream before the engine answers.
func startStream(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
}

// keepAlive writes one keep-alive comment and flushes it. It returns false
// when the client is gone.
func keepAlive(w http.ResponseWriter) bool {
	if _, err := io.WriteString(w, keepAliveComment); err != nil {
		return false
	}
	if err := http.NewResponseController(w).Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return false
	}
	return true
}

// afterOn returns a channel that closes when d has passed on the clock. It
// closes also when ctx ends, so the caller cancels ctx when it stops
// waiting, and the goroutine ends.
func afterOn(ctx context.Context, c Clock, d time.Duration) <-chan struct{} {
	ch := make(chan struct{})
	go func() {
		_ = c.Sleep(ctx, d)
		close(ch)
	}()
	return ch
}

// startedWriter is the writer of a stream whose head is sent. It drops the
// status of the engine, which comes too late.
type startedWriter struct{ http.ResponseWriter }

// WriteHeader drops the status: the head is sent already.
func (s startedWriter) WriteHeader(int) {}

// Unwrap gives the real writer to http.ResponseController, which flushes
// the stream.
func (s startedWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }
