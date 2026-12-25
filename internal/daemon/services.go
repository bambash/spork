package daemon

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/bench"
	"github.com/bambash/spork/internal/catalog"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/doctor"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/gateway"
	hubclient "github.com/bambash/spork/internal/hub"
	"github.com/bambash/spork/internal/integrations"
	"github.com/bambash/spork/internal/machine"
	"github.com/bambash/spork/internal/notify"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/telemetry"
	"github.com/bambash/spork/internal/tlscert"
	"github.com/bambash/spork/internal/usage"
	"github.com/bambash/spork/internal/version"
	"github.com/bambash/spork/internal/webui"
	"github.com/bambash/spork/internal/winsys"
)

// wiring is what the blocks of buildServices read and write.
type wiring struct {
	// The blocks read these. They are set before buildServices runs.
	layout config.Layout
	// cfg holds the settings with the port overrides of the command line.
	// A port of 0 means that the system chooses it, as in tests.
	cfg  config.Config
	demo bool
	// stopEngines is Options.StopEngines, or true for a demo daemon.
	stopEngines bool
	// noRestore makes the fleet start empty, with no saved state. A demo
	// daemon sets it.
	noRestore bool
	version   version.Info
	log       *slog.Logger
	clock     clock
	// checkUpdates says that the daily check of the engine releases may run.
	// The real system has it; a test system does not.
	checkUpdates bool
	// controlPort is the port that the control listener is bound to.
	controlPort int
	// controlBind is where the control listener is bound.
	controlBind controlBind
	// certs is the certificate of the workbench on the network, or nil in
	// loopback mode and when the certificate could not be made or read.
	certs *tlscert.Manager
	// httpsFailed says that the network was asked for and its certificate
	// could not be made or read, so the workbench refuses other devices.
	httpsFailed bool
	// endSessions says that the daemon before this one did not stop
	// cleanly, so the control API ends every workbench session.
	endSessions bool
	// pid is the process ID of this daemon, as the run file names it. The
	// stop record names it.
	pid int
	// daemon takes the stop request of the API.
	daemon *stopper
	// procs starts, finds and stops processes, such as engines. Its log is
	// the daemon log.
	procs *proc.Manager
	// vitals, when not nil, holds the readers of the vitals sampler in the
	// place of the readers of the machine.
	vitals *telemetry.Readers
	// readMachine, when not nil, reads the machine profile in the place of
	// the reader of the machine.
	readMachine func(ctx context.Context) (machine.Profile, error)

	// The blocks set these.
	hub      *events.Hub
	services api.Services
	// fitCoef is the table of the fit model, or nil when it did not load.
	// buildFleet sets it.
	fitCoef *fit.Coefficients
	// keptMachine records the machine profile that any caller reads. buildFleet
	// sets it.
	keptMachine *machineRecord
	// catalog is the embedded catalog, or nil when it does not parse. buildFleet
	// sets it with catalogErr, the error of the parse.
	catalog    *catalog.Catalog
	catalogErr error
	// library is the model library of the model folders. buildFleet sets
	// it. It is nil in demo mode, which has pretend models.
	library *modelLibrary
	// engines lists the engines and their copies. buildFleet sets it.
	engines *engineList
	// installs finds the copies of the engines on the machine. buildFleet
	// sets it. It is nil in demo mode, which has the built-in copy of the
	// fake engine.
	installs *foundInstalls
	// gatewayAddr is the bound address of the gateway as host:port. The run
	// file and the meta route report it. It is empty while the daemon has
	// no gateway.
	gatewayAddr string
	// gwHost is the gateway host. It is nil while the daemon has no gateway.
	gwHost *gatewayHost
	// usage takes the record of each finished gateway request. The usage
	// block sets it before the gateway block reads it.
	usage gateway.Observer
	// demand gives the fleet the requests in flight of the gateway. The
	// fleet block sets it, and the gateway block fills it.
	demand *demandRef
	api    *api.Server
	stops  []namedStop
}

// namedStop is the shutdown of one service.
type namedStop struct {
	name string
	stop func(ctx context.Context) error
}

// onShutdown registers the shutdown of a service. The shutdowns run in the
// reverse order of their registration, after the control listener has
// stopped. Register right after the service is built, so a later block that
// fails undoes it too.
func (w *wiring) onShutdown(name string, stop func(ctx context.Context) error) {
	w.stops = append(w.stops, namedStop{name: name, stop: stop})
}

