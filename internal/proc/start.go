package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// rememberedExits is the number of ended children whose exit the Manager
// keeps. It bounds the memory of a Manager that starts processes for months.
const rememberedExits = 512

// launchFunc starts the process of spec with the given standard files. tied
// reports that the process could not leave a job of the caller.
type launchFunc func(spec Spec, files []*os.File) (process *os.Process, tied bool, err error)

// child is a process that this Manager started.
type child struct {
	id Identity
	// done is closed when the process has ended. code and known are set
	// before that and never change after it.
	done  chan struct{}
	code  int
	known bool
	// process is the process that was started, kept for the collection of
	// a process with keep.
	process *os.Process
	// keep says that the process is not collected when it ends: its entry
	// holds the ID and the process group until its group has ended.
	keep bool
	// collected is set when the process has been collected. It is read
	// and written under Manager.mu.
	collected bool
	// emptied is set when a stop has proven that the group of the process
	// is empty. The name of a group is never given out again, so the proof
	// holds for every later stop. It is read and written under Manager.mu.
	emptied bool
}

// Start starts the process that spec describes and returns its identity.
//
// The process has no console window, and a console and a process group of its
// own. Its standard input is the null device, so a read sees the end of the
// input at once. Its standard output and standard error are the log file
// itself, opened for append: nothing passes through the caller, so the
// process can write after the caller has ended.
//
// The process does not end with the caller. On Windows, Start takes it out of
// the job of the caller, because a job can end its processes when it closes.
// When that job does not let a process leave, Start starts the process
// inside the job and logs a warning: such a process can end with the job.
//
// ctx bounds the start only. When ctx ends during the start, Start returns
// the error of ctx, and ends the process if it came up anyway. A ctx that
// ends after Start has returned does nothing to the process.
func (m *Manager) Start(ctx context.Context, spec Spec) (Identity, error) {
	if err := spec.validate(); err != nil {
		return Identity{}, fmt.Errorf("start process: %w", err)
	}
	id, err := m.startBounded(ctx, func() (*child, error) { return m.spawn(ctx, spec) })
	if err != nil {
		return Identity{}, fmt.Errorf("start %s: %w", filepath.Base(spec.Program), err)
	}
	m.log.DebugContext(ctx, "started a process", "pid", id.PID, "program", filepath.Base(spec.Program))
	return id, nil
}

func (s Spec) validate() error {
	if s.Program == "" {
		return errors.New("the spec names no program")
	}
	if !filepath.IsAbs(s.Program) {
		return fmt.Errorf("the program path %q is not absolute", s.Program)
	}
	return nil
}

// startBounded runs spawn and returns the identity of the new process, or
// gives up when ctx ends first.
func (m *Manager) startBounded(ctx context.Context, spawn func() (*child, error)) (Identity, error) {
	if err := ctx.Err(); err != nil {
		return Identity{}, err
	}
	type result struct {
		child *child
		err   error
	}
	started := make(chan result, 1)
	go func() {
		c, err := spawn()
		started <- result{c, err}
	}()
	select {
	case r := <-started:
		if r.err != nil {
			return Identity{}, r.err
		}
		return r.child.id, nil
	case <-ctx.Done():
		// The caller gets an error and will never know this process. End
		// it when the start comes through after all.
		go func() {
			r := <-started
			if r.err != nil {
				return
			}
			stopCtx := context.WithoutCancel(ctx)
			if err := m.Stop(stopCtx, r.child.id, StopOptions{}); err != nil {
				m.log.WarnContext(stopCtx, "cannot end a process whose start was given up",
					"pid", r.child.id.PID, "error", err)
			}
		}()
		return Identity{}, ctx.Err()
	}
}

// spawn starts the process, reads its identity, and begins to wait for its
// end. ctx is for the log messages only.
func (m *Manager) spawn(ctx context.Context, spec Spec) (*child, error) {
	name := ""
	if spec.Group {
		var err error
		if name, err = newGroupName(m.random); err != nil {
			return nil, err
		}
	}
	files, closeFiles, err := openStdio(spec.LogFile, spec.StdoutFile)
	if err != nil {
		return nil, err
	}
	var res launched
	if name == "" {
		res.process, res.tied, err = m.launch(spec, files)
	} else {
		res, err = m.launchGroup(spec, files, name)
	}
	// The new process has its own copies of the files.
	closeFiles()
	if err != nil {
		return nil, err
	}
	process := res.process
	if res.tied {
		m.log.WarnContext(ctx, "the process could not leave the job of the caller, and can end when that job ends",
			"pid", process.Pid, "program", filepath.Base(spec.Program))
	}
	if name != "" && res.group == "" {
		m.log.WarnContext(ctx, "the process could not join a group of its own; a stop ends only its tree",
			"pid", process.Pid, "program", filepath.Base(spec.Program), "error", res.cause)
	}
	created, err := stampOf(process)
	if err != nil {
		// A process without an identity cannot be found again or stopped
		// later. End it while it is still in hand.
		_ = process.Kill()
		_, _ = process.Wait()
		if res.hold != nil {
			_ = res.hold.Close()
		}
		return nil, fmt.Errorf("read the creation stamp of process %d: %w", process.Pid, err)
	}
	c := &child{
		id:      Identity{PID: process.Pid, Created: created, Group: res.group},
		done:    make(chan struct{}),
		process: process,
		keep:    res.keep,
	}
	m.mu.Lock()
	m.children[c.id] = c
	if res.hold != nil {
		m.holds[res.group] = res.hold
	}
	m.mu.Unlock()
	go m.reap(c, process)
	return c, nil
}

