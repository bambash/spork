package prep

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/models/basaltpack"
	"github.com/bambash/spork/internal/proc"
)

// logPoll is the time between two reads of the converter log.
const logPoll = 200 * time.Millisecond

// interpreterFlags returns the flags that start every converter run. A new slice is
// returned on each call, so no caller can change the flags for another.
//
// -E makes Python ignore every PYTHON* variable. -s leaves the user site folder off
// the import path. -B writes no byte code. -u turns buffering off, so the log file gets
// each line when it is written. -X utf8 turns on UTF-8 mode.
//
// The folder of the script stays on the import path, because the converter's helper
// files live there. These flags are not verified against a real converter.
func interpreterFlags() []string {
	return []string{"-E", "-s", "-B", "-u", "-X", "utf8"}
}

// job is one run of a conversion. The fields that the service reads while the
// job runs are guarded by Service.mu. The job goroutine owns the rest.
type job struct {
	pf   preflight
	done chan struct{} // closed after the job ends and its state is saved

	view  apitypes.PrepJob // guarded by Service.mu
	run   *running         // guarded by Service.mu
	final apitypes.PrepJob // guarded by Service.mu; set before done is closed
	// lastPub is the time of the last progress event. Guarded by Service.mu.
	lastPub time.Time
	// tail holds the last converter lines. Guarded by Service.mu.
	tail []string
	// converterErr is the text of the last "convert:" line. Guarded by Service.mu.
	converterErr string
	// clean makes the lines of the converter safe. Set before the converter starts.
	clean lineCleaner

	cancel context.CancelFunc
	// keepWork is set when the converter, or a process of its group, did not end. Its
	// folder then stays.
	keepWork    bool
	targets     []string
	info        *basaltpack.Info
	convertSecs float64
}

// converterEnd says how the converter process ended.
type converterEnd struct {
	exit  int
	known bool
	// cancelled is true when the job context ended first.
	cancelled bool
	// stopped is true when a stop was asked, it did not fail, the end arrived, and
	// the process is no longer alive.
	stopped bool
	// firstEnded is true when the end of the first process arrived, and the process
	// is no longer alive.
	firstEnded bool
	// groupLeft is true when the converter ended by itself, and its group is not
	// proven empty.
	groupLeft bool
	// left holds the known members of the group that still run.
	left []proc.Identity
}

// runJob runs the job in its own goroutine. It holds the sleep guard while the
// job runs, and ends the job with finish.
func (s *Service) runJob(ctx context.Context, j *job) {
	release := s.opts.Guard.Hold("Spork converts a model to a Basalt pack")
	fail := s.execute(ctx, j)
	// The guard is released before the end is published, so a caller that sees the
	// job finished also sees the guard released.
	release()
	s.finish(j, fail)
}

// execute runs the phases of the job in order. It returns nil when the pack is
// published, and the failure otherwise.
func (s *Service) execute(ctx context.Context, j *job) *Error {
	eng := j.pf.engine
	s.setPhase(j, apitypes.PrepPhaseConverter, 0)
	conv, err := s.opts.Converters.Ensure(ctx, eng.Version, eng, func(done, total int64) {
		s.setProgress(j, done, total)
	})
	if ctx.Err() != nil {
		return cancelledError()
	}
	if err != nil {
		var pe *Error
		if errors.As(err, &pe) {
			return pe
		}
		s.opts.Logger.Warn("make the converter ready", "error", err)
		return internalError("Spork could not get the converter.")
	}
	if fail := s.convert(ctx, j, conv); fail != nil {
		return fail
	}
	if fail := s.verify(ctx, j); fail != nil {
		return fail
	}
	return s.publish(j)
}

// spawnArgs returns the argument list of the converter: the interpreter flags, the
// script, and the converter's own arguments. It refuses a Python path that is not
// absolute, a script path that is not absolute or starts with "-", and arguments
// that CheckArgs refuses. It starts nothing.
func spawnArgs(python, script string, args []string) ([]string, error) {
	if !filepath.IsAbs(python) {
		return nil, errors.New("the interpreter path is not absolute")
	}
	if !filepath.IsAbs(script) || strings.HasPrefix(script, "-") {
		return nil, errors.New("the converter script path is not absolute")
	}
	if err := CheckArgs(args); err != nil {
		return nil, err
	}
	flags := interpreterFlags()
	out := make([]string, 0, len(flags)+1+len(args))
	out = append(out, flags...)
	out = append(out, script)
	out = append(out, args...)
	if !slices.Equal(out[:len(flags)], interpreterFlags()) {
		return nil, errors.New("the interpreter flags differ from the constants")
	}
	return out, nil
}