// buildServices builds the services of the daemon in one fixed list.
//
// Add one block per service and keep the order: a block may use what the
// blocks above it built. Every block has the same shape:
//
//  1. Build the service from w.layout, w.cfg, w.demo, w.log, w.clock,
//     w.procs, w.hub and the ctx, which ends when the shutdown begins.
//  2. Register its shutdown with w.onShutdown.
//  3. Set its field of w.services for the API. A service with a listener
//     also sets what the run file and the meta route report, such as
//     w.gatewayAddr.
//
// When a block fails, return the error. Run then shuts down the services
// that the blocks above it registered.
//
// The control API is the last block, because it reads w.services and
// w.gatewayAddr as the blocks above left them. The run file is written
// after this function returns.
func buildServices(ctx context.Context, w *wiring) error {
	// The event hub.
	hub := events.NewHubWithClock(w.clock.Now)
	w.hub = hub
	w.onShutdown("event hub", func(context.Context) error {
		hub.Close()
		return nil
	})

	// The daemon itself, which the stop route asks to end.
	w.services.Daemon = w.daemon

	// The machine profile. A test gives its own reader.
	if w.readMachine != nil {
		w.services.Machine = machineFunc(w.readMachine)
	} else {
		w.services.Machine = machine.New(machine.SystemDeps(func() machine.Folders {
			return machine.FoldersFrom(w.layout, w.cfg.Models)
		}))
	}

	// The fleet. It asks the load on demand of the gateway, which the
	// gateway block builds later, for the requests in flight.
	w.demand = &demandRef{}
	fleetMgr, err := buildFleet(w)
	if err != nil {
		return err
	}
	if w.library != nil {
		// Registered before the fleet, so it ends after the fleet: the shutdowns
		// run in reverse order, and the fleet resolves models until it is closed.
		w.onShutdown("model library", w.library.close)
		w.library.start()
	}
	if w.installs != nil {
		// Registered before the fleet, so it ends after the fleet: a start of an
		// instance waits for a search of an engine copy until the fleet closes.
		w.onShutdown("engine search", w.installs.close)
	}
	w.onShutdown("fleet", fleetMgr.Close)
	w.daemon.setUnloader(fleetMgr.StopAll)
	w.daemon.setLoadCanceler(fleetMgr.CancelQueued)
	w.services.Fleet = fleetMgr
	if w.fitCoef != nil {
		w.services.Fit = fleetMgr
	}

	// The first read of the machine. The fit check takes the proposed launch
	// settings from the profile that a read kept, and never reads the machine
	// itself. Without this read, a model with no saved settings is rated
	// without its proposed settings until a page reads the machine. The read
	// runs in the background, so the start does not wait for the NVIDIA tool.
	w.onShutdown("machine read", readMachineAtStart(ctx, w.keptMachine, w.log))

	// The model folders, which the workbench changes while the daemon runs.
	// Demo mode has none. Leave the field nil then: an interface that holds
	// a nil pointer counts as a service.
	if w.library != nil {
		w.services.ModelFolders = newFolderSettings(w.layout, w.library, w.log)
	}

	// The usage recorder: the request log in memory and the usage history
	// in the history folder. The gateway gives it one record for each
	// request that reached a model.
	recorder, err := usage.New(usage.Options{
		Dir:           w.layout.HistoryDir(),
		Enabled:       w.cfg.History.Enabled,
		RetentionDays: w.cfg.History.RetentionDays,
		Now:           w.clock.Now,
		Logger:        w.log,
	})
	if err != nil {
		return fmt.Errorf("build the usage recorder: %w", err)
	}
	w.onShutdown("usage recorder", recorder.Close)
	w.services.Usage = recorder
	// The usage recorder and the fleet both learn of each finished gateway
	// request: the fleet counts idle unload from it.
	w.usage = observers{usageObserver{rec: recorder, instances: fleetMgr}, fleetUse{fleet: fleetMgr}}
	// The engines, the engine folders, which the workbench changes while
	// the daemon runs, and the engine copies: the default, a check and the
	// removal. Demo mode has no engine folders and no record of copies.
	// Leave those fields nil then: an interface that holds a nil pointer
	// counts as a service.
	w.services.Engines = w.engines
	if w.installs != nil {
		folders := newEngineFolderSettings(w.layout, w.installs, w.log)
		w.services.EngineFolders = folders
		w.services.EngineCopies = newEngineCopyService(w.installs, folders, fleetMgr)
	}

	// The gateway.
	if err := buildGateway(ctx, w, fleetMgr); err != nil {
		return err
	}

	// The vitals sampler. It reads the real machine in demo mode too, as
	// the machine profile does. It only reads.
	var vitalsReaders telemetry.Readers
	if w.vitals != nil {
		vitalsReaders = *w.vitals
	} else {
		vitalsReaders = telemetry.SystemReaders(func() machine.Folders {
			return machine.FoldersFrom(w.layout, w.cfg.Models)
		})
	}
	sampler := telemetry.New(telemetry.Options{Readers: vitalsReaders, Events: w.hub, Logger: w.log})
	samplerCtx, endSampler := context.WithCancel(ctx)
	samplerDone := make(chan struct{})
	go func() {
		defer close(samplerDone)
		sampler.Run(samplerCtx)
	}()
	w.onShutdown("vitals sampler", func(stopCtx context.Context) error {
		endSampler()
		select {
		case <-samplerDone:
			return nil
		case <-stopCtx.Done():
			return fmt.Errorf("wait for the vitals sampler: %w", stopCtx.Err())
		}
	})
	w.services.Vitals = sampler

	// The doctor. The port check counts the ports that this daemon holds as
	// fine. The gateway port is read from the gateway host, because a bind
	// of the gateway can change it while the daemon runs. The machine checks
	// read the profile of the machine service and the memory reader of the
	// vitals, so they see the same facts as the workbench. Only the undo of a
	// retired power fix reads and writes the power plan, through doctor.SystemPower.
	// The environment checks read the process table, the table of listening
	// ports, the WSL settings file and the Hugging Face cache through
	// doctor.SystemEnv. A port of an engine that this fleet started is not
	// another program's. device.wifi lists the network adapters through
	// winsys.NetAdapters.
	// The engine checks read the record of the engine copies and the cached
	// release lists. Demo mode has no engine copies, so it has no engine
	// checks.
	var doctorEngines *doctor.EngineSource
	var doctorNotes func(context.Context) (apitypes.LibraryNotes, error)
	if w.library != nil {
		// The notes are built after the doctor, so the check reads them at
		// each run. Demo mode has no model library, so it has no notes check.
		doctorNotes = func(ctx context.Context) (apitypes.LibraryNotes, error) {
			notes := w.services.ModelNotes
			if notes == nil {
				return apitypes.LibraryNotes{}, fmt.Errorf("read the model notes: not built")
			}
			return notes.Notes(ctx)
		}
	}
	if w.installs != nil {
		doctorEngines = newDoctorEngines(w.engines.engines, w.installs.records, w.cfg.Engines.Dirs, func() api.EngineInstalls {
			return w.services.EngineInstalls
		})
	}
	doc, err := doctor.New(doctor.Deps{
		Layout: w.layout,
		Config: w.cfg,
		DaemonPorts: func(context.Context) []int {
			return []int{w.controlPort, w.gwHost.GatewayPort()}
		},
		Profile:     w.services.Machine.Read,
		Memory:      vitalsReaders.Memory,
		VCRuntime:   winsys.VCRuntimeARM64,
		WebView2:    winsys.WebView2,
		NetAdapters: winsys.NetAdapters,
		Power:       doctor.SystemPower(),
		Env:         doctor.SystemEnv(),
		Engines:     doctorEngines,
		ModelNotes:  doctorNotes,
		EnginePorts: func(context.Context) []int {
			var ports []int
			for _, in := range fleetMgr.List() {
				if in.StoppedAt == nil && in.Port > 0 {
					ports = append(ports, in.Port)
				}
			}
			return ports
		},
		Now:    w.clock.Now,
		Logger: w.log,
	})
	if err != nil {
		return fmt.Errorf("build the doctor: %w", err)
	}
	w.services.Doctor = doc

	// The bench. It measures the loaded model through the internal handler
	// of the gateway, and never loads or unloads a model. The version of the
	// engine comes from the engine copies, which demo mode does not have.
	benchSvc, err := bench.New(bench.Options{
		Dir:       filepath.Join(w.layout.HistoryDir(), "bench"),
		Handler:   w.gwHost.Internal(),
		Instances: benchInstances{fleet: fleetMgr, installs: w.installs},
		Machine:   w.services.Machine,
		Clock:     w.clock,
		Logger:    w.log,
	})
	if err != nil {
		return fmt.Errorf("build the bench: %w", err)
	}
	w.onShutdown("bench", benchSvc.Close)
	w.services.Bench = benchSvc

	// The fetch client that the Hub and the converter downloads share. It
	// sends a request only when a caller asks: nothing at the start and
	// nothing in the background. Demo mode has none, so it never reaches the
	// network.
	var shared *fetch.Client
	if !w.demo {
		shared = fetch.New(fetch.Options{
			UserAgent:   "spork/" + w.version.Version,
			Logger:      w.log,
			ReadTimeout: 20 * time.Second,
		})
	}

	// The Hugging Face Hub client. Demo mode has none.
	if !w.demo {
		hubClient, err := hubclient.New(hubclient.Options{
			Fetch:  shared,
			Token:  hubclient.SystemToken,
			Logger: w.log,
		})
		if err != nil {
			return fmt.Errorf("build the Hub client: %w", err)
		}
		w.services.Hub = hubClient
	}

	// The integrations. They change a settings file of another program only
	// on an explicit apply after a preview. Demo mode reads a pretend
	// profile inside the home directory and refuses every change. A daemon
	// without them still runs.
	if svc, err := buildIntegrations(w, fleetMgr); err != nil {
		w.log.WarnContext(ctx, "the integrations are not available", "error", err)
	} else {
		w.services.Integrations = svc
	}

	// The downloads of the Hub. A download writes only into a new folder
	// that it makes directly inside models.dir, as the config file holds it
	// at that moment. At the start the manager goes on with a download that
	// was running or waiting when the daemon stopped, and with nothing else.
	// Demo mode has no Hub client, so it has no downloads.
	if hubClient, ok := w.services.Hub.(*hubclient.Client); ok {
		downloads, err := hubclient.NewDownloads(hubclient.DownloadOptions{
			Client:    hubClient,
			StateFile: filepath.Join(w.layout.StateDir(), "downloads.json"),
			ModelsDir: func() string {
				cfg, err := config.Load(w.layout.ConfigFile())
				if err != nil || !filepath.IsAbs(cfg.Models.Dir) {
					return ""
				}
				return filepath.Clean(cfg.Models.Dir)
			},
			Events: w.hub,
			Now:    w.clock.Now,
			Logger: w.log,
		})
		if err != nil {
			w.log.WarnContext(ctx, "the downloads are not available", "error", err)
		} else {
			runCtx, endRun := context.WithCancel(ctx)
			runDone := make(chan struct{})
			go func() {
				defer close(runDone)
				downloads.Run(runCtx)
			}()
			w.onShutdown("downloads", func(stopCtx context.Context) error {
				endRun()
				select {
				case <-runDone:
					return nil
				case <-stopCtx.Done():
					return fmt.Errorf("wait for the downloads: %w", stopCtx.Err())
				}
			})
			w.services.Downloads = downloads
		}
	}

	// The delete of a model of the managed models folder. It is built after
	// the download manager, which it asks for the folders that a download
	// writes to. Demo mode has no model library, so it has no delete either:
	// its routes answer not_available. Demo mode and a daemon without a Hub
	// client have no download manager, and then the folders check is nil.
	if w.library != nil {
		deps := modelDeleteDeps{
			Layout:  w.layout,
			Library: w.library,
			Fleet:   fleetMgr,
			Rand:    rand.Reader,
			Logger:  w.log,
		}
		if downloads := w.services.Downloads; downloads != nil {
			deps.Downloading = func(ctx context.Context) ([]string, error) {
				list, err := downloads.List(ctx)
				if err != nil {
					return nil, err
				}
				return downloadFolders(list.Downloads), nil
			}
			if manager, ok := downloads.(*hubclient.Downloads); ok {
				deps.ForgetDownload = manager.Forget
			}
		}
		deleter, err := newModelDeleter(deps)
		if err != nil {
			return err
		}
		w.services.ModelDelete = deleter
		// The notes of the model folders read the same downloads as the
		// delete, so a part of a download that has not ended is not named.
		w.services.ModelNotes = newModelNotes(modelNotesDeps{Library: w.library, Downloading: deps.Downloading})
	}

	// The storage view of the model folders, and the record of the last use
	// of each model in the state folder. The record learns of each instance
	// that becomes ready or ends from the events of the fleet. Demo mode has
	// no model library, so it has neither: the route answers not_available.
	if w.library != nil {
		uses := startModelUse(w, fleetMgr)
		w.services.ModelStorage = newModelStorage(modelStorageDeps{
			Layout: w.layout, Library: w.library, Fleet: fleetMgr, Uses: uses, Now: w.clock.Now,
		})
	}

	// The catalog of the models that the field notes support. It is data
	// inside the binary, so demo mode has it too. Its download sources
	// follow the name rules of the Hub client, so each is one that the
	// download route takes.
	if w.catalogErr != nil {
		return fmt.Errorf("read the embedded catalog: %w", w.catalogErr)
	}
	w.services.Catalog = w.catalog

	// The saved launch settings of each model. The fleet keeps them and
	// uses them for every start that names no settings.
	w.services.ModelSettings = fleetMgr

	// The notifications of the workbench. They learn of a load that failed
	// and of a download that ended from the events of the fleet and of the
	// downloads, and keep their list in the state folder. Demo mode has them
	// too: a load of the fake engine can fail.
	notes := startNotifications(ctx, w)
	w.services.Notifications = notes
	// The conversations of the workbench Chat. The store has no goroutine,
	// so it has no shutdown. Demo mode has it in its temporary home.
	w.services.Chats = newChatStore(w)
	// The first start that made the certificate authority tells the user once
	// which fingerprint devices must compare, and whether they must trust a
	// new one.
	if w.certs != nil && w.certs.Created() {
		raiseWorkbenchHTTPS(ctx, w, notes)
	}
	// The failure of the certificate is told once per start, with no
	// parameter: the log has the reason.
	if w.httpsFailed {
		if _, _, err := notes.Raise(ctx, notify.Notice{Kind: apitypes.NotifyKindHTTPSFailed, Key: "https_failed"}); err != nil {
			w.log.WarnContext(ctx, "the notice that HTTPS could not start could not be raised", "error", err)
		}
	}

	// The installs of engine releases. A job downloads a release of an
	// engine that has a channel, checks it, and records it as a managed
	// copy beside the others. It stops no instance. At the start it removes
	// what an install that did not end left. Demo mode has no engine
	// copies, so it has no installs. A daemon without them still runs.
	if w.installs != nil {
		if installer, err := buildInstaller(w, fleetMgr); err != nil {
			w.log.WarnContext(ctx, "the engine installs are not available", "error", err)
		} else {
			w.onShutdown("engine installs", installer.Close)
			// A change of the repository resolves the update notices of the
			// old repository at once, also with the daily check off.
			w.services.EngineInstalls = repositoryNotices{EngineInstalls: installer, center: notes}
			// The finished installs become notifications, whichever page
			// started them: a new default, or a failure.
			followInstalls(ctx, w, notes, w.engines)
			// The daily check of the engine releases: 2 minutes after the
			// start, then once a day, while updates.check is true. Demo mode
			// has no installs, and a test daemon has the check switched off.
			if !w.demo && w.checkUpdates && w.engines != nil {
				w.services.UpdateCheck = startUpdateCheck(ctx, w, notes,
					newEngineUpdateSource(w, installer))
			}
		}
	}

	// The conversions of models to Basalt packs. A job reads the library and
	// the copy of Basalt, and it waits for the fleet and the RAM. It is built
	// after the installs, which hold the copy of Basalt, and before the control
	// API. Demo mode has none.
	if err := buildPrep(ctx, w, prepDeps{
		library:  w.library,
		installs: w.installs,
		repos:    w.services.EngineInstalls,
		fleet:    fleetMgr,
		sampler:  sampler,
		fetch:    shared,
	}); err != nil {
		return err
	}

	// Add a new service above this line.

	// The control API.
	apiOpts := api.Options{
		Layout:          w.layout,
		ControlPort:     w.controlPort,
		ControlHost:     w.controlBind.host,
		ControlFallback: w.controlBind.fallback,
		// The reason of a fallback goes to the settings, so the workbench can
		// say why the listener holds 127.0.0.1 or refuses the network.
		ControlFallbackReason: w.controlBind.reason,
		Addrs:                 gateway.SystemAddrs,
		FurtherAddrs:          w.cfg.Network.Addrs(),
		EndSessions:           w.endSessions,
		GatewayPort:           portOf(w.gatewayAddr),
		Version:               w.version,
		Demo:                  w.demo,
		Logger:                w.log,
		Static:                webui.Handler(),
		Events:                w.hub,
		Now:                   w.clock.Now,
		Services:              w.services,
	}
	if w.certs != nil {
		// Only a manager that exists is an interface value: a nil manager in
		// the interface would count as a certificate.
		apiOpts.Certificates = workbenchCerts{m: w.certs}
	}
	server, err := api.New(apiOpts)
	if err != nil {
		return fmt.Errorf("build the control API: %w", err)
	}
	w.api = server
	// Close ends the event streams. The shutdown of the control listener
	// calls it first, because the listener waits for every stream.
	w.onShutdown("control API", func(context.Context) error {
		server.Close()
		return nil
	})

	names := make([]string, len(w.stops))
	for i, s := range w.stops {
		names[i] = s.name
	}
	w.log.InfoContext(ctx, "the services are built", "services", names)
	return nil
}

