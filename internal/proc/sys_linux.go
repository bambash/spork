package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// procfs is where Linux shows its process table.
const procfs = "/proc"

// linuxSystem reads the process table from the proc file system and stops
// processes with signals.
type linuxSystem struct {
	// root is the proc file system. Tests point it at a folder of fixtures.
	root string
	// signal is syscall.Kill. The package calls it for a process group, and
	// for one process on a kernel that has no process file descriptors.
	// Tests record the calls and send nothing.
	signal func(pid int, sig syscall.Signal) error
	// open is openPidfd. Tests give out descriptors that only record.
	open func(pid int) (processFD, error)
	// pid and pgrp are the IDs of the calling process and of its process
	// group.
	pid, pgrp int
}

func newSystem() system {
	return linuxSystem{
		root:   procfs,
		signal: syscall.Kill,
		open:   openPidfd,
		pid:    os.Getpid(),
		pgrp:   syscall.Getpgrp(),
	}
}

// processFD is an open process file descriptor. It names one process for as
// long as it is open. The system can give the process ID to a new process in
// that time, and the descriptor still names the first one.
type processFD interface {
	// signal sends a signal to the process. The error is ESRCH when the
	// process has ended.
	signal(sig syscall.Signal) error
	// signalGroup sends a signal to the process group that the process
	// leads. The error is EINVAL on a kernel older than 6.9.
	signalGroup(sig syscall.Signal) error
	close()
}

// pidfd is a process file descriptor of the kernel.
type pidfd int

// openPidfd opens a descriptor for the process that has the ID pid now. The
// error is ESRCH when no process has the ID, and ENOSYS on a kernel that has
// no such descriptors: they came with version 5.3.
func openPidfd(pid int) (processFD, error) {
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return nil, err
	}
	return pidfd(fd), nil
}

func (fd pidfd) signal(sig syscall.Signal) error {
	return unix.PidfdSendSignal(int(fd), sig, nil, 0)
}

func (fd pidfd) signalGroup(sig syscall.Signal) error {
	return unix.PidfdSendSignal(int(fd), sig, nil, unix.PIDFD_SIGNAL_PROCESS_GROUP)
}

func (fd pidfd) close() { _ = unix.Close(int(fd)) }

// procStat holds the fields of /proc/<pid>/stat that the package uses.
type procStat struct {
	// name is the program name that the kernel keeps for the process: the
	// file name of the program, cut to 15 bytes.
	name   string
	state  byte
	parent int
	pgrp   int
	// start is the start time of the process, in clock ticks since the
	// system started.
	start int64
}

// ended reports whether the process has ended and only waits for its parent
// to read the exit code. Such a process runs nothing and takes no signal.
func (st procStat) ended() bool {
	return st.state == 'Z' || st.state == 'X' || st.state == 'x'
}

// parseStat reads the content of a /proc/<pid>/stat file.
func parseStat(data []byte) (procStat, error) {
	// The second field is the program name in parentheses. The name can
	// hold spaces and parentheses, so the fields are counted from the last
	// ")".
	begin := bytes.IndexByte(data, '(')
	end := bytes.LastIndexByte(data, ')')
	if begin < 0 || end < begin {
		return procStat{}, errors.New("the program name has no end")
	}
	name := string(data[begin+1 : end])
	fields := strings.Fields(string(data[end+1:]))
	// The field numbers of the proc(5) manual page. The fields after the
	// program name start with field 3.
	const (
		firstField  = 3
		stateField  = 3 - firstField
		parentField = 4 - firstField
		pgrpField   = 5 - firstField
		startField  = 22 - firstField
	)
	if len(fields) <= startField {
		return procStat{}, fmt.Errorf("%d fields after the program name, want at least %d", len(fields), startField+1)
	}
	parent, err := strconv.Atoi(fields[parentField])
	if err != nil {
		return procStat{}, fmt.Errorf("parent process ID: %w", err)
	}
	pgrp, err := strconv.Atoi(fields[pgrpField])
	if err != nil {
		return procStat{}, fmt.Errorf("process group ID: %w", err)
	}
	start, err := strconv.ParseInt(fields[startField], 10, 64)
	if err != nil {
		return procStat{}, fmt.Errorf("start time: %w", err)
	}
	return procStat{name: name, state: fields[stateField][0], parent: parent, pgrp: pgrp, start: start}, nil
}