// convert runs the converter and follows its log until the process ends.
func (s *Service) convert(ctx context.Context, j *job, conv Converter) *Error {
	pf := j.pf
	outDir := filepath.Join(j.run.WorkDir, "out")
	tmpDir := filepath.Join(j.run.WorkDir, "tmp")
	for _, dir := range []string{outDir, tmpDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			s.opts.Logger.Warn("make the prep work folder", "error", err)
			return internalError("Spork could not make the work folder.")
		}
	}
	args, err := BuildArgs(pf.recipe, Inputs{
		Source: pf.source,
		Out:    filepath.Join(outDir, pf.name+".basalt"),
		Name:   pf.name,
	})
	if err != nil {
		s.opts.Logger.Warn("build the converter arguments", "error", err)
		return internalError("The converter arguments were refused.")
	}
	argv, err := spawnArgs(pf.engine.Python, conv.Script, args)
	if err != nil {
		s.opts.Logger.Warn("check the converter command", "error", err)
		return internalError("The converter command was refused. Nothing was started.")
	}
	source := pf.source.Path
	if pf.source.Kind == SourceGGUF {
		source = filepath.Dir(source)
	}
	j.clean = newLineCleaner(s.foldNames,
		folderName{source, "the source folder"},
		folderName{j.run.WorkDir, "the work folder"},
		folderName{filepath.Dir(conv.Script), "the converter folder"})
	env, err := converterEnv(s.opts.Environ(), tmpDir)
	if err != nil {
		s.opts.Logger.Warn("build the converter environment", "error", err)
		return internalError("The converter environment was refused.")
	}
	started := s.opts.Clock.Now()
	logPath := filepath.Join(s.logsDir, proc.LogName("prep", started))
	if err := os.MkdirAll(s.logsDir, 0o700); err != nil {
		s.opts.Logger.Warn("make the prep log folder", "error", err)
	} else if _, err := proc.Prune(s.logsDir, logKeepPerName, logMaxBytes); err != nil {
		s.opts.Logger.Warn("prune the prep logs", "error", err)
	}
	spec := proc.Spec{
		Program: pf.engine.Python,
		Args:    argv,
		Env:     env,
		Dir:     j.run.WorkDir,
		LogFile: logPath,
		// The group lets a stop end the processes that the converter starts, also after
		// its first process has ended. A start that cannot make a group runs without one,
		// and proc logs a warning.
		Group: true,
	}
	// The converter download can take minutes after the start was accepted, and a
	// model may have loaded since. A conversion beside a loaded model can use more
	// memory than the machine has, so the job ends here and starts no process.
	if n := s.opts.Fleet.Busy(); n > 0 {
		return modelLoaded(n)
	}
	s.setPhase(j, apitypes.PrepPhaseConvert, pf.estimate)
	id, err := s.opts.Procs.Start(ctx, spec)
	if err != nil {
		if ctx.Err() != nil {
			return cancelledError()
		}
		s.opts.Logger.Warn("start the converter", "error", err)
		return &Error{Code: apitypes.PrepFailureConverter, Message: "The converter did not start."}
	}
	s.mu.Lock()
	j.run.Process, j.run.Boot = id, s.boot
	s.saveLocked()
	s.mu.Unlock()

	end := s.watch(ctx, j, id, logPath)
	j.convertSecs = s.opts.Clock.Now().Sub(started).Seconds()
	if !end.stopped && (end.cancelled || end.groupLeft) {
		j.keepWork = true
		s.mu.Lock()
		j.run.left = end.left
		s.mu.Unlock()
	}
	if end.cancelled {
		switch {
		case end.stopped:
			return cancelledError()
		case end.firstEnded && id.Group != "":
			return internalError("The converter has stopped. " + membersMessage(end.left))
		case len(end.left) > 0:
			return internalError(notStoppedMessage + " " + membersMessage(end.left))
		default:
			return internalError(notStoppedMessage)
		}
	}
	if end.known && end.exit == 0 {
		if end.groupLeft {
			// A member can still write in the pack, and a published name is a link
			// to the same file.
			return internalError("The converter has finished, but Spork did not publish the pack. " + membersMessage(end.left))
		}
		return nil
	}
	s.mu.Lock()
	msg := j.converterErr
	j.view.Detail = tailDetail(j.tail)
	s.mu.Unlock()
	if msg == "" {
		const inLog = " The newest log in the folder logs/prep of Spork has its output."
		if end.known {
			msg = fmt.Sprintf("The converter stopped with exit code %d.", end.exit) + inLog
		} else {
			msg = "The converter stopped with an unknown exit code." + inLog
		}
	}
	if end.groupLeft {
		msg = joinSentences(msg, membersMessage(end.left))
	}
	return &Error{Code: apitypes.PrepFailureConverter, Message: msg}
}