// buildFleet builds the fleet. In demo mode it holds the fake engine, its
// built-in copy and the pretend models, and the fake engine runs as this
// program with a hidden command. Otherwise it holds the adapters of Basalt,
// llama.cpp and vLLM, the copy of each engine that it finds on the machine at
// the first start of a model of that engine, and the models of the model
// folders (see newMachineSources). It sets w.engines, and w.installs and
// w.library outside demo mode.
func buildFleet(w *wiring) (*fleet.Manager, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("find the Spork program: %w", err)
	}
	var (
		engines  []engine.Engine
		models   []fleet.ModelEntry
		installs []fleet.Install
		// onMachine holds the copies and the models on the machine. It is nil
		// in demo mode.
		onMachine *machineSources
		// listed finds the copy of each engine for the engine list.
		listed copyLister
	)
	if w.demo {
		adapter := fake.New(fake.AdapterOptions{Executable: self})
		inst := adapter.BuiltIn()
		caps, err := adapter.Capabilities(context.Background(), inst)
		if err != nil {
			return nil, fmt.Errorf("read what the fake engine can do: %w", err)
		}
		engines = append(engines, adapter)
		installs = append(installs, fleet.Install{Installation: inst, Capabilities: caps})
		listed = builtInCopies{adapter.ID(): inst}
		for _, m := range fake.DemoModels() {
			models = append(models, fleet.ModelEntry{
				Engine: engine.Fake, Ref: m.Ref, Title: m.Title, SizeBytes: m.SizeBytes, Demo: true,
			})
		}
	}
	if !w.demo {
		onMachine = newMachineSources(w.cfg, filepath.Join(w.layout.StateDir(), enginemgr.FileName),
			filepath.Join(w.layout.CacheDir(), savedOptionsName), programID(self), w.log, os.Getenv)
		engines = append(engines, onMachine.engines...)
		listed = onMachine.installs
		w.installs = onMachine.installs
	}
	registry, err := engine.NewRegistry(engines...)
	if err != nil {
		return nil, fmt.Errorf("build the engine registry: %w", err)
	}
	w.engines = newEngineList(engines, listed)
	source, err := fleet.NewStaticModels(models)
	if err != nil {
		return nil, fmt.Errorf("build the model list: %w", err)
	}
	copies, err := fleet.NewStaticInstalls(installs...)
	if err != nil {
		return nil, fmt.Errorf("build the list of engine copies: %w", err)
	}
	var (
		modelSource   fleet.ModelSource = source
		installSource fleet.Installs    = copies
	)
	if onMachine != nil {
		modelSource, installSource = onMachine.models, onMachine.installs
		w.library = onMachine.models
	}
	// The fit model. Its table ships in the binary and is read once here. A
	// table that does not load turns the fit routes off, and the daemon
	// starts without them.
	if coef, err := catalog.FitCoefficients(); err != nil {
		w.log.Warn("the fit model has no table, so the fit routes are off", "error", err.Error())
	} else {
		w.fitCoef = &coef
	}
	w.keptMachine = &machineRecord{read: w.services.Machine.Read}
	// The catalog is read once, here, and the catalog route uses it later. The
	// fleet asks it for the weights that the engine keeps in the GPU memory, and
	// for the known failures of a model. A catalog that does not parse gives the
	// fleet no lookup, so no label changes.
	cat, catErr := catalog.Embedded(catalog.Names{RepoID: hubclient.ValidRepoID, FilePath: hubclient.ValidFilePath})
	w.catalog, w.catalogErr = cat, catErr
	var gpuOnly, loadBytes func(fit.Model) int64
	var knownFailures func(fit.Model) []apitypes.CatalogKnownFailure
	var cacheReads func(fit.Model) []fit.CacheRead
	if cat != nil {
		gpuOnly = cat.GPUOnlyBytes
		loadBytes = cat.LoadBytes
		knownFailures = cat.KnownFailures
		cacheReads = cat.CacheReads
	}
	mgr, err := fleet.New(fleet.Deps{
		Engines:     registry,
		Models:      modelSource,
		Installs:    installSource,
		Procs:       fleetProcs(w.demo, w.procs),
		Events:      w.hub,
		Layout:      w.layout,
		Ports:       w.cfg.Engines,
		Self:        self,
		Logger:      w.log,
		InFlight:    w.demand.InFlight,
		Hold:        w.demand.Hold,
		StopOnClose: w.stopEngines,
		NoRestore:   w.noRestore,
		Machine:     w.keptMachine.Read,
		// The fit route reads the samples and the profile that the fleet
		// kept. It never reads the machine itself.
		FitCoefficients: w.fitCoef,
		Samples:         w.vitalsHistory,
		MachineKept:     w.keptMachine.Kept,
		GPUOnlyBytes:    gpuOnly,
		LoadBytes:       loadBytes,
		KnownFailures:   knownFailures,
		CacheReads:      cacheReads,
		HeldMemory:      heldMemory(w.demo, w.log),
	})
	if err != nil {
		if errors.Is(err, fleet.ErrStateNotRead) {
			w.log.Error("the daemon does not start, because the fleet cannot read its state file; nothing was removed",
				"file", "fleet.json", "error", err.Error())
			return nil, stateUnreadable(err)
		}
		return nil, fmt.Errorf("build the fleet: %w", err)
	}
	return mgr, nil
}

