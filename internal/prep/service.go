package prep

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/models/basaltpack"
	"github.com/bambash/spork/internal/proc"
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
	// stopTimeout is the time that a cancel waits for the converter to end.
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

// jobFolder matches the name of a work folder that prep makes.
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
	// Environ returns the environment of the caller. Nil means os.Environ.
	Environ func() []string
	// Now returns the current time. Nil means time.Now.
	Now func() time.Time
	// NewID returns the ID of a new job. Nil makes "p-" and 12 random hex digits.
	NewID func() string
	// Logger receives the messages of the service. Nil drops them.
	Logger *slog.Logger
}

// Service runs prep jobs. It runs one job at a time.
type Service struct {
	opts      Options
	statePath string
	logsDir   string

	mu  sync.Mutex
	st  stateFile // guarded by mu
	cur *job      // guarded by mu; nil when no job runs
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
	if opts.Environ == nil {
		opts.Environ = os.Environ
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.NewID == nil {
		opts.NewID = randomID
	}
	opts.Logger = logger(opts.Logger)
	return &Service{
		opts:      opts,
		statePath: filepath.Join(opts.Layout.StateDir(), "prep.json"),
		logsDir:   filepath.Join(opts.Layout.LogsDir(), "prep"),
	}, nil
}

// randomID returns a job ID: "p-" and 12 random hex digits.
func randomID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "p-" + hex.EncodeToString(b[:])
}

// Recover cleans up after a daemon that stopped during a job. It runs once, before
// the service is offered. It stops a converter that still runs, removes the
// partial pack of an unfinished job, and removes the work folders that no job
// owns.
func (s *Service) Recover(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := loadState(s.statePath)
	if err != nil {
		s.opts.Logger.Warn("the prep state is unreadable; it starts empty", "error", err)
		st = stateFile{}
	}
	if r := st.Running; r != nil {
		s.recoverRunning(ctx, &st, r)
		st.Running = nil
	}
	s.removeStrayFolders()
	s.st = st
	return saveState(s.statePath, st)
}

// recoverRunning settles the job that was running when the daemon stopped. It
// appends its record to the history of st.
func (s *Service) recoverRunning(ctx context.Context, st *stateFile, r *running) {
	if r.Process != (proc.Identity{}) && s.opts.Procs.Alive(r.Process) {
		if err := s.opts.Procs.Stop(ctx, r.Process, proc.StopOptions{}); err != nil {
			s.opts.Logger.Warn("stop the converter of an unfinished prep job", "job", r.JobID, "error", err)
		}
	}
	rec := r.Record
	rec.EndedAt = s.opts.Now()
	if r.Published {
		rec.State = apitypes.PrepJobDone
		rec.OutputFiles = r.Targets
	} else {
		rec.State = apitypes.PrepJobInterrupted
		rec.Code = apitypes.PrepFailureInterrupted
		for _, t := range r.Targets {
			removeOwnLink(t, filepath.Join(r.WorkDir, "out", filepath.Base(t)))
		}
	}
	if err := removeWorkFolder(r.WorkDir, r.JobID); err != nil {
		s.opts.Logger.Warn("remove the work folder of an unfinished prep job", "job", r.JobID, "error", err)
	}
	st.History = appendHistory(st.History, rec)
}

// removeStrayFolders removes the work folders that no job owns, and the
// .spork-prep folder when it is then empty.
func (s *Service) removeStrayFolders() {
	dir := s.opts.ModelsDir()
	if dir == "" {
		return
	}
	root := filepath.Join(dir, workFolder)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() && jobFolder.MatchString(e.Name()) {
			if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil {
				s.opts.Logger.Warn("remove a stray prep work folder", "error", err)
			}
		}
	}
	_ = os.Remove(root) // fails, and so is kept, when the folder is not empty
}

