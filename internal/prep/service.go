package prep

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/models/basaltpack"
	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/store"
)

// The limits and the names of the service.
const (
	// publishEvery is the least time between two progress events of a job.
	publishEvery = 500 * time.Millisecond
	// maxTailLines is the number of converter lines that a job keeps.
	maxTailLines = 20
	// maxTailLine is the number of characters of one converter line that a job keeps.
	maxTailLine = 300
	// maxDetailBytes is the size of the converter tail that a failure carries.
	maxDetailBytes = 4 << 10
	// maxListed is the number of jobs that a list returns.
	maxListed = 20
	// spaceMargin is the free space that a start keeps on top of the estimate.
	spaceMargin = 4 << 30
	// stopTimeout is the time that a stop waits for the converter to end.
	stopTimeout = 30 * time.Second
	// workFolder is the folder of the models folder that holds the work folders.
	workFolder = ".spork-prep"
	// removeTries is the number of tries to remove a work folder.
	removeTries = 10
	// removeWait is the time between two tries to remove a work folder.
	removeWait = 200 * time.Millisecond
	// logKeepPerName and logMaxBytes bound the converter logs.
	logKeepPerName = 20
	logMaxBytes    = 512 << 20
)

// jobFolder matches the name of a work folder that prep makes. A job ID is used in
// a path only when it matches.
var jobFolder = regexp.MustCompile(`^p-[0-9a-f]{12}$`)

// Options are the dependencies of the service. The daemon fills them. Tests pass
// fakes.
type Options struct {
	// Layout gives the state and log folders. Its Home must be absolute.
	Layout config.Layout
	// ModelsDir returns the managed models folder now, or "" when none is set.
	ModelsDir func() string
	// Sources lists the models.
	Sources Sources
	// Engines reports the Basalt copy.
	Engines Engines
	// Converters reports and makes ready the converter of a version.
	Converters Converters
	// Procs starts and stops the converter processes.
	Procs Procs
	// Fleet reports the instances that may run.
	Fleet Fleet
	// Memory reports the free RAM.
	Memory Memory
	// System names the system of the memory counters, as a vitals sample does. Nil means Windows.
	System func() apitypes.MemorySystem
	// FreeSpace returns the free bytes of the folder.
	FreeSpace func(dir string) (uint64, error)
	// Guard keeps the system awake during a job. Nil means NoGuard.
	Guard Guard
	// Verify checks a pack. Nil means Verify.
	Verify func(ctx context.Context, path string, onBytes func(done, total int64)) (*basaltpack.Info, error)
	// Events receives the job events. Nil sends none.
	Events events.Publisher
	// OnEnd is called once when a job ends. Nil does nothing.
	OnEnd func(apitypes.PrepJob)
	// Clock gives the time and the waits. Nil means the system clock.
	Clock Clock
	// Environ returns the environment of the caller. Nil means os.Environ.
	Environ func() []string
	// NewID returns the ID of a new job. Nil makes "p-" and 12 random hex digits.
	NewID func() string
	// Link makes a hard link. Nil means os.Link.
	Link func(oldname, newname string) error
	// RemoveAll removes a folder tree. Nil means os.RemoveAll.
	RemoveAll func(path string) error
	// BootID returns the text that names this run of the system, or an empty
	// text when the system needs none. Nil means proc.BootID.
	BootID func() (string, error)
	// Logger receives the messages of the service. Nil drops them.
	Logger *slog.Logger
}

// Service runs prep jobs. It runs one job at a time.
//
// mu is held for short steps only. No read of a model file, of the library or of
// the free space, and no call to the fleet, runs under it. The fleet asks Running
// while it holds its own lock, so Running takes no lock.
type Service struct {
	opts Options
	// file is the state file. While it is not read, no job starts and Recover
	// touches no process, work folder or link: see readAgainLocked.
	file    *store.File
	logsDir string
	// life ends when Close gives up its wait. The waits between two tries of a
	// removal end with it.
	life    context.Context
	endLife context.CancelFunc
	// settling ends when Close starts. A late settle of the state runs under it,
	// so Close does not wait for the settle. stopSettling cancels it.
	settling     context.Context
	stopSettling context.CancelFunc
	// after returns the channel of a wait. The read loop of a held state waits on it.
	after func(time.Duration) <-chan time.Time
	// readers counts the read loop of a held state.
	readers sync.WaitGroup
	// busy holds the ID of the job that a Start has reserved or that runs, or "".
	// It is written under mu and read without it.
	busy atomic.Pointer[string]
	// lingering holds the converters, and the known group members, of the pending
	// entries: jobs that ended while a process of theirs may still run. It is written
	// under mu and read without it.
	lingering atomic.Pointer[[]pendingProc]

	// boot names this run of the system. It is set once, in New.
	boot string
	// bootless is true when the system needs no boot ID: its creation stamps are
	// dates. It is false when the boot ID could not be read.
	bootless bool

	mu       sync.Mutex
	st       stateFile // guarded by mu
	cur      *job      // guarded by mu; nil when no job runs
	starting string    // guarded by mu; the ID that a Start reserved and has not committed, or ""
	closed   bool      // guarded by mu; true after Close, and then no job starts
	// foldNames is true when the file system ignores the case of a name, so the file
	// check compares the names of a checkpoint folder with their case folded. It is set
	// once, in New, from the platform.
	foldNames bool
}