// heldMemory reads the memory that the processes of an engine hold. It is nil
// in demo mode, where the engine is a pretend one that holds no model memory.
func heldMemory(demo bool, log *slog.Logger) func(ids []proc.Identity) (gpu, ram *int64, err error) {
	if demo {
		return nil
	}
	return heldMemoryWith(telemetry.ReadProcessMemory, log)
}

// heldMemoryWith turns a read of the process memory into the numbers of the
// fleet. It keeps the GPU number and drops the RAM number: the working set
// fell to almost nothing on an RTX Spark while the engine still held RAM, so
// Spork shows no RAM number for now (D1312). Where the counters do not exist,
// the numbers are absent and there is no error.
func heldMemoryWith(read func(ids []proc.Identity) (telemetry.ProcessMemory, error), log *slog.Logger) func(ids []proc.Identity) (gpu, ram *int64, err error) {
	return func(ids []proc.Identity) (*int64, *int64, error) {
		memory, err := read(ids)
		if errors.Is(err, winsys.ErrUnsupported) {
			log.Debug("the memory of an engine has no reading on this system")
			return nil, nil, nil
		}
		return memory.GPUBytes, nil, err
	}
}

// buildGateway binds the gateway, serves it and registers its shutdown. The
// gateway reads the ready instances of the fleet, and loads a model on
// demand through it when gateway.load_on_demand is true and the engine of
// the model is in gateway.on_demand_engines; in demo mode the fake engine
// counts too. The Settings page changes that list while the gateway runs.
// An instance leaves
// Serving when its stop is asked, before the engine is stopped. The gateway
// host binds the gateway again when the workbench changes its address, and
// then updates the run file and the meta route itself. The gateway checks the
// API keys in the state folder. A host that other machines reach binds
// 127.0.0.1 instead while no key exists.
func buildGateway(ctx context.Context, w *wiring, fleetMgr *fleet.Manager) error {
	names := engineNamesOf(w.engines)
	demand, err := gateway.NewDemand(gateway.DemandOptions{
		Fleet:           demandFleet{servingTargets{fleetMgr}},
		Enabled:         w.cfg.Gateway.LoadOnDemand,
		OnDemandEngines: onDemandFor(w.cfg.Gateway.OnDemandEngines, w.demo),
		EngineNames:     names,
		Changed:         fleetMgr.InFlightChanged,
		Clock:           w.clock,
		Logger:          w.log,
	})
	if err != nil {
		return fmt.Errorf("build the load on demand of the gateway: %w", err)
	}
	w.demand.store(demand)
	w.daemon.setGateway(demand)
	keys := gateway.NewKeys(gateway.KeysOptions{Dir: w.layout.StateDir(), Now: w.clock.Now, Logger: w.log})
	// The shutdowns run in reverse order, so the last uses are written after
	// the gateway has stopped.
	w.onShutdown("gateway keys", keys.Flush)
	host := newGatewayHost(w, demand, keys)
	host.observer = w.usage
	host.engineNames = names
	host.setOnDemand = func(ids []string) { demand.SetOnDemandEngines(onDemandFor(ids, w.demo)) }
	first, err := host.bindAtStart(ctx, w.cfg.Gateway)
	if err != nil {
		if hasCode(err, gateway.CodePortInUse) {
			return portInUse(w.cfg.Gateway.Port, "gateway.port", err)
		}
		return fmt.Errorf("bind the gateway: %w", err)
	}
	host.cur.Store(first)
	w.onShutdown("gateway", host.shutdown)
	w.services.Chat = host.Internal()
	w.services.GatewaySettings = host
	w.services.GatewayKeys = host
	w.gwHost = host
	w.gatewayAddr = first.addr
	w.log.InfoContext(ctx, "the gateway listens", "address", w.gatewayAddr)
	return nil
}