// stat reads the stat file of the process pid. The error is errGone when the
// system has no entry for the ID. An ended process that its parent has not
// collected yet still has an entry: see procStat.ended.
func (s linuxSystem) stat(pid int) (procStat, error) {
	if pid <= 0 {
		return procStat{}, errGone
	}
	path := filepath.Join(s.root, strconv.Itoa(pid), "stat")
	data, err := os.ReadFile(path)
	// The read fails with ESRCH when the process ends during the read.
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return procStat{}, errGone
	}
	if err != nil {
		return procStat{}, err
	}
	st, err := parseStat(data)
	if err != nil {
		return procStat{}, fmt.Errorf("read %s: %w", path, err)
	}
	return st, nil
}

// running reads the stat file of the process id when id still runs. The
// error is errGone when it has ended or its ID belongs to another process.
func (s linuxSystem) running(id Identity) (procStat, error) {
	st, err := s.stat(id.PID)
	if err != nil {
		return procStat{}, err
	}
	if st.ended() || st.start != id.Created {
		return procStat{}, errGone
	}
	return st, nil
}

func (s linuxSystem) self() int { return s.pid }

func (s linuxSystem) processes() ([]procEntry, error) {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return nil, err
	}
	var out []procEntry
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		// A process that ended since the folder was listed is left out.
		st, err := s.stat(pid)
		if err != nil || st.ended() {
			continue
		}
		out = append(out, procEntry{pid: pid, parent: st.parent, name: st.name})
	}
	return out, nil
}

func (s linuxSystem) created(pid int) (int64, error) {
	st, err := s.stat(pid)
	if err != nil {
		return 0, err
	}
	if st.ended() {
		return 0, errGone
	}
	return st.start, nil
}

// leads reports whether the process id leads a process group that is safe to
// signal as a whole.
func (s linuxSystem) leads(id Identity, st procStat) bool {
	// Start makes every process the leader of its own group. A process
	// that something else started can share the group of its starter, and
	// a signal to that group would reach processes outside the tree. The
	// group of the calling process holds the caller.
	return st.pgrp == id.PID && st.pgrp != s.pgrp
}

// allowed returns an error for a target that must never get a signal. A
// target is a process ID, or the negative ID of a process group.
func (s linuxSystem) allowed(target int) error {
	// To the kill call, 0 means the group of the caller and -1 means every
	// process. Process 1 keeps the system or the container alive.
	if target >= -1 && target <= 1 {
		return fmt.Errorf("refusing to signal process %d", target)
	}
	if target == s.pid {
		return errStopSelf
	}
	return nil
}