// New returns a service with the options. It fails when the home folder is not
// absolute, or when a required dependency is nil.
func New(opts Options) (*Service, error) {
	if !filepath.IsAbs(opts.Layout.Home) {
		return nil, errors.New("prep: the home folder is not absolute")
	}
	switch {
	case opts.ModelsDir == nil:
		return nil, errors.New("prep: no models folder function")
	case opts.Sources == nil:
		return nil, errors.New("prep: no sources")
	case opts.Engines == nil:
		return nil, errors.New("prep: no engines")
	case opts.Converters == nil:
		return nil, errors.New("prep: no converters")
	case opts.Procs == nil:
		return nil, errors.New("prep: no processes")
	case opts.Fleet == nil:
		return nil, errors.New("prep: no fleet")
	case opts.Memory == nil:
		return nil, errors.New("prep: no memory")
	case opts.FreeSpace == nil:
		return nil, errors.New("prep: no free space function")
	}
	if opts.Guard == nil {
		opts.Guard = NoGuard{}
	}
	if opts.Verify == nil {
		opts.Verify = Verify
	}
	if opts.Clock == nil {
		opts.Clock = systemClock{}
	}
	if opts.Environ == nil {
		opts.Environ = os.Environ
	}
	if opts.NewID == nil {
		opts.NewID = randomID
	}
	if opts.Link == nil {
		opts.Link = os.Link
	}
	if opts.RemoveAll == nil {
		opts.RemoveAll = os.RemoveAll
	}
	opts.Logger = logger(opts.Logger)
	readBoot := opts.BootID
	if readBoot == nil {
		readBoot = proc.BootID
	}
	boot, bootErr := readBoot()
	if bootErr != nil {
		opts.Logger.Warn("the prep service cannot read the boot ID; a converter of an earlier run of the system is left alone", "error", bootErr.Error())
		boot = ""
	}
	life, endLife := context.WithCancel(context.Background())
	settling, stopSettling := context.WithCancel(life)
	return &Service{
		opts: opts,
		file: store.NewFile(filepath.Join(opts.Layout.StateDir(), "prep.json"), store.FileOptions{
			Damaged: store.MoveDamagedAside,
		}),
		logsDir:      filepath.Join(opts.Layout.LogsDir(), "prep"),
		life:         life,
		endLife:      endLife,
		settling:     settling,
		stopSettling: stopSettling,
		after:        opts.Clock.After,
		foldNames:    runtime.GOOS == "windows",
		boot:         boot,
		bootless:     bootErr == nil && boot == "",
	}, nil
}

// stampProves reports whether the process ID and the creation stamp of a running
// record name one process now. A stamp on Linux counts from the start of the
// system, so it needs an equal boot ID. A system that needs no boot ID has a date
// as its stamp. An unknown boot ID proves nothing.
func (s *Service) stampProves(r *running) bool {
	if s.bootless {
		return r.Boot == ""
	}
	return s.boot != "" && r.Boot == s.boot
}

// fromEarlierBoot reports whether the converter of a running record started in an
// earlier run of the system. Such a converter has ended, whatever runs under its
// ID now.
func (s *Service) fromEarlierBoot(r *running) bool {
	return r.Boot != "" && s.boot != "" && r.Boot != s.boot
}

// randomID returns a job ID: "p-" and 12 random hex digits.
func randomID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "p-" + hex.EncodeToString(b[:])
}

// errClosed is the error of a start or a commit that meets Close. It occurs only
// while the daemon stops, so no caller outside the package tells it apart.
var errClosed = errors.New("prep: the service is closed")

// Running reports whether a job is reserved or runs, and the ID of that job. A job
// whose converter, or a known process of its group, did not stop counts as running
// for as long as the system reports that process alive. Running takes no lock of
// the service, so the fleet may call it while it holds its own. Procs.Alive asks
// the system and calls neither the fleet nor prep. A start that checks and is then
// refused holds the slot while it checks, so Running is true for that time too.
func (s *Service) Running() (busy bool, job string) {
	if p := s.busy.Load(); p != nil && *p != "" {
		return true, *p
	}
	if l := s.lingering.Load(); l != nil {
		for _, pp := range *l {
			if s.opts.Procs.Alive(pp.process) {
				return true, pp.jobID
			}
		}
	}
	return false, ""
}

// setBusyLocked records the job that is reserved or runs, or "" for none. The
// caller holds s.mu.
func (s *Service) setBusyLocked(id string) { s.busy.Store(&id) }

// setLingeringLocked records the converters and the known members of the pending
// entries. The caller holds s.mu.
func (s *Service) setLingeringLocked() {
	var out []pendingProc
	for _, r := range s.st.Pending {
		out = append(out, pendingProcs(r)...)
	}
	s.lingering.Store(&out)
}

// busyJobLocked returns the ID of the job that runs or is reserved, or "". The
// caller holds s.mu.
func (s *Service) busyJobLocked() string {
	if s.cur != nil {
		return s.cur.view.ID
	}
	return s.starting
}

// pendingProc is the converter of a pending entry, as a check reads it.
type pendingProc struct {
	jobID   string
	process proc.Identity
}

// stateView is what the checks of a start read from the state. It is copied
// under s.mu, so the slow checks run without the lock.
type stateView struct {
	// busyJob is the job that runs or is reserved, or "".
	busyJob string
	// pending are the converters of the pending entries that name one.
	pending []pendingProc
	// history is a copy of the ended jobs.
	history []Record
}

// viewLocked copies the state that the checks read. The caller holds s.mu.
func (s *Service) viewLocked() stateView {
	v := stateView{busyJob: s.busyJobLocked(), history: append([]Record(nil), s.st.History...)}
	for _, r := range s.st.Pending {
		v.pending = append(v.pending, pendingProcs(r)...)
	}
	return v
}

// Recover settles the work of a daemon that stopped during a job. It runs once,
// before the service is offered, and it refuses to run while a job runs or is
// reserved.
//
// It acts only on the entries that the state file names. Each entry must name a
// folder that the job ID and the models folder give. A converter that still runs
// is stopped first, when the record proves it. A folder that is still there after
// that is left, and logged.
// A folder under .spork-prep that the state does not name is never removed: it
// may belong to another Spork that shares the models folder.
//
// It holds s.mu throughout. It runs before the service is offered, so no Close or
// Cancel waits on it.
func (s *Service) Recover(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur != nil || s.starting != "" {
		return errors.New("prep: a job runs; recovery waits for its end")
	}
	var st stateFile
	var raw []byte
	err := s.file.Read(decodeStateKeeping(&st, &raw))
	var damaged *store.DamagedError
	switch {
	case err == nil, errors.Is(err, fs.ErrNotExist):
	case errors.As(err, &damaged):
		s.opts.Logger.Warn("the prep state is damaged, so it was moved aside and starts empty", "file", s.file.Name(), "moved_to", damaged.MovedTo, "error", errors.Unwrap(err))
		s.logLostConverters(raw)
		st = stateFile{}
	default:
		// Nothing else is touched while the state is unknown: no process, work
		// folder or link. A start is refused until a read settles the state.
		s.opts.Logger.Warn("the prep state cannot be read, so Spork changes nothing in the file until it can", "file", s.file.Name(), "error", errors.Unwrap(err))
		s.readers.Add(1)
		go s.readUntilKnown()
		return err
	}
	return s.settleAll(ctx, st)
}