// buildIntegrations builds the integrations on the user's home folder. In
// demo mode the home folder is a pretend profile in the home directory,
// every tool counts as found, and no change is written.
func buildIntegrations(w *wiring, fleetMgr *fleet.Manager) (*integrations.Service, error) {
	if w.gwHost == nil {
		return nil, errors.New("the gateway is not running, so the keys and the address are missing")
	}
	deps := integrations.Deps{
		Layout:  w.layout,
		Tools:   integrations.Registry(),
		Keys:    w.gwHost,
		Gateway: w.gwHost,
		Models:  fleetMgr,
		Now:     w.clock.Now,
		Logger:  w.log,
	}
	if w.demo {
		deps.Home = filepath.Join(w.layout.Home, "demo-profile")
		deps.ReadOnly = true
		deps.LookPath = func(string) (string, error) { return "demo", nil }
		deps.Getenv = func(string) string { return "" }
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("find the home folder of the user: %w", err)
		}
		deps.Home = home
	}
	return integrations.New(deps)
}

// servingTargets adapts the fleet to the targets of the gateway.
type servingTargets struct{ fleet *fleet.Manager }

// Targets returns the ready instances. The served name comes first, then the
// model ID.
func (s servingTargets) Targets() []gateway.Target {
	serving := s.fleet.Serving()
	out := make([]gateway.Target, 0, len(serving))
	for _, sv := range serving {
		names := []string{sv.ServedName}
		if sv.ModelID != "" && sv.ModelID != sv.ServedName {
			names = append(names, sv.ModelID)
		}
		out = append(out, gateway.Target{
			InstanceID: sv.InstanceID, ModelID: sv.ModelID, Recipe: sv.Recipe, Names: names, Endpoint: sv.Endpoint,
		})
	}
	return out
}