// send sends a signal to a process ID, or to a process group when target is
// negative. A target that is gone is not an error.
func (s linuxSystem) send(target int, sig syscall.Signal) error {
	if err := s.allowed(target); err != nil {
		return err
	}
	err := s.signal(target, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// signalOne sends a signal to the process id and to no other process. It
// does nothing when id is gone.
func (s linuxSystem) signalOne(id Identity, sig syscall.Signal) error {
	if id.PID <= 0 {
		return nil
	}
	if err := s.allowed(id.PID); err != nil {
		return err
	}
	fd, err := s.open(id.PID)
	switch {
	case errors.Is(err, syscall.ESRCH):
		return nil
	case errors.Is(err, syscall.ENOSYS):
		// This kernel has no process file descriptors. The check and the
		// signal are two steps here, and nothing holds the ID between them.
		_, err := s.running(id)
		if errors.Is(err, errGone) {
			return nil
		}
		if err != nil {
			return err
		}
		return s.send(id.PID, sig)
	case err != nil:
		return fmt.Errorf("open process %d: %w", id.PID, err)
	}
	defer fd.close()

	// The descriptor names the process that had the ID at the open. The
	// process id has had the ID since its creation, which was before this
	// call. So when the ID shows the creation stamp of id now, id had the
	// ID at the open too, and the descriptor names id. After this check the
	// ID can change hands: the signal goes to the descriptor.
	_, err = s.running(id)
	if errors.Is(err, errGone) {
		return nil
	}
	if err != nil {
		return err
	}
	err = fd.signal(sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// signalGroup sends a signal to the process group that id leads. proves reads
// the entry of id again and says whether the group is the one of id. When it
// is not, nothing gets a signal and the result is nil.
func (s linuxSystem) signalGroup(id Identity, sig syscall.Signal, proves func(procStat) bool) error {
	// A target that is not a process gets no signal, and no descriptor.
	if id.PID <= 0 {
		return nil
	}
	if err := s.allowed(-id.PID); err != nil {
		return err
	}
	// The descriptor is opened first. It names the process that has the ID
	// now, and the checks below read that process.
	fd, openErr := s.open(id.PID)
	switch {
	case openErr == nil:
		defer fd.close()
	case errors.Is(openErr, syscall.ESRCH):
		return nil
	case !errors.Is(openErr, syscall.ENOSYS):
		return fmt.Errorf("open process %d: %w", id.PID, openErr)
	}
	st, err := s.stat(id.PID)
	if errors.Is(err, errGone) {
		return nil
	}
	if err != nil {
		return err
	}
	if st.start != id.Created || !s.leads(id, st) || !proves(st) {
		return nil
	}
	// With a descriptor, the signal goes to the group of the process that
	// the descriptor names. A kernel older than 6.9 refuses the group call
	// with EINVAL, and a kernel with no process descriptors fails the open
	// with ENOSYS. Both take the two steps below. Any other failed open
	// returned its error above, and nothing was signalled.
	if openErr == nil {
		err = fd.signalGroup(sig)
		switch {
		case err == nil, errors.Is(err, syscall.ESRCH):
			return nil
		case errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.ENOSYS):
		default:
			return err
		}
	}
	// The older kernel keeps a gap between the check and the signal. The
	// kernel keeps the ID while the group has a member, so only the end of
	// the whole group opens it.
	return s.send(-id.PID, sig)
}

// ask sends the terminate signal to the process group of id, or to id alone
// when it leads no group. The helper command is for Windows only.
func (s linuxSystem) ask(_ context.Context, id Identity, _ []string) error {
	st, err := s.running(id)
	if errors.Is(err, errGone) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.leads(id, st) {
		return s.signalGroup(id, syscall.SIGTERM, func(st procStat) bool { return !st.ended() })
	}
	return s.signalOne(id, syscall.SIGTERM)
}

func (s linuxSystem) kill(id Identity) error {
	return s.signalOne(id, syscall.SIGKILL)
}

// killGroup ends every process of the group that id leads. This reaches the
// processes that have left the tree by a second fork but not the group.
func (s linuxSystem) killGroup(id Identity) error {
	// A leader that has ended but is not collected yet still holds its ID,
	// so the group is still its group. Once the entry of the leader is
	// gone, a new process can lead a new group with the same ID.
	return s.signalGroup(id, syscall.SIGKILL, func(procStat) bool { return true })
}

// wait looks at the process until it is gone. Linux gives the exit code of a
// process to its parent only, so the code is not known here.
func (s linuxSystem) wait(ctx context.Context, id Identity) (int, bool, error) {
	ticker := time.NewTicker(waitSlice)
	defer ticker.Stop()
	for {
		_, err := s.running(id)
		if errors.Is(err, errGone) {
			return 0, false, nil
		}
		if err != nil {
			return 0, false, err
		}
		select {
		case <-ctx.Done():
			return 0, false, ctx.Err()
		case <-ticker.C:
		}
	}
}

// launch starts the process of spec with the given standard files. Linux has
// no jobs that could end the process, so tied is false.
func launch(spec Spec, files []*os.File) (process *os.Process, tied bool, err error) {
	argv := append([]string{spec.Program}, spec.Args...)
	process, err = os.StartProcess(spec.Program, argv, &os.ProcAttr{
		Dir:   spec.Dir,
		Env:   completeEnv(spec.Env),
		Files: files,
		// A session of its own. The process leads a process group that a
		// signal can name, and it has no terminal, so the end of the
		// terminal of the caller does not reach it.
		Sys: &syscall.SysProcAttr{Setsid: true},
	})
	return process, false, err
}

// stampOf returns the creation stamp of a process that the caller started
// and has not collected. Until the caller collects it, the system keeps its
// entry and its ID, also when the process has ended already.
func stampOf(process *os.Process) (int64, error) {
	st, err := linuxSystem{root: procfs}.stat(process.Pid)
	if err != nil {
		return 0, err
	}
	return st.start, nil
}