// lateSettle is the limit of the late settle of the state, which
// readAgainLocked runs under the lock of the service.
const lateSettle = 5 * time.Second

// unreadRetry is the time between two tries to read a state that was not read.
// A try is made without a request, so the fleet learns of a converter of an
// earlier run.
const unreadRetry = 2 * time.Second

// readUntilKnown tries the state file again every unreadRetry, while it is not
// read. It ends when the state is known, or when Close starts. Recover starts it
// once, when the state is not read.
func (s *Service) readUntilKnown() {
	defer s.readers.Done()
	for {
		select {
		case <-s.settling.Done():
			return
		case <-s.after(unreadRetry):
		}
		s.mu.Lock()
		err := s.knownLocked()
		s.mu.Unlock()
		if err == nil {
			return
		}
	}
}

// logLostConverters logs the converters that a damaged state names. It signals
// no process: a damaged file proves nothing about the process ID that it holds.
func (s *Service) logLostConverters(data []byte) {
	found, readable := lostConverters(data)
	for _, r := range found {
		if s.fromEarlierBoot(r) || !s.opts.Procs.Alive(r.Process) {
			continue
		}
		attrs := []any{"pid", r.Process.PID}
		if jobFolder.MatchString(r.JobID) {
			attrs = append(attrs, "job", r.JobID)
		}
		s.opts.Logger.Warn("the damaged prep state names a converter that may still run; Spork does not stop it; end it if it is the converter", attrs...)
	}
	if !readable {
		s.opts.Logger.Warn("the damaged prep state cannot name a converter, so a converter of an earlier run may still run")
	}
}

// knownLocked tries the state file again when it was not read. It returns nil
// when the state is known, and the *store.NotReadError of the file when it is
// not. The caller holds s.mu.
func (s *Service) knownLocked() error {
	s.readAgainLocked()
	return s.file.Unread()
}

// readAgainLocked tries to read the state file again when it was not read. It
// returns at once when the state is settled, when the service is closed and
// when a job runs or is reserved. When the try settles the state, the entries
// that the state names are settled under the lock, with a limit of lateSettle.
// The caller holds s.mu.
func (s *Service) readAgainLocked() {
	if s.closed || s.settling.Err() != nil || s.cur != nil || s.starting != "" || s.file.Unread() == nil {
		return
	}
	var st stateFile
	var raw []byte
	settled, err := s.file.Retry(decodeStateKeeping(&st, &raw))
	if !settled {
		return
	}
	var damaged *store.DamagedError
	switch {
	case err == nil:
		s.opts.Logger.Info("the prep state can be read again", "file", s.file.Name())
	case errors.Is(err, fs.ErrNotExist):
		st = stateFile{}
	case errors.As(err, &damaged):
		s.opts.Logger.Warn("the prep state is damaged, so it was moved aside and starts empty", "file", s.file.Name(), "moved_to", damaged.MovedTo, "error", errors.Unwrap(err))
		s.logLostConverters(raw)
		st = stateFile{}
	}
	ctx, cancel := context.WithTimeout(s.settling, lateSettle)
	defer cancel()
	if err := s.settleAll(ctx, st); err != nil {
		s.opts.Logger.Warn("save the prep state after it was read again", "file", s.file.Name(), "error", err)
	}
}

// settleAll settles the entries of the state st, then keeps st as the state
// and saves it. It sends the last event of the job that was running. The caller
// holds s.mu.
func (s *Service) settleAll(ctx context.Context, st stateFile) error {
	dir := s.opts.ModelsDir()
	names := map[string]bool{}
	if st.Running != nil {
		names[st.Running.JobID] = true
	}
	for _, r := range st.Pending {
		names[r.JobID] = true
	}

	running := st.Running
	st.Running = nil
	if running != nil && s.settle(ctx, dir, running, &st) {
		st.Pending = append(st.Pending, running)
	}
	pending := st.Pending
	st.Pending = nil
	for _, r := range pending {
		if s.settle(ctx, dir, r, nil) {
			st.Pending = append(st.Pending, r)
		}
	}
	s.removeLinkProbes(dir)
	s.logUnnamed(dir, names)
	s.st = st
	s.setLingeringLocked()
	err := saveState(s.file, st)
	// The job that ran when the daemon stopped ends here, so its last event goes
	// out now. settle has just written its record, which is the newest one. The
	// jobs that ended before send nothing.
	if running != nil && len(st.History) > 0 && s.opts.Events != nil {
		s.opts.Events.Publish(apitypes.TopicPrepJobFinished, jobFromRecord(st.History[len(st.History)-1]))
	}
	return err
}