// demandFleet adapts the fleet to the load on demand of the gateway.
type demandFleet struct{ servingTargets }

// Models returns the models that the fleet can serve, with their served
// names and the facts that the model list of the gateway states. It probes
// no engine copy.
func (d demandFleet) Models(ctx context.Context) ([]gateway.Model, error) {
	entries, err := d.fleet.Advertised(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]gateway.Model, 0, len(entries))
	for _, e := range entries {
		out = append(out, gatewayModelOf(e))
	}
	return out, nil
}

// wantOf translates the want of the gateway into the want of the fleet.
func wantOf(w gateway.Want) fleet.Want {
	return fleet.Want{Model: w.ModelID, Recipe: w.Recipe}
}

// Swap has the fleet swap the models, and returns the ID of the instance.
func (d demandFleet) Swap(ctx context.Context, want gateway.Want, replace string) (string, error) {
	in, err := d.fleet.Swap(ctx, wantOf(want), replace)
	// Another load has the place: the gateway answers that the model is busy,
	// not that its load failed.
	if fleet.CodeOf(err) == apitypes.CodeBusy {
		err = fmt.Errorf("%w: %w", gateway.ErrFleetBusy, err)
	}
	// The recipe was deleted after the request named it.
	if fleet.CodeOf(err) == apitypes.CodeRecipeNotFound {
		err = fmt.Errorf("%w: %w", gateway.ErrRecipeNotFound, err)
	}
	return in.ID, loadFailureOf(err)
}

// Ready reports whether the instance is ready.
func (d demandFleet) Ready(id string) (bool, error) {
	ready, err := d.fleet.Ready(id)
	return ready, loadFailureOf(err)
}

// CheckLoad asks the fleet whether a load on demand of the model and recipe is
// tried now.
func (d demandFleet) CheckLoad(ctx context.Context, want gateway.Want) error {
	return loadFailureOf(d.fleet.CheckLoad(ctx, wantOf(want)))
}

// PrepareLoad has the fleet find the engine copy of a load on demand and check
// that it can load the model.
func (d demandFleet) PrepareLoad(ctx context.Context, want gateway.Want) error {
	return loadFailureOf(d.fleet.PrepareLoad(ctx, wantOf(want)))
}

// HasRecipe reports whether the model has the recipe, from the settings of the
// fleet. The error of an unread file passes on as it is.
func (d demandFleet) HasRecipe(modelID, recipe string) (bool, error) {
	return d.fleet.HasRecipe(modelID, recipe)
}

// loadFailureOf turns the error of the fleet for a failed load into the
// error that the gateway shows, and passes any other error on as it is. A
// refusal for a pin becomes a failure of the class model_pinned.
func loadFailureOf(err error) error {
	var failed *fleet.LoadError
	if !errors.As(err, &failed) {
		if fleet.CodeOf(err) == apitypes.CodeModelPinned {
			// The refusal is a rule and not a failed load, so it has no time.
			// It stands until a person removes the pin or unloads the model.
			return &gateway.LoadFailure{
				Class: apitypes.CodeModelPinned, Code: apitypes.CodeModelPinned, Marked: true,
			}
		}
		return err
	}
	return &gateway.LoadFailure{
		Class: failed.Class, Code: failed.Code, Reason: failed.Reason, At: failed.FailedAt, Marked: failed.Marked,
		RetryAfter: failed.RetryAfter,
	}
}

// instanceFinder names the instance that answered a request.
// *fleet.Manager has this method.
type instanceFinder interface {
	Get(id string) (apitypes.Instance, bool)
}

// demandRef holds the load on demand of the gateway once the gateway block
// has built it. The fleet is built first and asks it for the requests in
// flight.
type demandRef struct {
	demand atomic.Pointer[gateway.Demand]
}

// store keeps the load on demand.
func (r *demandRef) store(d *gateway.Demand) { r.demand.Store(d) }

// InFlight returns the number of gateway requests that the instance answers
// now. It is 0 before the gateway is built.
func (r *demandRef) InFlight(instanceID string) int {
	if r == nil {
		return 0
	}
	if d := r.demand.Load(); d != nil {
		return d.InFlight(instanceID)
	}
	return 0
}

// Hold keeps new gateway requests away from the instance until the returned
// function is called. Before the gateway is built no request can reach an
// instance, so the function does nothing.
func (r *demandRef) Hold(instanceID string) func() {
	if r != nil {
		if d := r.demand.Load(); d != nil {
			return d.Hold(instanceID)
		}
	}
	return func() {}
}

// observers passes each finished gateway request to every observer, in
// order.
type observers []gateway.Observer

// Observe passes the record on.
func (o observers) Observe(f gateway.Finished) {
	for _, each := range o {
		each.Observe(f)
	}
}

// fleetUse tells the fleet that a gateway request of an instance has ended,
// so idle unload counts from that time.
type fleetUse struct{ fleet *fleet.Manager }

// Observe records the use of the instance.
func (u fleetUse) Observe(f gateway.Finished) { u.fleet.Touch(f.InstanceID) }

// usageObserver adapts the usage recorder to the observer of the gateway.
// It names the model and the engine of a request by its instance.
type usageObserver struct {
	rec       *usage.Recorder
	instances instanceFinder
}