// openStdio opens the three standard files of a new process: the null device
// as input, and the log file as both outputs.
func openStdio(logFile, stdoutFile string) (files []*os.File, closeAll func(), err error) {
	in, err := os.Open(os.DevNull)
	if err != nil {
		return nil, nil, fmt.Errorf("open the null device: %w", err)
	}
	var out *os.File
	if logFile == "" {
		out, err = os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if err != nil {
			err = fmt.Errorf("open the null device: %w", err)
		}
	} else {
		out, err = openLog(logFile)
	}
	if err != nil {
		in.Close()
		return nil, nil, err
	}
	closeAll = func() {
		in.Close()
		out.Close()
	}
	if stdoutFile != "" {
		stdout, err := openFresh(stdoutFile)
		if err != nil {
			in.Close()
			out.Close()
			return nil, nil, err
		}
		prevClose := closeAll
		closeAll = func() {
			prevClose()
			stdout.Close()
		}
		return []*os.File{in, stdout, out}, closeAll, nil
	}
	return []*os.File{in, out, out}, closeAll, nil
}

// openLog opens the log file for append and makes it when it is missing. The
// folder and the file are for the user only: an engine can write anything
// into its log.
func openLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("make the log folder: %w", err)
	}
	// Append is a property of the open file. The new process and every
	// process it starts share this open file, so their writes cannot
	// overwrite each other.
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the log file: %w", err)
	}
	return file, nil
}

// completeEnv returns env in the form that starts a process with exactly
// these variables. A nil list would mean "the environment of the caller" to
// the os package.
func completeEnv(env []string) []string {
	if env == nil {
		return []string{}
	}
	return env
}

// reap waits for the end of a child and records its exit. It is the only
// reader of the exit code. Without it an ended child would stay in the
// process table on Linux. A child with keep is not collected here: see
// collectLocked.
func (m *Manager) reap(c *child, process *os.Process) {
	code, known, err := waitExit(process, c.keep)
	if err == nil {
		c.code, c.known = code, known
	}
	close(c.done)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.ended = append(m.ended, c.id)
	for len(m.ended) > rememberedExits {
		m.evictLocked(m.ended[0])
		m.ended = m.ended[1:]
	}
}

// evictLocked forgets the ended child with the identity id. Its leader entry is
// collected, and the hold of its group name is closed. Nothing else keeps the
// name in use, so the group of that start can no longer be checked by a stop
// after this. The caller holds m.mu.
func (m *Manager) evictLocked(id Identity) {
	if c := m.children[id]; c != nil {
		m.collectLocked(c)
	}
	if hold := m.holds[id.Group]; id.Group != "" && hold != nil {
		_ = hold.Close()
		delete(m.holds, id.Group)
	}
	delete(m.children, id)
}

// collectLocked collects a child with keep, once it has ended. Until then its
// entry keeps its process ID and its process group, so no other process can
// take the group while a stop may still signal it. The caller holds m.mu.
func (m *Manager) collectLocked(c *child) {
	if !c.keep || c.collected {
		return
	}
	select {
	case <-c.done:
	default:
		// The process runs, or its end is not yet recorded. Collect later.
		return
	}
	c.collected = true
	_, _ = c.process.Wait()
}

// collectChild collects the child of id when it has ended. The group of the
// child is empty at this point, so nothing can still need the entry.
func (m *Manager) collectChild(id Identity) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.children[id]; c != nil {
		m.collectLocked(c)
	}
}

// exitCodeOf returns the exit code of an ended process. A process that a
// signal ended has no exit code on Linux: it reports 128 plus the number of
// the signal, as shells do.
func exitCodeOf(state *os.ProcessState) int {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return state.ExitCode()
}

// Wait blocks until the process id has ended, and returns its exit code.
//
// known reports whether the exit code is known. It is known for a process
// that this Manager started. For any other process, such as one that an
// earlier run of the program started, it is known on Windows when the process
// could still be opened for a wait, and it is not known on other systems.
//
// Wait returns at once when id does not run. It returns the error of ctx when
// ctx ends first.
func (m *Manager) Wait(ctx context.Context, id Identity) (exitCode int, known bool, err error) {
	m.mu.Lock()
	c := m.children[id]
	m.mu.Unlock()
	if c != nil {
		select {
		case <-c.done:
			return c.code, c.known, nil
		default:
		}
		select {
		case <-c.done:
			return c.code, c.known, nil
		case <-ctx.Done():
			return 0, false, fmt.Errorf("wait for process %d: %w", id.PID, ctx.Err())
		}
	}
	if id.PID <= 0 {
		return 0, false, nil
	}
	if id.Group != "" {
		m.holdGroup(ctx, id.Group)
	}
	exitCode, known, err = m.sys.wait(ctx, id)
	if err != nil {
		return 0, false, fmt.Errorf("wait for process %d: %w", id.PID, err)
	}
	return exitCode, known, nil
}

// openFresh creates the file at path, empty, and makes its folder when it is
// missing. A process that writes into it gets the file from the start, so an
// earlier answer cannot remain beside a new one. The file is for the user only.
func openFresh(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("make the output folder: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the output file: %w", err)
	}
	return file, nil
}