// settle acts on one entry of the state. It returns true when the entry must
// wait for a later Recover. When st is not nil, the entry was a running job, and
// its history record goes into st.
//
// The order matters. A converter that the state names is stopped first, whatever
// the folders look like: a converter that runs untracked is worse than a folder
// that stays. The record of a running job comes next. The folder is removed last,
// and only when the proofs hold for the models folder that is set now.
func (s *Service) settle(ctx context.Context, dir string, r *running, st *stateFile) (keep bool) {
	log := s.opts.Logger
	// A converter of another run of the system has ended. It is not asked and not
	// stopped: its ID can belong to another process now.
	if r.Process != (proc.Identity{}) && s.fromEarlierBoot(r) {
		log.Info("the converter of a prep job ended with an earlier run of the system", "job", r.JobID)
		r.Process, r.Boot = proc.Identity{}, ""
	}
	// A converter that the record does not prove is never signalled. When it runs,
	// the entry waits, as a converter that did not stop does. When it does not run,
	// nothing is left to stop.
	if r.Process != (proc.Identity{}) && !s.stampProves(r) {
		if s.opts.Procs.Alive(r.Process) {
			log.Warn("the converter of an unfinished prep job may still run, and Spork cannot prove that the process is its own; end it if it is the converter",
				"job", r.JobID, "pid", r.Process.PID)
			s.recordInterrupted(r, st, r.Published)
			return true
		}
		if r.Process.Group != "" {
			log.Warn("cannot check for processes that the converter started; they are left alone", "job", r.JobID)
		}
		r.Process = proc.Identity{}
	}
	// The group can hold processes also when the first process has ended.
	if r.Process != (proc.Identity{}) && (r.Process.Group != "" || s.opts.Procs.Alive(r.Process)) {
		stopped := true
		err := s.opts.Procs.Stop(ctx, r.Process, proc.StopOptions{})
		if s.groupNotChecked(r.JobID, err) {
			err = nil
		}
		if err != nil {
			log.Warn("stop the converter of an unfinished prep job", "job", r.JobID, "error", err)
			stopped = false
		} else if s.opts.Procs.Alive(r.Process) {
			log.Warn("the converter of an unfinished prep job still runs; its entry waits", "job", r.JobID)
			stopped = false
		}
		if !stopped {
			// The record is written now: the entry waits as pending, and a later
			// Recover settles a pending entry without a record.
			s.recordInterrupted(r, st, r.Published)
			return true
		}
	}

	complete := r.Published || packComplete(r)
	s.recordInterrupted(r, st, complete)

	if !jobFolder.MatchString(r.JobID) {
		log.Warn("drop a prep entry whose job ID is not valid")
		return false
	}
	if dir == "" || !filepath.IsAbs(dir) || r.WorkDir != filepath.Join(dir, workFolder, r.JobID) {
		log.Warn("drop a prep entry whose folder is not the one the models folder gives",
			"job", r.JobID, "folder", filepath.Base(r.WorkDir))
		return false
	}
	if !complete {
		for _, t := range r.Targets {
			if filepath.Dir(t) != filepath.Clean(dir) {
				log.Warn("skip a pack name outside the models folder", "job", r.JobID)
				continue
			}
			removeOwnLink(t, filepath.Join(r.WorkDir, "out", filepath.Base(t)))
		}
	}
	err := s.removeWork(ctx, dir, r.JobID, r.WorkDir)
	switch {
	case err == nil:
		return false
	case errors.Is(err, errUnsafeFolder):
		log.Warn("refuse to remove a prep folder", "job", r.JobID, "folder", filepath.Base(r.WorkDir))
		return false
	default:
		log.Warn("the prep work folder stays until the next start", "job", r.JobID, "error", err)
		return true
	}
}

// recordInterrupted adds the history record of a job that was running when the
// daemon stopped. st is nil for a pending entry, whose record exists already. A
// complete pack makes the record done.
func (s *Service) recordInterrupted(r *running, st *stateFile, complete bool) {
	if st == nil {
		return
	}
	rec := r.Record
	rec.EndedAt = s.opts.Clock.Now()
	rec.State = apitypes.PrepJobInterrupted
	rec.Code = apitypes.PrepFailureInterrupted
	if complete {
		rec.State = apitypes.PrepJobDone
		rec.Code = ""
		rec.OutputFiles = r.Targets
		rec.PackBytes, rec.Sections = packSize(r)
	}
	st.History = appendHistory(st.History, rec)
}

// packComplete reports whether every linked name of a job exists and is the same
// file as its work copy, and the first part reads as a complete pack. A crash
// after the last link and before the save of Published leaves exactly this state.
// It reads the header of the pack only; it does not hash the sections.
func packComplete(r *running) bool {
	if len(r.Targets) == 0 {
		return false
	}
	for _, t := range r.Targets {
		ti, err := os.Stat(t)
		if err != nil {
			return false
		}
		wi, err := os.Stat(filepath.Join(r.WorkDir, "out", filepath.Base(t)))
		if err != nil || !os.SameFile(ti, wi) {
			return false
		}
	}
	info, err := basaltpack.Read(context.Background(), r.Targets[0])
	return err == nil && info.Complete()
}

// packSize returns the stated size and the section count of a pack that
// packComplete accepted. It returns zeros when the header cannot be read.
func packSize(r *running) (bytes int64, sections int) {
	info, err := basaltpack.Read(context.Background(), r.Targets[0])
	if err != nil {
		return 0, 0
	}
	return info.StatedBytes, len(info.Sections)
}

// logUnnamed logs once how many folders under .spork-prep the state does not name.
// It removes none of them.
func (s *Service) logUnnamed(dir string, names map[string]bool) {
	if dir == "" || !filepath.IsAbs(dir) {
		return
	}
	entries, err := os.ReadDir(filepath.Join(dir, workFolder))
	if err != nil {
		return
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() && jobFolder.MatchString(e.Name()) && !names[e.Name()] {
			n++
		}
	}
	if n > 0 {
		s.opts.Logger.Info("leave prep folders that this state does not name", "count", n)
	}
}

// Overview returns the state of prep that the workbench shows.
func (s *Service) Overview(ctx context.Context) (apitypes.PrepOverview, error) {
	s.mu.Lock()
	if err := s.knownLocked(); err != nil {
		s.mu.Unlock()
		return apitypes.PrepOverview{}, err
	}
	jobs := s.jobsLocked()
	s.mu.Unlock()
	eng := s.engine(ctx)
	srcs, err := s.opts.Sources.List(ctx)
	if err != nil {
		return apitypes.PrepOverview{}, fmt.Errorf("list the models: %w", err)
	}
	ov := apitypes.PrepOverview{
		Engine:  apitypes.PrepEngine{Version: eng.Version, Converter: s.converterState(eng)},
		Recipes: recipeWire(),
		Sources: []apitypes.PrepSource{},
		Jobs:    jobs,
	}
	for _, src := range srcs {
		ids := []string{}
		if usable(eng) {
			for _, r := range ForSource(src, eng.Version) {
				ids = append(ids, r.ID)
			}
		}
		ov.Sources = append(ov.Sources, apitypes.PrepSource{
			ModelID:      src.ModelID,
			Title:        src.Title,
			Source:       string(src.Kind),
			SizeBytes:    src.Bytes,
			Architecture: src.Architecture,
			Recipes:      ids,
		})
	}
	return ov, nil
}

// Plan returns what a start would do: its notices, its estimate and its blockers.
func (s *Service) Plan(ctx context.Context, req apitypes.PrepRequest) (apitypes.PrepPlan, error) {
	s.mu.Lock()
	if err := s.knownLocked(); err != nil {
		s.mu.Unlock()
		return apitypes.PrepPlan{}, err
	}
	v := s.viewLocked()
	s.mu.Unlock()
	pf, err := s.preflight(ctx, req, v)
	if err != nil {
		return apitypes.PrepPlan{}, err
	}
	return pf.plan, nil
}