// Observe adds the record of one finished gateway request to the usage
// recorder. An instance that the fleet no longer knows is named by its ID.
func (u usageObserver) Observe(f gateway.Finished) {
	model, engineID := f.InstanceID, ""
	if in, ok := u.instances.Get(f.InstanceID); ok {
		model, engineID = in.ServedName, in.Engine
		if model == "" {
			model = in.Model
		}
	}
	u.rec.Add(usage.Record{
		Time:          f.Start,
		Model:         model,
		Engine:        engineID,
		Route:         f.Route,
		Status:        f.Status,
		Code:          f.Code,
		Stream:        f.Stream,
		TokensKnown:   f.Tokens.Known,
		PromptTokens:  f.Tokens.Prompt,
		CachedTokens:  f.Tokens.Cached,
		OutputTokens:  f.Tokens.Output,
		FirstByte:     f.FirstByte,
		ToolCallFirst: f.ToolCallFirst,
		Total:         f.Total,
		WaitedForLoad: f.WaitedForLoad,
		LoadWait:      f.LoadWait,
		KeyName:       f.KeyName,
		KeyID:         f.KeyID,
	})
}

// benchInstances adapts the fleet to the bench: the ready instance, with
// the version of the engine copy that it runs.
type benchInstances struct {
	fleet *fleet.Manager
	// installs holds the copies that the fleet started. It is nil in demo
	// mode. The bench reads only the copies that it keeps: it never searches
	// and never runs a program.
	installs *foundInstalls
}

// ReadyID returns the ID of the ready instance, or an empty text.
func (b benchInstances) ReadyID() string {
	for _, in := range b.fleet.List() {
		if in.State == apitypes.InstanceReady {
			return in.ID
		}
	}
	return ""
}

// Target returns the ready instance as a benchmark result records it.
func (b benchInstances) Target(ctx context.Context) (apitypes.BenchTarget, bool) {
	for _, in := range b.fleet.List() {
		if in.State != apitypes.InstanceReady {
			continue
		}
		return benchTargetOf(in, b.engineVersion(in.ID, engine.ID(in.Engine))), true
	}
	return apitypes.BenchTarget{}, false
}

// benchTargetOf returns the instance as a benchmark result records it, with
// the version of its engine copy. The load time is copied when it is usable,
// so the saved run keeps it after the fleet no longer lists the instance.
func benchTargetOf(in apitypes.Instance, engineVersion string) apitypes.BenchTarget {
	var load *float64
	if in.LoadSeconds != nil && bench.UsableSeconds(*in.LoadSeconds) {
		v := *in.LoadSeconds
		load = &v
	}
	return apitypes.BenchTarget{
		InstanceID: in.ID, Model: in.Model, ModelName: in.ModelName, ServedName: in.ServedName,
		Engine: in.Engine, EngineName: in.EngineName,
		EngineVersion:  engineVersion,
		ContextLength:  in.ContextLength,
		LaunchSettings: maps.Clone(in.Settings),
		LoadSeconds:    load,
	}
}

// engineVersion returns the version of the kept engine copy that the
// instance runs, or an empty text when it is not known. It never runs a
// program: a copy that is not kept gives no version. The kept copy counts
// only when the instance runs from its folder.
func (b benchInstances) engineVersion(instanceID string, id engine.ID) string {
	if b.installs == nil {
		return ""
	}
	inst, ok := b.installs.known(id)
	if !ok {
		return ""
	}
	for _, use := range b.fleet.InUse() {
		if use.InstanceID == instanceID && use.Root == inst.Root {
			return inst.Version
		}
	}
	return ""
}

// shutdownServices runs the registered shutdowns in reverse order, and
// joins their errors.
//
// The gateway shuts down before the fleet: its requests in flight get the
// time that ctx has left, and then their connections close. The fleet leaves
// a ready engine running, and the next daemon takes it over; with
// Options.StopEngines it stops every engine.
func (w *wiring) shutdownServices(ctx context.Context) error {
	var errs []error
	for i := len(w.stops) - 1; i >= 0; i-- {
		s := w.stops[i]
		if err := s.stop(ctx); err != nil {
			w.log.WarnContext(ctx, "a service did not shut down cleanly", "service", s.name, "error", err)
			errs = append(errs, fmt.Errorf("shut down the %s: %w", s.name, err))
		}
	}
	w.stops = nil
	return errors.Join(errs...)
}

// portOf returns the port of an address in the form host:port, or 0.
func portOf(addr string) int {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return 0
	}
	return n
}

// stopper is the part of the daemon that the API asks to stop. It satisfies
// api.Daemon.
type stopper struct {
	// requested closes at the first stop request.
	requested chan struct{}
	// cutNow closes when the wait for the gateway requests in flight must
	// end at once: a stop with no wait, or a second stop request.
	cutNow chan struct{}

	mu        sync.Mutex
	asked     bool
	endedWait bool
	// wait is the wait that the first stop request got, decided once.
	wait time.Duration
	// engines is true when a stop request asked for the unload of every
	// instance after the wait.
	engines bool
	// gateway counts and cuts the gateway requests. It is nil while the
	// daemon has no gateway.
	gateway drainer
	// unload stops every instance. It is nil while the fleet is not built.
	unload func(ctx context.Context) error
	// cancelLoad cancels the queued load of the fleet, if one waits. It is
	// nil while the fleet is not built.
	cancelLoad func()
}

func newStopper() *stopper {
	return &stopper{requested: make(chan struct{}), cutNow: make(chan struct{})}
}

// setGateway gives the stop the requests of the gateway. The gateway block
// calls it.
func (s *stopper) setGateway(g drainer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gateway = g
}

// drainerOf returns the requests of the gateway, or nil.
func (s *stopper) drainerOf() drainer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gateway
}

// setUnloader gives the stop the function that stops every instance. The
// fleet block calls it.
func (s *stopper) setUnloader(unload func(ctx context.Context) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unload = unload
}

// setLoadCanceler gives the stop the function that cancels a queued load. The
// fleet block calls it.
func (s *stopper) setLoadCanceler(cancel func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancelLoad = cancel
}

// cancelQueuedLoad cancels the queued load of the fleet, if the fleet is
// built and one waits. It does not wait for the cancel.
func (s *stopper) cancelQueuedLoad() {
	s.mu.Lock()
	cancel := s.cancelLoad
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// unloaderIfAsked returns the function that unloads every instance when a
// stop asked for it, else nil.
func (s *stopper) unloaderIfAsked() func(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.engines {
		return nil
	}
	return s.unload
}

// RequestStop decides the wait of a stop request. It refuses the new gateway
// requests first, and only then reads the requests in flight, so nothing can
// start after the count. The wait is 0 when nothing is in flight, and when a
// stop waits already: then the request ends that wait. The first request
// asks the daemon to shut down, and returns the count and the wait that the
// drain uses. It returns at once.
func (s *stopper) RequestStop(wait time.Duration, engines bool) (int, time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.engines = s.engines || engines
	if s.gateway != nil {
		s.gateway.BeginStop()
	}
	inFlight := 0
	if s.gateway != nil {
		inFlight = s.gateway.Total()
	}
	if s.asked {
		s.endWaitLocked()
		return inFlight, 0
	}
	s.asked = true
	s.wait = max(wait, 0)
	if inFlight == 0 {
		s.wait = 0
	}
	close(s.requested)
	if s.wait <= 0 {
		s.endWaitLocked()
	}
	return inFlight, s.wait
}

// endWaitLocked ends the wait for the requests in flight. The caller holds
// the mutex.
func (s *stopper) endWaitLocked() {
	if !s.endedWait {
		s.endedWait = true
		close(s.cutNow)
	}
}

// waitLimit returns how long the stop may wait for the requests in flight:
// the wait of the stop request, or 0 when no stop request came or its wait
// has ended.
func (s *stopper) waitLimit() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.asked || s.endedWait {
		return 0
	}
	return s.wait
}

