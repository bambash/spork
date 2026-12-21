package proc

import (
	"errors"
	"io"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// cldExited is the si_code of a wait information for an exit by the process
// itself. Other codes mean that a signal ended the process.
const cldExited = 1

// waitidStatusOffset is the offset of si_status in a SIGCHLD wait information
// of the kernel. The union of the structure starts at offset 16, and si_pid
// and si_uid come before si_status. x/sys does not name the field.
//
// The value is for the 64-bit layout of Linux, where the union is aligned to
// eight bytes. The 32-bit layout puts the union at another offset, so the
// constant below makes a 32-bit build fail to compile instead of reading the
// wrong field.
const waitidStatusOffset = 24

// The subtraction is an unsigned constant: it overflows, and the build fails,
// when the pointer size is below eight bytes.
const _ = uint(unsafe.Sizeof(uintptr(0))) - 8

// waitExit waits for the end of the process. Without keep the process is
// collected here, and the exit code is the code of its wait status. With keep
// the process stays uncollected, its entry keeps the process ID and the
// process group, and the exit code comes from the wait information. Such a
// process is collected later with Process.Wait.
func waitExit(process *os.Process, keep bool) (int, bool, error) {
	if !keep {
		state, err := process.Wait()
		if err != nil {
			return 0, false, err
		}
		return exitCodeOf(state), true, nil
	}
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, process.Pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return 0, false, err
		}
		break
	}
	return waitidCode(&info), true, nil
}

// waitidCode returns the exit code that a wait information reports: the status
// of an exit, or 128 plus the number of the signal that ended the process, as
// exitCodeOf reports it.
func waitidCode(info *unix.Siginfo) int {
	status := *(*int32)(unsafe.Pointer(uintptr(unsafe.Pointer(info)) + waitidStatusOffset))
	if info.Code == cldExited {
		return int(status)
	}
	return 128 + int(status)
}

// openGroup opens the process group that the first process leads. The group
// is proven only while the Manager holds the entry of the leader with the
// saved creation stamp: the kernel keeps the ID and the group of the leader
// for that time, so a signal to the group reaches no other group.
func (s linuxSystem) openGroup(_ string, leader Identity, held bool) (groupHandle, error) {
	if !held {
		return nil, errGroupGone
	}
	st, err := s.stat(leader.PID)
	switch {
	case errors.Is(err, errGone):
		return nil, errGroupGone
	case err != nil:
		return nil, err
	}
	if st.start != leader.Created || !s.leads(leader, st) {
		return nil, errGroupGone
	}
	return leaderGroup{sys: s, leader: leader}, nil
}

// holdGroup does nothing: a Linux group needs no name, because the leader
// identity names it.
func (linuxSystem) holdGroup(string) (io.Closer, error) { return nil, nil }

// leaderGroup is the process group that the leader of a group leads.
type leaderGroup struct {
	sys    linuxSystem
	leader Identity
}

// members lists the processes of the group, except the leader. A process of
// the group has the group ID of the leader, and the leader keeps its ID while
// the Manager holds its entry.
func (g leaderGroup) members() ([]int, error) {
	entries, err := g.sys.processes()
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, e := range entries {
		if e.pid == g.leader.PID {
			continue
		}
		st, err := g.sys.stat(e.pid)
		if err != nil || st.ended() {
			continue
		}
		if st.pgrp == g.leader.PID {
			pids = append(pids, e.pid)
		}
	}
	return pids, nil
}

// open reads the process pid for a proof. The group of Linux is proven by the
// leader entry, so the member handle reads the stamp and the group again on
// each call, and each check compares them with the stamp of the open.
func (g leaderGroup) open(pid int) (groupMember, error) {
	st, err := g.sys.stat(pid)
	if err != nil {
		return nil, err
	}
	if st.ended() {
		return nil, errGone
	}
	return leaderMember{group: g, pid: pid, stamp: st.start}, nil
}

// active counts the members that run.
func (g leaderGroup) active() (int, error) {
	pids, err := g.members()
	return len(pids), err
}

func (leaderGroup) close() {}

// leaderMember is one member of a leader group, as Linux shows it.
type leaderMember struct {
	group leaderGroup
	pid   int
	// stamp is the creation stamp that the open read.
	stamp int64
}

func (m leaderMember) created() (int64, error) { return m.stamp, nil }

// inGroup reports whether the process still has the ID and the stamp of the
// open, and the group of the leader.
func (m leaderMember) inGroup() (bool, error) {
	st, err := m.group.sys.stat(m.pid)
	if errors.Is(err, errGone) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !st.ended() && st.start == m.stamp && st.pgrp == m.group.leader.PID, nil
}

func (m leaderMember) ended() (bool, error) {
	st, err := m.group.sys.stat(m.pid)
	if errors.Is(err, errGone) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return st.ended(), nil
}

// terminate signals the group. The signal reaches every member, and it is
// sent only while the leader entry is held, as openGroup requires.
func (m leaderMember) terminate() error {
	return m.group.sys.killGroup(m.group.leader)
}

func (leaderMember) close() {}

// launchInGroup starts the process of spec in a process group of its own, which
// the start of Linux makes already. The entry of the process is kept until
// its group has ended.
func launchInGroup(spec Spec, files []*os.File, name string) (launched, error) {
	process, tied, err := launch(spec, files)
	if err != nil {
		return launched{}, err
	}
	return launched{process: process, tied: tied, group: name, keep: true}, nil
}