// Start starts a job when no blocker stops it. The job runs in the background.
// The result is the job as it is at the start.
//
// Start reserves the one job slot under s.mu, runs every slow check without the
// lock, and commits the job under s.mu. A second Start while the slot is taken is
// refused at once with prep_job_running. The slot is given back on every path that
// does not commit the job, also when a check panics.
func (s *Service) Start(ctx context.Context, req apitypes.PrepRequest) (apitypes.PrepJob, error) {
	id, v, err := s.reserve()
	if err != nil {
		return apitypes.PrepJob{}, err
	}
	defer s.release(id)
	j, err := s.prepare(ctx, req, id, v)
	if err != nil {
		return apitypes.PrepJob{}, err
	}
	return s.commit(ctx, j)
}

// reserve takes the one job slot and returns its job ID and the state that the
// checks read. It refuses after Close, and while a job runs or is reserved.
func (s *Service) reserve() (string, stateView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", stateView{}, errClosed
	}
	if busy := s.busyJobLocked(); busy != "" {
		return "", stateView{}, &Error{
			Code:    apitypes.CodePrepJobRunning,
			Message: blockerMessage(apitypes.CodePrepJobRunning),
			Detail:  map[string]any{"job": busy},
		}
	}
	// A start of a job needs the state. A state that cannot be read refuses the
	// start before the slot is taken.
	if err := s.knownLocked(); err != nil {
		return "", stateView{}, err
	}
	// The view is taken before the slot is marked, so the checks of this start do
	// not see their own reservation as a running job.
	v := s.viewLocked()
	id := s.opts.NewID()
	s.starting = id
	s.setBusyLocked(id)
	return id, v, nil
}

// release gives up the slot that reserve took for id. It does nothing once commit
// has taken the job, or when the slot is no longer id's.
func (s *Service) release(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.starting == id {
		s.starting = ""
		s.setBusyLocked("")
	}
}

// prepare runs the checks of a start without s.mu and builds the job. A blocker
// or a models folder that refuses a hard link is an *Error.
func (s *Service) prepare(ctx context.Context, req apitypes.PrepRequest, id string, v stateView) (*job, error) {
	pf, err := s.preflight(ctx, req, v)
	if err != nil {
		return nil, err
	}
	if len(pf.plan.Blockers) > 0 {
		b := pf.plan.Blockers[0]
		return nil, &Error{Code: b.Code, Message: blockerMessage(b.Code), Detail: b.Detail}
	}
	if err := s.checkLinks(pf.dir); err != nil {
		s.opts.Logger.Warn("the models folder cannot hold a pack that Spork publishes", "error", err)
		return nil, &Error{
			Code:    apitypes.CodePrepNoHardLink,
			Message: "The models folder cannot hold a pack that Spork publishes safely. Check its work folder and its volume.",
		}
	}
	started := s.opts.Clock.Now()
	workDir := filepath.Join(pf.dir, workFolder, id)
	return &job{
		pf: pf,
		view: apitypes.PrepJob{
			ID:            id,
			ModelID:       req.ModelID,
			SourceTitle:   pf.source.Title,
			RecipeID:      req.RecipeID,
			EngineVersion: pf.engine.Version,
			OutputName:    pf.name,
			State:         apitypes.PrepJobRunning,
			Phase:         apitypes.PrepPhasePreflight,
			LogTail:       []string{},
			Warnings:      []string{},
			StartedAt:     started,
		},
		run: &running{
			JobID:   id,
			WorkDir: workDir,
			Record: Record{
				JobID:         id,
				RecipeID:      req.RecipeID,
				EngineVersion: pf.engine.Version,
				ModelID:       req.ModelID,
				SourceTitle:   pf.source.Title,
				SourceFiles:   stampFiles(pf.source.Files),
				SourceBytes:   pf.source.Bytes,
				OutputName:    pf.name,
				State:         apitypes.PrepJobRunning,
				StartedAt:     started,
			},
		},
		done: make(chan struct{}),
	}, nil
}

// commit saves the job as the running one and starts it. It refuses after Close.
// The caller has reserved the slot for the job's ID.
func (s *Service) commit(ctx context.Context, j *job) (apitypes.PrepJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return apitypes.PrepJob{}, errClosed
	}
	s.st.Running = j.run
	if err := saveState(s.file, s.st); err != nil {
		s.st.Running = nil
		return apitypes.PrepJob{}, err
	}
	jobCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	j.cancel = cancel
	s.starting = ""
	s.cur = j
	s.publishLocked(j, true)
	go s.runJob(jobCtx, j)
	return cloneJob(j.view), nil
}

// checkLinks makes two files in the .spork-prep folder and links one to the other,
// then removes both. A models folder that refuses a hard link cannot hold a pack that
// Spork publishes. Spork does not fall back to a rename: a rename can replace a file.
func (s *Service) checkLinks(dir string) error {
	if err := checkWorkArea(dir); err != nil {
		return err
	}
	root := filepath.Join(dir, workFolder)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	suffix := randomID()
	a := filepath.Join(root, linkProbePrefix+suffix+"-a")
	b := filepath.Join(root, linkProbePrefix+suffix+"-b")
	if err := os.WriteFile(a, nil, 0o600); err != nil {
		return err
	}
	defer func() {
		_ = os.Remove(a)
		_ = os.Remove(b)
	}()
	return s.opts.Link(a, b)
}

// Jobs lists the running job first, then the ended jobs, newest first.
func (s *Service) Jobs(context.Context) (apitypes.PrepJobList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.knownLocked(); err != nil {
		return apitypes.PrepJobList{}, err
	}
	return apitypes.PrepJobList{Jobs: s.jobsLocked()}, nil
}