var _ api.Daemon = (*stopper)(nil)

// workbenchCerts gives the API what it shows of the certificate of the
// workbench. It never gives a key.
type workbenchCerts struct{ m *tlscert.Manager }

// WorkbenchCertificate returns the certificate that the workbench sends now,
// with the authority that signed it.
func (c workbenchCerts) WorkbenchCertificate() apitypes.WorkbenchCertificate {
	info := c.m.Info()
	addrs := make([]string, len(info.Addresses))
	for i, a := range info.Addresses {
		addrs[i] = a.String()
	}
	return apitypes.WorkbenchCertificate{
		Fingerprint:          info.Fingerprint,
		AuthorityFingerprint: info.AuthorityFingerprint,
		AuthorityPEM:         string(info.AuthorityPEM),
		NotAfter:             info.NotAfter.UTC(),
		Addresses:            addrs,
	}
}

// raiseWorkbenchHTTPS raises the notice of the new certificate authority. A
// replaced authority has its own kind, because devices must trust the new one.
func raiseWorkbenchHTTPS(ctx context.Context, w *wiring, notes *notify.Center) {
	kind := apitypes.NotifyKindWorkbenchHTTPS
	if w.certs.Outcome().State == tlscert.AuthorityReplaced {
		kind = apitypes.NotifyKindWorkbenchHTTPSReplaced
	}
	_, _, err := notes.Raise(ctx, notify.Notice{
		Kind:   kind,
		Key:    "workbench_https",
		Params: map[string]string{apitypes.NotifyParamFingerprint: w.certs.Info().AuthorityFingerprint},
	})
	if err != nil {
		w.log.WarnContext(ctx, "the notice of the workbench certificate could not be raised", "error", err)
	}
}

// newDoctorEngines gives the doctor the record of the engine copies and the
// release lists read from the installer. Copies follow the order of the
// engine folders, as the start does (recordsLocked), so the copy that the
// doctor names is the one a start uses. It reads the record and holds no lock
// of the engine search, so a running search never blocks the doctor. installs
// is read at each call, because the installer is set after the doctor is built.
func newDoctorEngines(adapters []engine.Engine, records *enginemgr.Store, dirs []string, installs func() api.EngineInstalls) *doctor.EngineSource {
	refs := make([]doctor.EngineRef, 0, len(adapters))
	for _, a := range adapters {
		refs = append(refs, doctor.EngineRef{ID: a.ID(), Name: a.Name()})
	}
	folders := cleanFolders(dirs)
	return &doctor.EngineSource{
		Engines: refs,
		Copies: func(_ context.Context, id engine.ID) ([]enginemgr.Record, string, error) {
			// A record that is not read holds no copies. It is no sign that
			// the engine is missing, so the answer is an error.
			if err := records.Known(); err != nil {
				return nil, "", err
			}
			var out []enginemgr.Record
			for _, dir := range folders {
				if r, ok := records.Get(enginemgr.RecordID(id, dir)); ok {
					out = append(out, r)
				}
			}
			return out, records.Default(id), nil
		},
		Releases: func(ctx context.Context, id engine.ID) (apitypes.EngineReleases, error) {
			s := installs()
			if s == nil {
				return apitypes.EngineReleases{}, errors.New("the engine installer is not built yet")
			}
			return s.Releases(ctx, string(id), false)
		},
	}
}

// machineRecord keeps the machine profile that a caller read last. The fit
// route reads the kept profile for the proposed launch settings, so it never
// runs the machine reader, which starts a program.
type machineRecord struct {
	read func(ctx context.Context) (machine.Profile, error)

	mu      sync.Mutex
	profile machine.Profile
	ok      bool
}

// Read reads the profile of the machine, and keeps it when the read succeeds.
func (r *machineRecord) Read(ctx context.Context) (machine.Profile, error) {
	profile, err := r.read(ctx)
	if err != nil {
		return profile, err
	}
	r.mu.Lock()
	r.profile, r.ok = profile, true
	r.mu.Unlock()
	return profile, nil
}

// Kept returns the profile that Read kept, and false when none was read.
func (r *machineRecord) Kept() (machine.Profile, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.profile, r.ok
}

// readMachineAtStart reads the machine once in the background and keeps the
// profile in record. It returns at once. A failed read is logged and keeps
// nothing; the next caller that reads the machine fills the record. The read
// is not repeated.
//
// The returned function ends the read and waits for it until its context
// ends. Run registers it as a shutdown, so the read never outlives the daemon.
func readMachineAtStart(ctx context.Context, record *machineRecord, log *slog.Logger) func(context.Context) error {
	readCtx, endRead := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := record.Read(readCtx); err != nil && readCtx.Err() == nil {
			log.WarnContext(ctx, "the machine could not be read at the start; the fit check has no proposed settings until a page reads the machine", "error", err)
		}
	}()
	return func(stopCtx context.Context) error {
		endRead()
		select {
		case <-done:
			return nil
		case <-stopCtx.Done():
			return fmt.Errorf("wait for the read of the machine: %w", stopCtx.Err())
		}
	}
}

// machineFunc is a reader of the machine profile made of one function.
type machineFunc func(ctx context.Context) (machine.Profile, error)

// Read calls f.
func (f machineFunc) Read(ctx context.Context) (machine.Profile, error) {
	return f(ctx)
}

// vitalsHistory returns the samples of the vitals sampler, oldest first. The
// sampler is built after the fleet, so the fleet asks for the samples when it
// needs them, not when it is built. It is nil before the sampler exists.
func (w *wiring) vitalsHistory() []apitypes.Vitals {
	if w.services.Vitals == nil {
		return nil
	}
	return w.services.Vitals.History()
}