// watch follows the converter log until the process ends, or until ctx ends. On the
// end of ctx it asks the process tree to stop, and it waits for the end. When the
// process ends by itself, it ends the group of the process too, before the last read
// of the log. The watch returns only after the group was stopped too.
func (s *Service) watch(ctx context.Context, j *job, id proc.Identity, logPath string) converterEnd {
	type result struct {
		code  int
		known bool
		err   error
	}
	ended := make(chan result, 1)
	go func() {
		code, known, err := s.opts.Procs.Wait(context.WithoutCancel(ctx), id)
		ended <- result{code, known, err}
	}()
	lr := &logReader{path: logPath}
	emit := func(line string) { s.handleLine(j, line) }
	ticks, stopTicks := s.opts.Clock.Every(logPoll)
	defer stopTicks()
	var members []proc.Identity
	tick := 0
	for {
		select {
		case <-ctx.Done():
			members = s.readMembers(id, members)
			stopCtx, cancel := context.WithTimeout(context.Background(), stopTimeout)
			err := s.opts.Procs.Stop(stopCtx, id, proc.StopOptions{})
			cancel()
			if s.groupNotChecked(j.run.JobID, err) {
				err = nil
			}
			if err != nil {
				s.opts.Logger.Warn("stop the converter", "error", err)
			}
			gone := false
			select {
			case <-ended:
				gone = true
			case <-s.opts.Clock.After(stopTimeout):
			}
			alive := s.opts.Procs.Alive(id)
			end := converterEnd{cancelled: true, firstEnded: gone && !alive}
			end.stopped = err == nil && end.firstEnded
			if !end.stopped {
				end.left = s.stillAlive(members)
			}
			return end
		case r := <-ended:
			// The members are ended before the last read, because a member writes to
			// the same log.
			emptied := s.endGroup(j.run.JobID, id)
			lr.read(emit)
			lr.flush(emit)
			if r.err != nil {
				s.opts.Logger.Warn("wait for the converter", "error", r.err)
			}
			end := converterEnd{exit: r.code, known: r.known && r.err == nil, firstEnded: true}
			if !emptied {
				end.groupLeft = true
				end.left = s.stillAlive(members)
			}
			return end
		case <-ticks:
			lr.read(emit)
			if tick%membersEvery == 0 {
				members = s.readMembers(id, members)
			}
			tick++
		}
	}
}