// Cancel stops the running job, removes its partial pack, and returns the job as it
// ended. It refuses a job that has ended and an ID that is unknown. While the state
// is not read, it answers the error of the file for any other ID.
func (s *Service) Cancel(ctx context.Context, id string) (apitypes.PrepJob, error) {
	s.mu.Lock()
	if s.cur == nil || s.cur.view.ID != id {
		if err := s.knownLocked(); err != nil {
			s.mu.Unlock()
			return apitypes.PrepJob{}, err
		}
		ended := s.historyHas(id)
		s.mu.Unlock()
		if ended {
			return apitypes.PrepJob{}, &Error{Code: apitypes.CodePrepJobEnded, Message: "The job has already ended."}
		}
		return apitypes.PrepJob{}, &Error{Code: apitypes.CodePrepJobNotFound, Message: "No job has this ID."}
	}
	j := s.cur
	j.cancel()
	s.mu.Unlock()
	select {
	case <-j.done:
	case <-ctx.Done():
		return apitypes.PrepJob{}, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneJob(j.final), nil
}

// Close stops new starts, cancels the running job and waits for its end. It returns
// the error of ctx when ctx ends first. The waits between the removal tries of the
// job end then too.
func (s *Service) Close(ctx context.Context) error {
	defer s.endLife()
	// A late settle of the state holds the lock. It ends first, so Close does not
	// wait for it. Its entries stay pending for the next start.
	s.stopSettling()
	s.mu.Lock()
	s.closed = true
	j := s.cur
	if j == nil {
		s.mu.Unlock()
		return nil
	}
	j.cancel()
	s.mu.Unlock()
	select {
	case <-j.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// engine returns the default Basalt copy. A failure to read it is logged, and
// the copy counts as missing. The version has no leading v, so that every later
// step finds the pins and the recipes by the same key.
func (s *Service) engine(ctx context.Context) Engine {
	eng, err := s.opts.Engines.Basalt(ctx)
	if err != nil {
		s.opts.Logger.Warn("read the Basalt copy for prep", "error", err)
		return Engine{}
	}
	eng.Version = versionOf(eng.Version)
	return eng
}

// versionOf returns the version of a Basalt copy without the surrounding space
// and one leading v. Basalt reports its version with the v, and the pins and the
// recipes are keyed without it.
func versionOf(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

// usable reports whether the copy can run a conversion.
func usable(eng Engine) bool { return eng.Version != "" && eng.Healthy }

// converterState returns the state of the converter for the copy.
func (s *Service) converterState(eng Engine) string {
	if !usable(eng) {
		return apitypes.PrepConverterNoEngine
	}
	return s.opts.Converters.State(eng.Version, eng)
}

// preflight is the result of the checks of a start.
type preflight struct {
	recipe   Recipe
	source   Source
	engine   Engine
	dir      string // the models folder, or "" when none is usable
	name     string // the stem of the pack
	estimate int64  // the expected pack size
	plan     apitypes.PrepPlan
}

// preflight runs the checks of a start and returns the plan. It runs without s.mu:
// v is the state that it reads. Each blocker has its code, and the blockers come in
// the order of the plan.
func (s *Service) preflight(ctx context.Context, req apitypes.PrepRequest, v stateView) (preflight, error) {
	r, ok := RecipeByID(req.RecipeID)
	if !ok {
		return preflight{}, &Error{Code: apitypes.CodePrepRecipeNotFound, Message: "Spork has no recipe with this ID."}
	}
	src, err := s.opts.Sources.Get(ctx, req.ModelID)
	if errors.Is(err, ErrSourceNotFound) {
		return preflight{}, &Error{Code: apitypes.CodePrepSourceNotFound, Message: "The model is not in the library."}
	}
	if err != nil {
		return preflight{}, fmt.Errorf("read the model: %w", err)
	}
	eng := s.engine(ctx)
	name := OutputName(src)
	estimate := estimateBytes(src.Bytes, r.SizeFactor)
	pf := preflight{recipe: r, source: src, engine: eng, name: name, estimate: estimate}
	p := &pf.plan
	p.ModelID = req.ModelID
	p.RecipeID = req.RecipeID
	p.EngineVersion = eng.Version
	p.OutputName = name
	p.SourceBytes = src.Bytes
	p.EstimateBytes = estimate
	p.NeedRAMBytes = r.MinFreeRAM
	p.Command = []string{}
	p.Notices = []string{apitypes.PrepNoticeNoDrafter}
	p.Blockers = []apitypes.PrepBlocker{}
	if !r.Measured {
		p.Notices = append(p.Notices, apitypes.PrepNoticeUnmeasuredRecipe)
	}

	// A model file that is missing or unreadable stops the start.
	file, fileBad := unreadable(src)
	if fileBad {
		block(p, apitypes.CodePrepSourceUnreadable, map[string]any{"file": file})
	}
	// The source comes before the copy, because it is about the model and needs
	// no Basalt. A checkpoint's config.json is read only when its files are readable.
	fits := r.Source == src.Kind && slices.Contains(r.Architectures, src.Architecture)
	configBlocked := false
	var cfg checkpointConfig
	switch {
	case fits && !r.Config.isZero() && !fileBad:
		var err error
		if cfg, err = readCheckpointConfig(src.Path); err != nil {
			s.opts.Logger.Debug("config.json of a checkpoint cannot be read", "step", configStep(err), "model_id", req.ModelID)
			block(p, apitypes.CodePrepSourceUnreadable, map[string]any{"file": "config.json"})
			configBlocked = true
		} else if code, detail := checkConfig(r.Config, cfg); code != "" {
			block(p, code, detail)
			configBlocked = true
		}
	case r.refusesGGUF(src, eng.Version):
		block(p, apitypes.CodePrepSourceNotNVFP4, map[string]any{
			"need":  needOf(r.Config.Quant),
			"found": apitypes.PrepFoundGGUF,
		})
	}
	// The files of a checkpoint come after its config, and only when the config passed.
	// A folder that cannot be listed is not judged here: the converter reports it.
	if fits && !fileBad && !configBlocked && !r.Files.isZero() {
		code, detail, err := checkSource(ctx, src.Path, r, cfg, eng.Version, s.foldNames)
		if err != nil {
			// A canceled request is not a folder that cannot be judged: the start stops here,
			// so no job runs for a request that its caller has given up.
			if ctxErr := ctx.Err(); ctxErr != nil {
				return preflight{}, fmt.Errorf("check the files of the checkpoint: %w", ctxErr)
			}
			s.opts.Logger.Debug("the folder of a checkpoint cannot be judged", "model_id", req.ModelID)
		} else if code != "" {
			block(p, code, detail)
		}
	}
	state := s.converterState(eng)
	if state == apitypes.PrepConverterDownload {
		p.Notices = append(p.Notices, apitypes.PrepNoticeConverterDownload)
	}
	// The copy, its version and the recipe. When no recipe of this kind supports the version,
	// the version is the reason, and the model is not. A GGUF file that the recipe refuses gets
	// its own blocker above, so it gets no second one here.
	known := slices.Contains(r.EngineVersions, eng.Version)
	switch {
	case !usable(eng):
		block(p, apitypes.CodePrepNoEngine, nil)
	case known && !fits && !r.refusesGGUF(src, eng.Version):
		block(p, apitypes.CodePrepRecipeNotForSource, nil)
	}
	// The converter. It is not checked without a copy.
	if usable(eng) && (!known || state == apitypes.PrepConverterNotSupported) {
		block(p, apitypes.CodePrepConverterMissing, map[string]any{"version": eng.Version})
	}
	// One job at a time. A pending entry whose process may still run counts too.
	if v.busyJob != "" {
		block(p, apitypes.CodePrepJobRunning, map[string]any{"job": v.busyJob})
	}
	for _, pp := range v.pending {
		if s.opts.Procs.Alive(pp.process) {
			block(p, apitypes.CodePrepJobRunning, map[string]any{"job": pp.jobID})
			break
		}
	}
	// The models folder, the name, and no pack with the name.
	pf.dir = s.opts.ModelsDir()
	if pf.dir == "" || !filepath.IsAbs(pf.dir) {
		block(p, apitypes.CodePrepNoModelsFolder, nil)
		pf.dir = ""
	} else {
		p.OutputPath = filepath.Join(pf.dir, name+".basalt")
		if isDeviceName(name) {
			block(p, apitypes.CodePrepNameReserved, map[string]any{"name": name})
		} else if packExists(pf.dir, name) {
			block(p, apitypes.CodePrepOutputExists, map[string]any{"name": name})
		}
	}
	// No instance may run.
	busy := s.opts.Fleet.Busy()
	p.LoadedModels = busy
	if busy > 0 {
		block(p, apitypes.CodePrepModelLoaded, map[string]any{"instances": busy})
	}
	// Free RAM. The floor is not measured on Linux, so a low reading gives a
	// notice, not a blocker, and the need is not known.
	linux := s.opts.System != nil && s.opts.System() == apitypes.MemorySystemLinux
	if linux {
		p.NeedRAMBytes = 0
	}
	if avail, known := s.opts.Memory.AvailableRAM(); known {
		p.AvailableRAMBytes = &avail
		if avail < r.MinFreeRAM {
			if linux {
				p.Notices = append(p.Notices, apitypes.PrepNoticeRAMFloorUnmeasured)
			} else {
				block(p, apitypes.CodePrepRAMLow, map[string]any{"available_bytes": avail, "need_bytes": r.MinFreeRAM})
			}
		}
	} else {
		p.Notices = append(p.Notices, apitypes.PrepNoticeRAMUnknown)
	}
	// Free space in the models folder.
	p.NeedFreeBytes = needBytes(estimate)
	if pf.dir != "" {
		free, err := s.opts.FreeSpace(pf.dir)
		if err != nil {
			p.Notices = append(p.Notices, apitypes.PrepNoticeSpaceUnknown)
		} else {
			f := int64(min(free, math.MaxInt64))
			p.FreeBytes = &f
			if f < p.NeedFreeBytes {
				block(p, apitypes.CodePrepNoSpace, map[string]any{"free_bytes": f, "need_bytes": p.NeedFreeBytes})
			}
		}
	}
	p.EstimateSeconds = estimateSeconds(v.history, r.ID, src.Bytes)
	p.Command = s.command(pf, state)
	return pf, nil
}

// estimateBytes returns the expected pack size: the source size times the factor.
// It is never negative, and it stops at half the largest int64, so the sums that
// follow cannot overflow.
func estimateBytes(src int64, factor float64) int64 {
	if src <= 0 || !(factor > 0) {
		return 0
	}
	f := float64(src) * factor
	if f >= math.MaxInt64/2 {
		return math.MaxInt64 / 2
	}
	return int64(f)
}

// needBytes returns the free space that a start needs: the estimate, a tenth of
// it, and the margin. The sum stops at the largest int64.
func needBytes(estimate int64) int64 {
	if estimate < 0 {
		estimate = 0
	}
	tenth := estimate / 10
	if estimate > math.MaxInt64-tenth-spaceMargin {
		return math.MaxInt64
	}
	return estimate + tenth + spaceMargin
}

// unreadable reports the base name of the first file of the model that is missing or
// cannot be opened for reading. A model with no file at all is unreadable.
func unreadable(src Source) (string, bool) {
	if len(src.Files) == 0 {
		return filepath.Base(src.Path), true
	}
	for _, f := range src.Files {
		fh, err := os.Open(f)
		if err != nil {
			return filepath.Base(f), true
		}
		_ = fh.Close()
	}
	return "", false
}

// block adds a blocker. A nil detail becomes an empty object, which the wire needs.
func block(p *apitypes.PrepPlan, code string, detail map[string]any) {
	if detail == nil {
		detail = map[string]any{}
	}
	p.Blockers = append(p.Blockers, apitypes.PrepBlocker{Code: code, Detail: detail})
}

// command returns the converter command line of the plan. It is empty when the
// copy is not usable or the recipe does not fit the source.
func (s *Service) command(pf preflight, state string) []string {
	if !usable(pf.engine) || pf.dir == "" || state == apitypes.PrepConverterNoEngine {
		return []string{}
	}
	args, err := BuildArgs(pf.recipe, Inputs{Source: pf.source, Out: pf.plan.OutputPath, Name: pf.name})
	if err != nil {
		return []string{}
	}
	return append(append([]string{pf.engine.Python}, interpreterFlags()...), append([]string{"<converter>"}, args...)...)
}

// estimateSeconds returns the time that the done jobs of the recipe took for a
// source of this size, from their rate. It returns nil when no job of the recipe
// is done.
func estimateSeconds(history []Record, recipeID string, bytes int64) *int64 {
	var srcBytes int64
	var secs float64
	for _, rec := range history {
		if rec.State == apitypes.PrepJobDone && rec.RecipeID == recipeID {
			srcBytes += rec.SourceBytes
			secs += rec.Seconds
		}
	}
	if srcBytes <= 0 || secs <= 0 {
		return nil
	}
	est := float64(bytes) * secs / float64(srcBytes)
	if math.IsNaN(est) || est < 0 {
		est = 0
	}
	if est >= 1<<62 {
		limit := int64(math.MaxInt64 / 2)
		return &limit
	}
	out := int64(math.Round(est))
	return &out
}

// packExists reports whether a pack with the stem is in dir: the one-file name or
// the first part of a split pack.
func packExists(dir, name string) bool {
	for _, base := range []string{name + ".basalt", name + "-01.basalt"} {
		if _, err := os.Lstat(filepath.Join(dir, base)); err == nil {
			return true
		}
	}
	return false
}

// stampFiles records the size and time of each file.
func stampFiles(files []string) []FileStamp {
	out := []FileStamp{}
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			continue
		}
		out = append(out, FileStamp{Path: f, Bytes: st.Size(), ModTime: st.ModTime()})
	}
	return out
}

// blockerMessage returns the message of a blocker code. It names no path.
func blockerMessage(code string) string {
	switch code {
	case apitypes.CodePrepNoEngine:
		return "Install Basalt before you convert a model."
	case apitypes.CodePrepRecipeNotForSource:
		return "This recipe does not convert this model."
	case apitypes.CodePrepConverterMissing:
		return "Spork has no converter for this version of Basalt."
	case apitypes.CodePrepJobRunning:
		return "A conversion is already running."
	case apitypes.CodePrepNoModelsFolder:
		return "Set an absolute models folder before you convert a model."
	case apitypes.CodePrepOutputExists:
		return "A pack with this name is already in the models folder."
	case apitypes.CodePrepNameReserved:
		return "This name is a reserved Windows device name. Rename the model file."
	case apitypes.CodePrepSourceUnreadable:
		return "A file of the model is missing or cannot be read."
	case apitypes.CodePrepSourceNotNVFP4:
		return "This recipe converts only an NVFP4 checkpoint."
	case apitypes.CodePrepSourceShapeUnsupported:
		return "The converter does not support this size of the model family."
	case apitypes.CodePrepSourceFileMissing:
		return "The checkpoint folder lacks a file that the converter needs."
	case apitypes.CodePrepSourceDraftHeadUnused:
		return "The draft head of the checkpoint is in a weights file that the converter does not use."
	case apitypes.CodePrepSourceVisionMissing:
		return "The checkpoint has no vision part, and the converter needs one."
	case apitypes.CodePrepSourceVisionUnsupported:
		return "The converter does not take the vision_config of config.json."
	case apitypes.CodePrepSourcePreprocessorInvalid:
		return "The converter cannot use preprocessor_config.json of the checkpoint."
	case apitypes.CodePrepSourceVisionTensor:
		return "The converter cannot use a vision tensor of the checkpoint."
	case apitypes.CodePrepModelLoaded:
		return "Unload the models before you convert a model."
	case apitypes.CodePrepRAMLow:
		return "There is not enough free memory to convert this model."
	case apitypes.CodePrepNoSpace:
		return "There is not enough free space to convert this model."
	default:
		return "The conversion cannot start."
	}
}

// recipeWire returns the recipe table in the wire form.
func recipeWire() []apitypes.PrepRecipe {
	out := []apitypes.PrepRecipe{}
	for _, r := range Recipes() {
		out = append(out, apitypes.PrepRecipe{
			ID:             r.ID,
			Source:         string(r.Source),
			Architectures:  r.Architectures,
			EngineVersions: r.EngineVersions,
			Measured:       r.Measured,
			FieldNotes:     r.FieldNotes,
		})
	}
	return out
}

// jobsLocked lists the running job first and then the history, newest first, at
// most maxListed. The caller holds s.mu.
func (s *Service) jobsLocked() []apitypes.PrepJob {
	out := []apitypes.PrepJob{}
	if s.cur != nil {
		out = append(out, cloneJob(s.cur.view))
	}
	for i := len(s.st.History) - 1; i >= 0 && len(out) < maxListed; i-- {
		out = append(out, jobFromRecord(s.st.History[i]))
	}
	return out
}

// historyHas reports whether the history holds the job. The caller holds s.mu.
func (s *Service) historyHas(id string) bool {
	for _, rec := range s.st.History {
		if rec.JobID == id {
			return true
		}
	}
	return false
}

// jobFromRecord returns the wire form of an ended job. Its phase and its log are
// empty.
func jobFromRecord(rec Record) apitypes.PrepJob {
	ended := rec.EndedAt
	job := apitypes.PrepJob{
		ID:            rec.JobID,
		ModelID:       rec.ModelID,
		SourceTitle:   rec.SourceTitle,
		RecipeID:      rec.RecipeID,
		EngineVersion: rec.EngineVersion,
		OutputName:    rec.OutputName,
		State:         rec.State,
		Code:          rec.Code,
		Message:       rec.Message,
		PackBytes:     rec.PackBytes,
		StartedAt:     rec.StartedAt,
		EndedAt:       &ended,
		LogTail:       []string{},
		Warnings:      []string{},
	}
	if len(rec.OutputFiles) > 0 {
		job.OutputPath = rec.OutputFiles[0]
	}
	if rec.State == apitypes.PrepJobDone {
		job.Warnings = []string{apitypes.PrepWarningSlowerPack}
	}
	return job
}

// cloneJob returns a copy of v that shares no slice or pointer with it.
func cloneJob(v apitypes.PrepJob) apitypes.PrepJob {
	v.LogTail = append([]string{}, v.LogTail...)
	v.Warnings = append([]string{}, v.Warnings...)
	if v.EndedAt != nil {
		t := *v.EndedAt
		v.EndedAt = &t
	}
	return v
}

// appendHistory adds rec to the history, newest last, and keeps maxHistory records.
func appendHistory(h []Record, rec Record) []Record {
	h = append(h, rec)
	if len(h) > maxHistory {
		h = h[len(h)-maxHistory:]
	}
	return h
}

// linkProbePrefix starts the names of the two files of the link probe. Recover
// removes the leftovers with this prefix.
const linkProbePrefix = ".linkcheck-"

// checkWorkArea refuses a .spork-prep folder that is a link, a junction or another
// reparse point, or a plain file. It creates nothing, and a missing folder passes.
func checkWorkArea(dir string) error {
	err := plainDir(filepath.Join(dir, workFolder))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// removeLinkProbes removes the regular files with the link-probe prefix from the
// .spork-prep folder. It runs only when that folder is a plain folder. Folders
// and links with the prefix are left alone.
func (s *Service) removeLinkProbes(dir string) {
	if dir == "" || !filepath.IsAbs(dir) || checkWorkArea(dir) != nil {
		return
	}
	root := filepath.Join(dir, workFolder)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), linkProbePrefix) || !e.Type().IsRegular() {
			continue
		}
		if err := os.Remove(filepath.Join(root, e.Name())); err != nil {
			s.opts.Logger.Warn("remove a leftover of the link probe", "error", err)
		}
	}
}