// Overview returns the state of prep that the workbench shows.
func (s *Service) Overview(ctx context.Context) (apitypes.PrepOverview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	eng := s.engine(ctx)
	srcs, err := s.opts.Sources.List(ctx)
	if err != nil {
		return apitypes.PrepOverview{}, fmt.Errorf("list the models: %w", err)
	}
	ov := apitypes.PrepOverview{
		Engine:  apitypes.PrepEngine{Version: eng.Version, Converter: s.converterState(eng)},
		Recipes: recipeWire(),
		Sources: []apitypes.PrepSource{},
		Jobs:    s.jobsLocked(),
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
	defer s.mu.Unlock()
	pf, err := s.preflightLocked(ctx, req)
	if err != nil {
		return apitypes.PrepPlan{}, err
	}
	return pf.plan, nil
}

// Start starts a job when no blocker stops it. The job runs in the background.
// The result is the job as it is at the start.
func (s *Service) Start(ctx context.Context, req apitypes.PrepRequest) (apitypes.PrepJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pf, err := s.preflightLocked(ctx, req)
	if err != nil {
		return apitypes.PrepJob{}, err
	}
	if len(pf.plan.Blockers) > 0 {
		b := pf.plan.Blockers[0]
		return apitypes.PrepJob{}, &Error{Code: b.Code, Message: blockerMessage(b.Code), Detail: b.Detail}
	}
	id := s.opts.NewID()
	started := s.opts.Now()
	workDir := filepath.Join(pf.dir, workFolder, id)
	j := &job{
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
	}
	s.st.Running = j.run
	if err := saveState(s.statePath, s.st); err != nil {
		s.st.Running = nil
		return apitypes.PrepJob{}, err
	}
	jobCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	j.cancel = cancel
	s.cur = j
	s.publishLocked(j, true)
	go s.runJob(jobCtx, j)
	return cloneJob(j.view), nil
}

// Jobs lists the running job first, then the ended jobs, newest first.
func (s *Service) Jobs(context.Context) (apitypes.PrepJobList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return apitypes.PrepJobList{Jobs: s.jobsLocked()}, nil
}

// Cancel stops the running job, removes its partial pack, and returns the job as it
// ended. It refuses a job that has ended and an ID that is unknown.
func (s *Service) Cancel(ctx context.Context, id string) (apitypes.PrepJob, error) {
	s.mu.Lock()
	if s.cur == nil || s.cur.view.ID != id {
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

// Close cancels the running job and waits for its end. It returns the error of
// ctx when ctx ends first.
func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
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
// the copy counts as missing.
func (s *Service) engine(ctx context.Context) Engine {
	eng, err := s.opts.Engines.Basalt(ctx)
	if err != nil {
		s.opts.Logger.Warn("read the Basalt copy for prep", "error", err)
		return Engine{}
	}
	return eng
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
	dir      string // the models folder, or "" when none is set
	name     string // the stem of the pack
	estimate int64  // the expected pack size
	plan     apitypes.PrepPlan
}

// preflightLocked runs the checks of a start and returns the plan. The caller holds
// s.mu. The checks are in the order of the plan: each blocker has its code.
func (s *Service) preflightLocked(ctx context.Context, req apitypes.PrepRequest) (preflight, error) {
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
	estimate := int64(float64(src.Bytes) * r.SizeFactor)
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

	state := s.converterState(eng)
	if state == apitypes.PrepConverterDownload {
		p.Notices = append(p.Notices, apitypes.PrepNoticeConverterDownload)
	}
	// 3 and 4: the copy and the recipe.
	if !usable(eng) {
		block(p, apitypes.CodePrepNoEngine, nil)
	} else if !r.Applies(src, eng.Version) {
		block(p, apitypes.CodePrepRecipeNotForSource, nil)
	}
	// 5: the converter. It is not checked without a copy.
	if usable(eng) && state == apitypes.PrepConverterNotSupported {
		block(p, apitypes.CodePrepConverterMissing, map[string]any{"version": eng.Version})
	}
	// 6: one job at a time.
	if s.cur != nil {
		block(p, apitypes.CodePrepJobRunning, map[string]any{"job": s.cur.view.ID})
	}
	// 7 and 8: the models folder, and no pack with the name.
	pf.dir = s.opts.ModelsDir()
	if pf.dir == "" {
		block(p, apitypes.CodePrepNoModelsFolder, nil)
	} else {
		p.OutputPath = filepath.Join(pf.dir, name+".basalt")
		if packExists(pf.dir, name) {
			block(p, apitypes.CodePrepOutputExists, map[string]any{"name": name})
		}
	}
	// 9: no instance may run.
	busy := s.opts.Fleet.Busy()
	p.LoadedModels = busy
	if busy > 0 {
		block(p, apitypes.CodePrepModelLoaded, map[string]any{"instances": busy})
	}
	// 10: free RAM.
	if avail, known := s.opts.Memory.AvailableRAM(); known {
		p.AvailableRAMBytes = &avail
		if avail < r.MinFreeRAM {
			block(p, apitypes.CodePrepRAMLow, map[string]any{"available_bytes": avail, "need_bytes": r.MinFreeRAM})
		}
	} else {
		p.Notices = append(p.Notices, apitypes.PrepNoticeRAMUnknown)
	}
	// 11: free space in the models folder.
	p.NeedFreeBytes = estimate + estimate/10 + spaceMargin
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
	p.EstimateSeconds = s.estimateSeconds(r.ID, src.Bytes)
	p.Command = s.command(pf, state)
	return pf, nil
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
	return append([]string{pf.engine.Python, "-I", "-B", "-X", "utf8", "<converter>"}, args...)
}

// estimateSeconds returns the time that the done jobs of the recipe took for a
// source of this size, from their rate. It returns nil when no job of the recipe
// is done.
func (s *Service) estimateSeconds(recipeID string, bytes int64) *int64 {
	var srcBytes int64
	var secs float64
	for _, rec := range s.st.History {
		if rec.State == apitypes.PrepJobDone && rec.RecipeID == recipeID {
			srcBytes += rec.SourceBytes
			secs += rec.Seconds
		}
	}
	if srcBytes <= 0 || secs <= 0 {
		return nil
	}
	est := int64(math.Round(float64(bytes) * secs / float64(srcBytes)))
	return &est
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

// blockerMessage returns the message of a blocker code. It holds no path.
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
		return "Set a models folder before you convert a model."
	case apitypes.CodePrepOutputExists:
		return "A pack with this name is already in the models folder."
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
		PackBytes:     rec.PackBytes,
		StartedAt:     rec.StartedAt,
		EndedAt:       &ended,
		LogTail:       []string{},
		Warnings:      []string{},
	}
	if len(rec.OutputFiles) > 0 {
		job.OutputPath = rec.OutputFiles[0]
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