// handleLine records one line of the converter output: the section, the warning
// and the error, and the tail. The progress goes out at most every publishEvery.
func (s *Service) handleLine(j *job, raw string) {
	line := ParseLine(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch line.Kind {
	case LineSection:
		j.view.DoneBytes += line.Bytes
		j.view.Section = line.Section
	case LineWarning:
		addWarning(&j.view)
	case LineError:
		// An unsafe last line leaves no text: an earlier line is not the last one.
		j.converterErr = j.clean.reason(line.Text)
	}
	if text, ok := j.clean.clean(raw); ok {
		j.tail = appendTail(j.tail, truncateText(text, maxTailLine))
	}
	j.view.LogTail = append([]string{}, j.tail...)
	s.publishLocked(j, false)
}

// addWarning adds the slower-pack warning once.
func addWarning(v *apitypes.PrepJob) {
	if !slices.Contains(v.Warnings, apitypes.PrepWarningSlowerPack) {
		v.Warnings = append(v.Warnings, apitypes.PrepWarningSlowerPack)
	}
}

// verify checks the pack that the converter wrote.
func (s *Service) verify(ctx context.Context, j *job) *Error {
	outDir := filepath.Join(j.run.WorkDir, "out")
	var path string
	for _, base := range []string{j.pf.name + ".basalt", j.pf.name + "-01.basalt"} {
		p := filepath.Join(outDir, base)
		if _, err := os.Stat(p); err == nil {
			path = p
			break
		}
	}
	if path == "" {
		return &Error{Code: apitypes.PrepFailureVerify, Message: "The converter wrote no pack."}
	}
	s.setPhase(j, apitypes.PrepPhaseVerify, 0)
	info, err := s.opts.Verify(ctx, path, func(done, total int64) {
		s.setProgress(j, done, total)
	})
	if ctx.Err() != nil {
		return cancelledError()
	}
	if err != nil {
		s.opts.Logger.Warn("verify the prep pack", "error", err)
		msg := "The pack did not pass verification."
		if errors.Is(err, ErrHashMismatch) {
			msg = err.Error()
		}
		return &Error{Code: apitypes.PrepFailureVerify, Message: msg}
	}
	j.info = info
	s.mu.Lock()
	j.view.PackBytes = info.StatedBytes
	s.mu.Unlock()
	return nil
}

// publish gives the pack its names in the models folder. Each name is a hard link
// to the work file. A link refuses a name that exists, so a pack never replaces
// one. A failure removes the links that this job made, and nothing else.
func (s *Service) publish(j *job) *Error {
	s.setPhase(j, apitypes.PrepPhasePublish, 0)
	dir := j.pf.dir
	var files, targets []string
	for _, p := range j.info.Parts {
		if p.Path == "" {
			return &Error{Code: apitypes.PrepFailurePublish, Message: "The pack could not be published."}
		}
		files = append(files, p.Path)
		targets = append(targets, filepath.Join(dir, filepath.Base(p.Path)))
	}
	for _, t := range targets {
		if _, err := os.Lstat(t); err == nil {
			return outputExists(j.pf.name)
		}
	}
	s.mu.Lock()
	j.run.Targets = targets
	s.saveLocked()
	s.mu.Unlock()
	for i := range files {
		if err := s.opts.Link(files[i], targets[i]); err != nil {
			for k := 0; k < i; k++ {
				removeOwnLink(targets[k], files[k])
			}
			if os.IsExist(err) {
				return outputExists(j.pf.name)
			}
			s.opts.Logger.Warn("link the prep pack", "error", err)
			return &Error{Code: apitypes.PrepFailurePublish, Message: "The pack could not be published."}
		}
	}
	s.mu.Lock()
	j.run.Published = true
	s.saveLocked()
	s.mu.Unlock()
	j.targets = targets
	return nil
}

// finish ends the job: it removes the work folder, saves the record, clears the
// running state, and tells the subscribers. It runs once. A work folder that cannot
// be removed now stays, and its entry waits in the state for Recover.
func (s *Service) finish(j *job, fail *Error) {
	keep := j.keepWork
	if !keep {
		if err := s.removeWork(s.life, j.pf.dir, j.run.JobID, j.run.WorkDir); err != nil {
			keep = true
			s.opts.Logger.Warn("keep the prep work folder until the next start", "error", err)
		}
	}
	s.mu.Lock()
	now := s.opts.Clock.Now()
	v := &j.view
	v.Phase = ""
	v.EndedAt = &now
	rec := j.run.Record
	if fail == nil {
		v.State = apitypes.PrepJobDone
		v.Code, v.Message, v.Detail = "", "", ""
		addWarning(v)
		if len(j.targets) > 0 {
			v.OutputPath = j.targets[0]
			rec.OutputFiles = j.targets
		}
		rec.PackBytes = j.info.StatedBytes
		rec.Sections = len(j.info.Sections)
	} else {
		v.State = apitypes.PrepJobFailed
		if fail.Code == apitypes.PrepFailureCancelled {
			v.State = apitypes.PrepJobCancelled
		}
		v.Code, v.Message = fail.Code, fail.Message
	}
	rec.State = v.State
	rec.Code = v.Code
	rec.Message = v.Message
	rec.EndedAt = now
	rec.Seconds = j.convertSecs
	s.st.History = appendHistory(s.st.History, rec)
	s.st.Running = nil
	if keep {
		s.st.Pending = append(s.st.Pending, j.run)
	}
	// The converter is recorded before the job slot is cleared, so Running never
	// sees neither the job nor its converter.
	s.setLingeringLocked()
	s.cur = nil
	s.setBusyLocked("")
	s.saveLocked()
	j.final = cloneJob(j.view)
	final := cloneJob(j.final)
	s.mu.Unlock()

	if s.opts.Events != nil {
		s.opts.Events.Publish(apitypes.TopicPrepJobFinished, cloneJob(final))
	}
	if s.opts.OnEnd != nil {
		s.opts.OnEnd(cloneJob(final))
	}
	j.cancel()
	close(j.done)
}

// saveLocked saves the state file. The caller holds s.mu. A failure is logged,
// because the job itself has not failed.
func (s *Service) saveLocked() {
	if err := saveState(s.file, s.st); err != nil {
		s.opts.Logger.Warn("save the prep state", "error", err)
	}
}

// setPhase starts a phase, and tells the subscribers at once.
func (s *Service) setPhase(j *job, phase string, total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j.view.Phase = phase
	j.view.DoneBytes = 0
	j.view.TotalBytes = total
	j.view.Section = ""
	s.publishLocked(j, true)
}

// setProgress records the progress of the phase.
func (s *Service) setProgress(j *job, done, total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j.view.DoneBytes = done
	j.view.TotalBytes = total
	s.publishLocked(j, false)
}

// publishLocked sends the job as a progress event. Without force it sends at most one
// event every publishEvery. The caller holds s.mu.
func (s *Service) publishLocked(j *job, force bool) {
	if s.opts.Events == nil {
		return
	}
	now := s.opts.Clock.Now()
	if !force && now.Sub(j.lastPub) < publishEvery {
		return
	}
	j.lastPub = now
	s.opts.Events.Publish(apitypes.TopicPrepJob, cloneJob(j.view))
}

// errUnsafeFolder means that a folder is not a plain folder where prep works.
var errUnsafeFolder = errors.New("prep: the folder is not a plain work folder of the models folder")

// removeWork removes the work folder of a job. The folder is always the one that the
// models folder and the job ID give: a stored path that differs is refused. Before
// the removal, the .spork-prep folder and the work folder must both be real
// folders, not links or junctions. A missing folder is not an error. A removal that
// the files in use stop is tried again after removeWait, through the clock, until
// the tries run out or ctx ends.
func (s *Service) removeWork(ctx context.Context, modelsDir, jobID, stored string) error {
	if !filepath.IsAbs(modelsDir) || !jobFolder.MatchString(jobID) {
		return errUnsafeFolder
	}
	expected := filepath.Join(modelsDir, workFolder, jobID)
	if stored != expected {
		return fmt.Errorf("%w: the state names another folder", errUnsafeFolder)
	}
	root := filepath.Join(modelsDir, workFolder)
	if err := plainDir(root); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := plainDir(expected); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	var err error
	for i := 0; i < removeTries; i++ {
		if err = s.opts.RemoveAll(expected); err == nil {
			return nil
		}
		if i == removeTries-1 {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("remove the work folder: %w", errors.Join(err, ctx.Err()))
		case <-s.opts.Clock.After(removeWait):
		}
	}
	return fmt.Errorf("remove the work folder: %w", err)
}

// modelLoaded is the failure of a job whose fleet runs an instance when the
// converter is about to start.
func modelLoaded(instances int) *Error {
	return &Error{
		Code:    apitypes.CodePrepModelLoaded,
		Message: "A model was loaded while the conversion got ready. Unload the models and start the conversion again.",
		Detail:  map[string]any{"instances": instances},
	}
}

// plainDir returns an error unless the path is a real folder: not a symbolic link,
// a junction or another reparse point. It returns the error of Lstat when the path
// is missing.
func plainDir(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 || !fi.IsDir() {
		return errUnsafeFolder
	}
	return nil
}

// removeOwnLink removes target when it is the same file as work. A link made by the
// job is such a file. A file that another process made is not.
func removeOwnLink(target, work string) {
	wi, err := os.Stat(work)
	if err != nil {
		return
	}
	ti, err := os.Stat(target)
	if err != nil {
		return
	}
	if os.SameFile(wi, ti) {
		_ = os.Remove(target)
	}
}

// tailDetail joins the tail and keeps the last maxDetailBytes bytes, cut at a
// character boundary.
func tailDetail(tail []string) string {
	s := strings.Join(tail, "\n")
	if len(s) <= maxDetailBytes {
		return s
	}
	s = s[len(s)-maxDetailBytes:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}

// appendTail adds a line to the tail and keeps the last maxTailLines lines.
func appendTail(tail []string, line string) []string {
	tail = append(tail, line)
	if len(tail) > maxTailLines {
		tail = append([]string{}, tail[len(tail)-maxTailLines:]...)
	}
	return tail
}

// truncateText keeps the first n characters of s.
func truncateText(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// cancelledError is the failure of a job that the user or Close cancelled.
func cancelledError() *Error {
	return &Error{Code: apitypes.PrepFailureCancelled, Message: "The job was cancelled."}
}

// internalError is the failure of a job that Spork could not finish for a reason
// that the user cannot act on.
func internalError(msg string) *Error {
	return &Error{Code: apitypes.PrepFailureInternal, Message: msg}
}

// outputExists is the failure of a job whose pack name is taken.
func outputExists(name string) *Error {
	return &Error{
		Code:    apitypes.PrepFailureOutputExists,
		Message: "A pack with this name is already in the models folder.",
		Detail:  map[string]any{"name": name},
	}
}
