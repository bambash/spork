package proc

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"

	"github.com/bambash/spork/internal/winsys"
)

// jobRights is the access that a member handle needs: the query right for
// Contains and the creation stamp, the terminate right for the end, and the
// synchronize right for the exit check. The handle is one process's, opened
// for this proof only.
const jobRights = winsys.ProcessQueryLimited | winsys.ProcessTerminate | winsys.ProcessSynchronize

// openGroup opens the job object of the saved name. The name is checked by the
// caller before the call. A job that no process holds has no name left, and
// then the group cannot be reached.
func (windowsSystem) openGroup(name string, _ Identity, _ bool) (groupHandle, error) {
	job, err := winsys.OpenJob(name)
	switch {
	case errors.Is(err, winsys.ErrJobNotFound):
		return nil, errGroupGone
	case err != nil:
		return nil, err
	}
	return jobGroup{job: job}, nil
}

// holdGroup opens the job of the name, so that the name stays in use while the
// Manager holds the job. A missing job has nothing to keep.
func (windowsSystem) holdGroup(name string) (io.Closer, error) {
	job, err := winsys.OpenJob(name)
	switch {
	case errors.Is(err, winsys.ErrJobNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return job, nil
}

// jobGroup is an open job object, and the members of the job are the processes
// of the group.
type jobGroup struct {
	job *winsys.Job
}

func (g jobGroup) members() ([]int, error) {
	ids, err := g.job.ProcessIDs()
	if err != nil {
		return nil, err
	}
	pids := make([]int, len(ids))
	for i, id := range ids {
		pids[i] = int(id)
	}
	return pids, nil
}

// open opens the listed process pid with the rights of jobRights. The ID is a
// hint: the handle is the proof, and the checks run on it.
func (g jobGroup) open(pid int) (groupMember, error) {
	if !validPID(pid) {
		return nil, errGone
	}
	process, err := winsys.OpenProcess(uint32(pid), jobRights)
	switch {
	case errors.Is(err, winsys.ErrProcessNotFound):
		return nil, errGone
	case errors.Is(err, winsys.ErrProcessDenied):
		return nil, errRefused
	case err != nil:
		return nil, err
	}
	return jobMember{job: g.job, process: process}, nil
}

func (g jobGroup) active() (int, error) { return g.job.ActiveProcesses() }

func (g jobGroup) close() { _ = g.job.Close() }

// jobMember is one process, opened for a proof on its own handle. Membership
// is asked of the job for this handle, so the answer is about the process
// that the terminate reaches.
type jobMember struct {
	job     *winsys.Job
	process *winsys.Process
}

func (m jobMember) created() (int64, error) { return m.process.CreationTime() }

func (m jobMember) inGroup() (bool, error) { return m.job.Contains(m.process) }

func (m jobMember) ended() (bool, error) { return m.process.Exited() }

func (m jobMember) terminate() error { return m.process.Terminate(killExitCode) }

func (m jobMember) close() { _ = m.process.Close() }

// launchInGroup starts the process of spec in a job object of its own. The job
// is created before the process starts. The process starts suspended, joins
// the job, and is resumed by the join. The first process inherits the job
// handle of the query right, so the name stays in use while the process runs.
// Without a job the start goes on without a group: the caller logs that.
func launchInGroup(spec Spec, files []*os.File, name string) (launched, error) {
	job, err := winsys.CreateJob(name)
	if err != nil {
		process, tied, err := launch(spec, files)
		return launched{process: process, tied: tied}, err
	}
	inherit, release, err := job.InheritableHandle()
	if err != nil {
		_ = job.Close()
		process, tied, err := launch(spec, files)
		return launched{process: process, tied: tied}, err
	}
	process, tied, err := startSuspended(os.StartProcess, spec, files, []syscall.Handle{syscall.Handle(inherit)})
	release()
	if err != nil {
		_ = job.Close()
		return launched{}, err
	}
	if err := job.Assign(uint32(process.Pid)); err != nil {
		// The process has run no code yet. End it, and start the program again
		// without a group, so that the start goes on as a start without one.
		_ = process.Kill()
		_, _ = process.Wait()
		_ = job.Close()
		plain, tied, err := launch(spec, files)
		if err != nil {
			return launched{}, fmt.Errorf("start without a group after the join failed: %w", err)
		}
		return launched{process: plain, tied: tied}, nil
	}
	return launched{process: process, tied: tied, group: name, hold: job}, nil
}

// startSuspended starts the process with its first thread suspended, as
// launchWith does, and passes the handles in inherit to the process. Only
// these handles are inherited, besides the standard files.
func startSuspended(start startFunc, spec Spec, files []*os.File, inherit []syscall.Handle) (*os.Process, bool, error) {
	const flags = winsys.CreateNoWindow | winsys.CreateNewProcessGroup | winsys.CreateSuspended
	argv := append([]string{spec.Program}, spec.Args...)
	attr := &os.ProcAttr{
		Dir:   spec.Dir,
		Env:   completeEnv(spec.Env),
		Files: files,
		// No breakaway: the process stays in the job of the caller and in
		// the new job, as the job rules of the caller allow.
		Sys: &syscall.SysProcAttr{
			CreationFlags:              flags | winsys.CreateBreakawayFromJob,
			AdditionalInheritedHandles: inherit,
		},
	}
	process, err := start(spec.Program, argv, attr)
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		return process, false, err
	}
	// A job of the caller does not let a process leave. The process starts
	// inside it, and the caller learns that from the tied result.
	attr.Sys = &syscall.SysProcAttr{CreationFlags: flags, AdditionalInheritedHandles: inherit}
	process, err = start(spec.Program, argv, attr)
	return process, err == nil, err
}
