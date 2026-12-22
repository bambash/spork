package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These tests run the Linux code on a folder of invented stat files, and with
// signal calls and process file descriptors that only record. No signal
// leaves the test.

// statLine returns the content of a /proc/<pid>/stat file. Field 22 is the
// start time. The other fields that the package does not read are invented.
func statLine(pid int, name string, state byte, parent, pgrp int, start int64) string {
	return fmt.Sprintf("%d (%s) %c %d %d %d 0 -1 4194304 1523 0 2 0 12 5 0 0 20 0 9 0 %d "+
		"1234567168 2345 18446744073709551615 1 1 0 0 0 0 0 0 0 0 0 0 17 3 0 0 0 0 0 0 0 0 0 0 0 0 0\n",
		pid, name, state, parent, pgrp, pgrp, start)
}

func TestParseStat(t *testing.T) {
	good := []struct {
		name string
		line string
		// wantName is the program name between the parentheses.
		wantName string
	}{
		{"a plain name", statLine(4242, "engine-server", 'S', 4000, 4242, 8812345), "engine-server"},
		{"a name with spaces", statLine(4242, "my engine", 'S', 4000, 4242, 8812345), "my engine"},
		{"a name with parentheses", statLine(4242, "a (odd) name)", 'S', 4000, 4242, 8812345), "a (odd) name)"},
		// A name that looks like the fields after it.
		{"a name that imitates the line", statLine(4242, "x) R 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 0 0 1 0 99 0 0", 'S', 4000, 4242, 8812345),
			"x) R 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 0 0 1 0 99 0 0"},
		{"an empty name", statLine(4242, "", 'S', 4000, 4242, 8812345), ""},
		{"no newline at the end", strings.TrimSpace(statLine(4242, "engine", 'S', 4000, 4242, 8812345)), "engine"},
		{"only the fields up to the start time", "4242 (engine) S 4000 4242 4242 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 8812345", "engine"},
	}
	for _, tt := range good {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseStat([]byte(tt.line))
			if err != nil {
				t.Fatalf("parseStat: %v", err)
			}
			want := procStat{name: tt.wantName, state: 'S', parent: 4000, pgrp: 4242, start: 8812345}
			if got != want {
				t.Errorf("parseStat = %+v, want %+v", got, want)
			}
		})
	}

	line := statLine(4242, "engine", 'S', 4000, 4242, 8812345)
	bad := []struct {
		name string
		line string
	}{
		{"an empty file", ""},
		{"no end of the name", "4242 (engine S 4000 4242"},
		{"no start of the name", "4242 engine) S 4000 4242 4242 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 8812345"},
		{"nothing after the name", "4242 (engine)"},
		{"one field too few", "4242 (engine) S 4000 4242 4242 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0"},
		{"a parent that is no number", strings.Replace(line, " 4000 ", " parent ", 1)},
		{"a group that is no number", strings.Replace(line, " 4242 ", " group ", 1)},
		{"a start time that is no number", strings.Replace(line, " 8812345 ", " start ", 1)},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := parseStat([]byte(tt.line)); err == nil {
				t.Errorf("parseStat = %+v, want an error", got)
			}
		})
	}
}

func TestProcStatEnded(t *testing.T) {
	for state, want := range map[byte]bool{'R': false, 'S': false, 'D': false, 'T': false, 't': false, 'I': false, 'Z': true, 'X': true, 'x': true} {
		if got := (procStat{state: state}).ended(); got != want {
			t.Errorf("state %c: ended = %v, want %v", state, got, want)
		}
	}
}

// procFixture is a folder that looks like the proc file system.
type procFixture struct {
	t    *testing.T
	root string
}

func newProcFixture(t *testing.T) *procFixture {
	t.Helper()
	f := &procFixture{t: t, root: t.TempDir()}
	// What a proc file system holds besides the processes.
	for _, dir := range []string{"self", "sys", "thread-self", "0", "-7"} {
		if err := os.Mkdir(filepath.Join(f.root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"uptime", "cpuinfo", "77"} {
		if err := os.WriteFile(filepath.Join(f.root, file), []byte("not a process\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// set makes or changes the stat file of a process, and returns the identity
// of the process.
func (f *procFixture) set(pid int, state byte, parent, pgrp int, start int64) Identity {
	f.t.Helper()
	f.write(pid, statLine(pid, "invented", state, parent, pgrp, start))
	return Identity{PID: pid, Created: start}
}

// write makes the stat file of a process with the given content.
func (f *procFixture) write(pid int, content string) {
	f.t.Helper()
	dir := filepath.Join(f.root, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		f.t.Fatal(err)
	}
	// Write and rename, so that a reader never sees half a file.
	tmp := filepath.Join(dir, "stat.new")
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, "stat")); err != nil {
		f.t.Fatal(err)
	}
}

// remove takes a process out of the fixture.
func (f *procFixture) remove(pid int) {
	f.t.Helper()
	if err := os.RemoveAll(filepath.Join(f.root, strconv.Itoa(pid))); err != nil {
		f.t.Fatal(err)
	}
}

// sentSignal is one signal that the code under test sent.
type sentSignal struct {
	target int
	sig    syscall.Signal
}

// signalRecorder stands in for the signal calls of the system.
type signalRecorder struct {
	// root is the fixture folder. Like the system, the recorder opens a
	// descriptor only for a process that has an entry there.
	root string
	// sent holds the signals that went to a process ID or to a group ID.
	sent []sentSignal
	// pinned holds the signals that went through a process file
	// descriptor.
	pinned []sentSignal
	// pinnedGroup holds the group signals that went through a process file
	// descriptor, with the process ID of the descriptor. A call that the
	// kernel refuses is recorded too.
	pinnedGroup []sentSignal
	// noGroupCall makes the group call of every descriptor fail with EINVAL,
	// as a kernel older than 6.9 does.
	noGroupCall bool
	// groupErr, when set, is the result of every group call through a
	// descriptor. It is checked before noGroupCall.
	groupErr error
	// err is the result of every signal.
	err error
	// openErr is the result of every open of a descriptor.
	openErr error
	// afterOpen runs when a descriptor is open, before the code under test
	// goes on.
	afterOpen func()
	// opened and closed count the descriptors.
	opened, closed int
}

func (r *signalRecorder) signal(target int, sig syscall.Signal) error {
	r.sent = append(r.sent, sentSignal{target, sig})
	return r.err
}

func (r *signalRecorder) open(pid int) (processFD, error) {
	if r.openErr != nil {
		return nil, r.openErr
	}
	if _, err := os.Stat(filepath.Join(r.root, strconv.Itoa(pid))); err != nil {
		return nil, syscall.ESRCH
	}
	r.opened++
	if r.afterOpen != nil {
		r.afterOpen()
	}
	return &recordedFD{rec: r, pid: pid}, nil
}

// recordedFD is a descriptor that a signalRecorder gave out.
type recordedFD struct {
	rec *signalRecorder
	pid int
}

func (fd *recordedFD) signal(sig syscall.Signal) error {
	fd.rec.pinned = append(fd.rec.pinned, sentSignal{fd.pid, sig})
	return fd.rec.err
}

func (fd *recordedFD) signalGroup(sig syscall.Signal) error {
	fd.rec.pinnedGroup = append(fd.rec.pinnedGroup, sentSignal{fd.pid, sig})
	if fd.rec.groupErr != nil {
		return fd.rec.groupErr
	}
	if fd.rec.noGroupCall {
		return syscall.EINVAL
	}
	return fd.rec.err
}

func (fd *recordedFD) close() { fd.rec.closed++ }

// check compares what the recorder holds with what a test wants.
func (r *signalRecorder) check(t *testing.T, wantSent, wantPinned, wantGroup []sentSignal) {
	t.Helper()
	if !slices.Equal(r.sent, wantSent) {
		t.Errorf("signals to an ID = %+v, want %+v", r.sent, wantSent)
	}
	if !slices.Equal(r.pinned, wantPinned) {
		t.Errorf("signals to a descriptor = %+v, want %+v", r.pinned, wantPinned)
	}
	if !slices.Equal(r.pinnedGroup, wantGroup) {
		t.Errorf("group signals to a descriptor = %+v, want %+v", r.pinnedGroup, wantGroup)
	}
	if r.opened != r.closed {
		t.Errorf("%d descriptors were opened and %d were closed", r.opened, r.closed)
	}
}

const (
	// fixtureSelf and fixtureGroup are the calling process and its process
	// group in the fixtures. Process 4000 stands for the shell that started
	// the caller.
	fixtureSelf  = 4001
	fixtureGroup = 4000
)

// fixtureSystem returns the Linux code on the fixture. The fixture holds the
// calling process and the leader of its group.
func fixtureSystem(f *procFixture, rec *signalRecorder) linuxSystem {
	f.set(fixtureGroup, 'S', 1, fixtureGroup, 100)
	f.set(fixtureSelf, 'R', fixtureGroup, fixtureGroup, 200)
	rec.root = f.root
	return linuxSystem{root: f.root, signal: rec.signal, open: rec.open, pid: fixtureSelf, pgrp: fixtureGroup}
}

func TestLinuxProcessTable(t *testing.T) {
	f := newProcFixture(t)
	sys := fixtureSystem(f, &signalRecorder{})
	f.write(4242, statLine(4242, "engine-server", 'S', fixtureSelf, 4242, 300))
	f.write(4250, statLine(4250, "engine worker", 'R', 4242, 4242, 310))
	// Processes that have ended and wait for their parent.
	f.set(4300, 'Z', 4242, 4242, 320)
	f.set(4301, 'X', 4242, 4242, 330)
	// A process that ended while the folder was listed.
	if err := os.Mkdir(filepath.Join(f.root, "4400"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A stat file that cannot be read.
	f.write(4500, "garbage\n")

	if got := sys.self(); got != fixtureSelf {
		t.Errorf("self = %d, want %d", got, fixtureSelf)
	}

	got, err := sys.processes()
	if err != nil {
		t.Fatalf("processes: %v", err)
	}
	slices.SortFunc(got, func(a, b procEntry) int { return a.pid - b.pid })
	want := []procEntry{
		{pid: fixtureGroup, parent: 1, name: "invented"},
		{pid: fixtureSelf, parent: fixtureGroup, name: "invented"},
		{pid: 4242, parent: fixtureSelf, name: "engine-server"},
		{pid: 4250, parent: 4242, name: "engine worker"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("processes = %+v, want %+v", got, want)
	}

	created := []struct {
		pid     int
		want    int64
		wantErr error
	}{
		{4242, 300, nil},
		{4250, 310, nil},
		{fixtureSelf, 200, nil},
		{4300, 0, errGone},
		{4301, 0, errGone},
		{4400, 0, errGone},
		{9999, 0, errGone},
		{0, 0, errGone},
		{-7, 0, errGone},
		{77, 0, nil},
	}
	for _, tt := range created {
		got, err := sys.created(tt.pid)
		switch {
		case tt.pid == 77:
			// The entry is a file, so the stat file cannot be opened. That
			// is neither a running process nor a plain "gone".
			if err == nil {
				t.Errorf("created(%d) = %d, want an error", tt.pid, got)
			}
		case tt.wantErr != nil:
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("created(%d): error = %v, want %v", tt.pid, err, tt.wantErr)
			}
		case err != nil || got != tt.want:
			t.Errorf("created(%d) = %d, %v; want %d", tt.pid, got, err, tt.want)
		}
	}
	if _, err := sys.created(4500); err == nil || errors.Is(err, errGone) {
		t.Errorf("created of a process with a broken stat file: error = %v, want an error that is not errGone", err)
	}
}

func TestLinuxAsk(t *testing.T) {
	term := syscall.SIGTERM
	tests := []struct {
		name string
		// state, pgrp and start describe process 4242 in the fixture. A
		// state of 0 means that the fixture has no such process.
		state byte
		pgrp  int
		start int64
		id    Identity
		// want holds the signals to a group ID, wantPinned the signals to
		// one process through its descriptor, and wantGroup the group
		// signals through a descriptor.
		want       []sentSignal
		wantPinned []sentSignal
		wantGroup  []sentSignal
		// wantErr is set when ask must fail.
		wantErr bool
	}{
		{name: "the leader of a group", state: 'S', pgrp: 4242, start: 300,
			id: Identity{PID: 4242, Created: 300}, wantGroup: []sentSignal{{4242, term}}},
		{name: "a process in the group of another process", state: 'S', pgrp: 4100, start: 300,
			id: Identity{PID: 4242, Created: 300}, wantPinned: []sentSignal{{4242, term}}},
		{name: "a process in the group of the caller", state: 'S', pgrp: fixtureGroup, start: 300,
			id: Identity{PID: 4242, Created: 300}, wantPinned: []sentSignal{{4242, term}}},
		{name: "another creation stamp", state: 'S', pgrp: 4242, start: 300,
			id: Identity{PID: 4242, Created: 301}},
		{name: "no creation stamp", state: 'S', pgrp: 4242, start: 300,
			id: Identity{PID: 4242}},
		{name: "a process that has ended", state: 'Z', pgrp: 4242, start: 300,
			id: Identity{PID: 4242, Created: 300}},
		{name: "a process that is gone",
			id: Identity{PID: 4242, Created: 300}},
		// The leader of the group of the caller: only the process, never
		// the group, which holds the caller.
		{name: "the leader of the group of the caller",
			id: Identity{PID: fixtureGroup, Created: 100}, wantPinned: []sentSignal{{fixtureGroup, term}}},
		{name: "the caller",
			id: Identity{PID: fixtureSelf, Created: 200}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newProcFixture(t)
			rec := &signalRecorder{}
			sys := fixtureSystem(f, rec)
			if tt.state != 0 {
				f.set(4242, tt.state, fixtureSelf, tt.pgrp, tt.start)
			}

			err := sys.ask(context.Background(), tt.id, nil)
			if (err != nil) != tt.wantErr {
				t.Errorf("ask: error = %v, want an error: %v", err, tt.wantErr)
			}
			rec.check(t, tt.want, tt.wantPinned, tt.wantGroup)
		})
	}
}

// TestLinuxGroupSignalOnAnOlderKernel checks when a group signal falls back to
// the process ID. The fallback runs only when the kernel has no process
// descriptors (ENOSYS at the open), or refuses the group call (EINVAL or
// ENOSYS). Any other failed open returns its error and sends nothing. A
// process that is gone at the open sends nothing either.
func TestLinuxGroupSignalOnAnOlderKernel(t *testing.T) {
	term, kill := syscall.SIGTERM, syscall.SIGKILL
	tests := []struct {
		name        string
		call        func(sys linuxSystem, id Identity) error
		sig         syscall.Signal
		noGroupCall bool
		groupErr    error
		openErr     error
		// wantErr is the error that the call returns.
		wantErr error
		// want holds the signals by number, and wantGroup the group calls
		// through a descriptor, which a refused call is recorded in.
		want      bool
		wantGroup []sentSignal
	}{
		{name: "ask, and the group call returns EINVAL", call: askOf, sig: term, noGroupCall: true,
			want: true, wantGroup: []sentSignal{{4242, term}}},
		{name: "ask, and the group call returns ENOSYS", call: askOf, sig: term, groupErr: syscall.ENOSYS,
			want: true, wantGroup: []sentSignal{{4242, term}}},
		{name: "ask, and the open returns ENOSYS", call: askOf, sig: term, openErr: syscall.ENOSYS, want: true},
		{name: "ask, and the open returns EMFILE", call: askOf, sig: term, openErr: syscall.EMFILE,
			wantErr: syscall.EMFILE},
		{name: "ask, and the open returns ESRCH", call: askOf, sig: term, openErr: syscall.ESRCH},
		{name: "killGroup, and the group call returns EINVAL", call: killGroupOf, sig: kill, noGroupCall: true,
			want: true, wantGroup: []sentSignal{{4242, kill}}},
		{name: "killGroup, and the group call returns ENOSYS", call: killGroupOf, sig: kill, groupErr: syscall.ENOSYS,
			want: true, wantGroup: []sentSignal{{4242, kill}}},
		{name: "killGroup, and the open returns ENOSYS", call: killGroupOf, sig: kill, openErr: syscall.ENOSYS, want: true},
		{name: "killGroup, and the open returns EMFILE", call: killGroupOf, sig: kill, openErr: syscall.EMFILE,
			wantErr: syscall.EMFILE},
		{name: "killGroup, and the open returns ESRCH", call: killGroupOf, sig: kill, openErr: syscall.ESRCH},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newProcFixture(t)
			rec := &signalRecorder{noGroupCall: tt.noGroupCall, groupErr: tt.groupErr, openErr: tt.openErr}
			sys := fixtureSystem(f, rec)
			f.set(4242, 'S', fixtureSelf, 4242, 300)

			err := tt.call(sys, Identity{PID: 4242, Created: 300})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("call: error = %v, want %v", err, tt.wantErr)
			}
			var wantSent []sentSignal
			if tt.want {
				wantSent = []sentSignal{{-4242, tt.sig}}
			}
			rec.check(t, wantSent, nil, tt.wantGroup)
		})
	}
}

// askOf and killGroupOf call the two callers of a group signal.
func askOf(sys linuxSystem, id Identity) error {
	return sys.ask(context.Background(), id, nil)
}

func killGroupOf(sys linuxSystem, id Identity) error {
	return sys.killGroup(id)
}

// TestLinuxGroupSignalAfterTheIDChangedHands checks that no signal of any kind
// goes out when the ID has another owner after the descriptor is open: the
// creation stamp, the group, or the entry itself has changed.
func TestLinuxGroupSignalAfterTheIDChangedHands(t *testing.T) {
	tests := []struct {
		name      string
		afterOpen func(f *procFixture)
	}{
		{name: "another creation stamp", afterOpen: func(f *procFixture) { f.set(4242, 'S', fixtureSelf, 4242, 900) }},
		{name: "the entry is gone", afterOpen: func(f *procFixture) { f.remove(4242) }},
		{name: "another group", afterOpen: func(f *procFixture) { f.set(4242, 'S', fixtureSelf, 4100, 300) }},
	}
	for _, tt := range tests {
		for caller, call := range map[string]func(sys linuxSystem, id Identity) error{"ask": askOf, "killGroup": killGroupOf} {
			t.Run(tt.name+", "+caller, func(t *testing.T) {
				f := newProcFixture(t)
				rec := &signalRecorder{}
				sys := fixtureSystem(f, rec)
				f.set(4242, 'S', fixtureSelf, 4242, 300)
				rec.afterOpen = func() { tt.afterOpen(f) }

				if err := call(sys, Identity{PID: 4242, Created: 300}); err != nil {
					t.Fatalf("%s: %v", caller, err)
				}
				rec.check(t, nil, nil, nil)
			})
		}
	}
}

// kill ends one process. The signal goes through a process file descriptor,
// so that it cannot reach a process that got the ID after the check.
func TestLinuxKill(t *testing.T) {
	kill := syscall.SIGKILL
	ours := Identity{PID: 4242, Created: 300}
	tests := []struct {
		name string
		// state and start describe process 4242 in the fixture. A state of
		// 0 means that the fixture has no such process.
		state byte
		start int64
		id    Identity
		// openErr is the result of the open of the descriptor.
		openErr error
		// afterOpen changes the fixture when the descriptor is open.
		afterOpen func(f *procFixture)
		// want holds the signals to the process ID, and wantPinned the
		// signals through the descriptor.
		want       []sentSignal
		wantPinned []sentSignal
		wantErr    error
	}{
		{name: "a running process", state: 'S', start: 300, id: ours,
			wantPinned: []sentSignal{{4242, kill}}},
		{name: "another creation stamp", state: 'S', start: 300,
			id: Identity{PID: 4242, Created: 299}},
		{name: "a process that has ended", state: 'Z', start: 300, id: ours},
		{name: "a process that is gone", id: ours},
		{name: "the caller",
			id: Identity{PID: fixtureSelf, Created: 200}, wantErr: errStopSelf},
		// The descriptor names the process that had the ID at the open. A
		// process that gets the ID later must not get the signal.
		{name: "the ID goes to a new process after the open", state: 'S', start: 300, id: ours,
			afterOpen: func(f *procFixture) { f.set(4242, 'S', 1, 4242, 900) }},
		{name: "the process goes away after the open", state: 'S', start: 300, id: ours,
			afterOpen: func(f *procFixture) { f.remove(4242) }},
		{name: "the process ends after the open", state: 'S', start: 300, id: ours,
			afterOpen: func(f *procFixture) { f.set(4242, 'Z', fixtureSelf, 4242, 300) }},
		{name: "the descriptor cannot be opened", state: 'S', start: 300, id: ours,
			openErr: syscall.EMFILE, wantErr: syscall.EMFILE},
		// An old kernel: the signal goes to the process ID after the check.
		{name: "a kernel without process file descriptors", state: 'S', start: 300, id: ours,
			openErr: syscall.ENOSYS, want: []sentSignal{{4242, kill}}},
		{name: "a kernel without process file descriptors and another creation stamp", state: 'S', start: 300,
			id: Identity{PID: 4242, Created: 299}, openErr: syscall.ENOSYS},
		{name: "a kernel without process file descriptors and a process that is gone",
			id: ours, openErr: syscall.ENOSYS},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newProcFixture(t)
			rec := &signalRecorder{openErr: tt.openErr}
			sys := fixtureSystem(f, rec)
			if tt.state != 0 {
				// The process leads a group. kill names the process alone.
				f.set(4242, tt.state, fixtureSelf, 4242, tt.start)
			}
			if tt.afterOpen != nil {
				rec.afterOpen = func() { tt.afterOpen(f) }
			}

			err := sys.kill(tt.id)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("kill: error = %v, want %v", err, tt.wantErr)
			}
			rec.check(t, tt.want, tt.wantPinned, nil)
		})
	}
}

func TestLinuxKillGroup(t *testing.T) {
	kill := syscall.SIGKILL
	tests := []struct {
		name      string
		state     byte
		pgrp      int
		start     int64
		id        Identity
		wantGroup []sentSignal
	}{
		{name: "the leader of a group", state: 'S', pgrp: 4242, start: 300,
			id: Identity{PID: 4242, Created: 300}, wantGroup: []sentSignal{{4242, kill}}},
		// The leader has ended and is not collected. It still holds the
		// ID, and its group can still have members.
		{name: "a leader that has ended", state: 'Z', pgrp: 4242, start: 300,
			id: Identity{PID: 4242, Created: 300}, wantGroup: []sentSignal{{4242, kill}}},
		{name: "a process in the group of another process", state: 'S', pgrp: 4100, start: 300,
			id: Identity{PID: 4242, Created: 300}},
		{name: "a process in the group of the caller", state: 'S', pgrp: fixtureGroup, start: 300,
			id: Identity{PID: 4242, Created: 300}},
		{name: "another creation stamp", state: 'S', pgrp: 4242, start: 300,
			id: Identity{PID: 4242, Created: 301}},
		{name: "a process that is gone",
			id: Identity{PID: 4242, Created: 300}},
		{name: "the leader of the group of the caller",
			id: Identity{PID: fixtureGroup, Created: 100}},
		{name: "the caller",
			id: Identity{PID: fixtureSelf, Created: 200}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newProcFixture(t)
			rec := &signalRecorder{}
			sys := fixtureSystem(f, rec)
			if tt.state != 0 {
				f.set(4242, tt.state, fixtureSelf, tt.pgrp, tt.start)
			}

			if err := sys.killGroup(tt.id); err != nil {
				t.Errorf("killGroup: %v", err)
			}
			rec.check(t, nil, nil, tt.wantGroup)
		})
	}
}

// To the kill call of the system, the target 0 means the group of the caller
// and -1 means every process. Process 1 keeps the system or the container
// alive. No identity may lead to one of these targets.
func TestLinuxNeverSignalsTheSpecialTargets(t *testing.T) {
	for _, pgrp := range []int{0, 1} {
		f := newProcFixture(t)
		rec := &signalRecorder{}
		sys := fixtureSystem(f, rec)
		first := f.set(1, 'S', 0, pgrp, 5)

		if err := sys.ask(context.Background(), first, nil); err == nil {
			t.Errorf("group %d: ask of process 1 returned no error", pgrp)
		}
		if err := sys.kill(first); err == nil {
			t.Errorf("group %d: kill of process 1 returned no error", pgrp)
		}
		if err := sys.killGroup(first); pgrp == 1 && err == nil {
			t.Errorf("group %d: killGroup of process 1 returned no error", pgrp)
		}
		for _, id := range []Identity{{PID: 0, Created: 5}, {PID: -1, Created: 5}, {PID: -4242, Created: 300}} {
			if err := sys.ask(context.Background(), id, nil); err != nil {
				t.Errorf("ask(%+v): %v", id, err)
			}
			if err := sys.kill(id); err != nil {
				t.Errorf("kill(%+v): %v", id, err)
			}
			if err := sys.killGroup(id); err != nil {
				t.Errorf("killGroup(%+v): %v", id, err)
			}
		}
		rec.check(t, nil, nil, nil)
		if rec.opened != 0 {
			t.Errorf("group %d: %d descriptors were opened for targets that get no signal", pgrp, rec.opened)
		}
	}
}

func TestLinuxSignalErrors(t *testing.T) {
	f := newProcFixture(t)
	rec := &signalRecorder{}
	sys := fixtureSystem(f, rec)
	// The leader of a group, and a process that leads none.
	leader := f.set(4242, 'S', fixtureSelf, 4242, 300)
	member := f.set(4250, 'S', 4242, 4242, 310)

	// The process ended between the look and the signal.
	rec.err = syscall.ESRCH
	for _, id := range []Identity{leader, member} {
		if err := sys.ask(context.Background(), id, nil); err != nil {
			t.Errorf("ask of process %d, which ended just now: %v", id.PID, err)
		}
		if err := sys.kill(id); err != nil {
			t.Errorf("kill of process %d, which ended just now: %v", id.PID, err)
		}
	}
	if err := sys.killGroup(leader); err != nil {
		t.Errorf("killGroup of a group that ended just now: %v", err)
	}

	rec.err = syscall.EPERM
	for _, id := range []Identity{leader, member} {
		if err := sys.ask(context.Background(), id, nil); !errors.Is(err, syscall.EPERM) {
			t.Errorf("ask of process %d: error = %v, want EPERM", id.PID, err)
		}
		if err := sys.kill(id); !errors.Is(err, syscall.EPERM) {
			t.Errorf("kill of process %d: error = %v, want EPERM", id.PID, err)
		}
	}
	if err := sys.killGroup(leader); !errors.Is(err, syscall.EPERM) {
		t.Errorf("killGroup: error = %v, want EPERM", err)
	}
	// A group call that ended with ESRCH or EPERM must not fall back to a
	// signal by number.
	if len(rec.sent) != 0 {
		t.Errorf("signals by number after ESRCH and EPERM of the group call = %+v, want none", rec.sent)
	}
	if rec.opened != rec.closed {
		t.Errorf("%d descriptors were opened and %d were closed", rec.opened, rec.closed)
	}
}

func TestLinuxWait(t *testing.T) {
	t.Run("a process that is gone", func(t *testing.T) {
		f := newProcFixture(t)
		sys := fixtureSystem(f, &signalRecorder{})
		code, known, err := sys.wait(context.Background(), Identity{PID: 4242, Created: 300})
		if err != nil || known || code != 0 {
			t.Errorf("wait = %d, %v, %v; want 0, false, nil", code, known, err)
		}
	})
	t.Run("the ID has a new owner", func(t *testing.T) {
		f := newProcFixture(t)
		sys := fixtureSystem(f, &signalRecorder{})
		f.set(4242, 'S', fixtureSelf, 4242, 300)
		_, known, err := sys.wait(context.Background(), Identity{PID: 4242, Created: 250})
		if err != nil || known {
			t.Errorf("wait = known %v, %v; want false, nil", known, err)
		}
	})
	for name, end := range map[string]func(f *procFixture){
		"the process goes away":        func(f *procFixture) { f.remove(4242) },
		"the process ends and stays":   func(f *procFixture) { f.set(4242, 'Z', fixtureSelf, 4242, 300) },
		"the ID goes to a new process": func(f *procFixture) { f.set(4242, 'S', 1, 4242, 900) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newProcFixture(t)
			sys := fixtureSystem(f, &signalRecorder{})
			id := f.set(4242, 'S', fixtureSelf, 4242, 300)

			const delay = 300 * time.Millisecond
			start := time.Now()
			timer := time.AfterFunc(delay, func() { end(f) })
			defer timer.Stop()

			ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
			defer cancel()
			_, known, err := sys.wait(ctx, id)
			if err != nil || known {
				t.Errorf("wait = known %v, %v; want false, nil", known, err)
			}
			if took := time.Since(start); took < delay {
				t.Errorf("wait returned after %v, before the process ended", took)
			}
		})
	}
	t.Run("the context ends first", func(t *testing.T) {
		f := newProcFixture(t)
		sys := fixtureSystem(f, &signalRecorder{})
		id := f.set(4242, 'S', fixtureSelf, 4242, 300)

		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()
		_, known, err := sys.wait(ctx, id)
		if !errors.Is(err, context.DeadlineExceeded) || known {
			t.Errorf("wait = known %v, %v; want false and context.DeadlineExceeded", known, err)
		}
	})
}

// The real proc file system of the machine, read only.
func TestLinuxSystemOfThisMachine(t *testing.T) {
	sys := newSystem()
	if got := sys.self(); got != os.Getpid() {
		t.Errorf("self = %d, want %d", got, os.Getpid())
	}
	created, err := sys.created(os.Getpid())
	if err != nil {
		t.Fatalf("created of the test process: %v", err)
	}
	if again, err := sys.created(os.Getpid()); err != nil || again != created {
		t.Errorf("the creation stamp changed between two reads: %d, then %d, %v", created, again, err)
	}

	entries, err := sys.processes()
	if err != nil {
		t.Fatalf("processes: %v", err)
	}
	i := slices.IndexFunc(entries, func(e procEntry) bool { return e.pid == os.Getpid() })
	if i < 0 {
		t.Fatalf("the process table of %d rows does not hold the test process", len(entries))
	}
	if got, want := entries[i].parent, os.Getppid(); got != want {
		t.Errorf("parent of the test process = %d, want %d", got, want)
	}
	// The kernel keeps the first 15 bytes of the file name of the program.
	wantName := filepath.Base(testBinary(t))
	if len(wantName) > 15 {
		wantName = wantName[:15]
	}
	if got := entries[i].name; got != wantName {
		t.Errorf("name of the test process = %q, want %q", got, wantName)
	}
}

// The real kernel of the machine. Signal 0 sends nothing: it only checks
// that the process can get a signal.
func TestLinuxProcessFileDescriptorOfThisMachine(t *testing.T) {
	fd, err := openPidfd(os.Getpid())
	if errors.Is(err, syscall.ENOSYS) {
		t.Skip("this kernel has no process file descriptors")
	}
	if err != nil {
		t.Fatalf("open a descriptor for the test process: %v", err)
	}
	defer fd.close()
	if err := fd.signal(0); err != nil {
		t.Errorf("signal 0 to the test process: %v", err)
	}

	// No system gives out a process ID this high.
	other, err := openPidfd(1 << 30)
	if err == nil {
		other.close()
	}
	if !errors.Is(err, syscall.ESRCH) {
		t.Errorf("open a descriptor for an ID that no process has: error = %v, want ESRCH", err)
	}
}

// TestLinuxGroupStopSendsNothingWhenTheLeaderPIDHasANewOwner checks that the
// group of a leader is not opened when the entry of the ID has another stamp,
// or when the Manager does not hold the leader.
func TestLinuxGroupStopSendsNothingWhenTheLeaderPIDHasANewOwner(t *testing.T) {
	tests := []struct {
		name   string
		stamp  int64
		held   bool
		leader Identity
	}{
		{name: "another stamp", stamp: 300, held: true, leader: Identity{PID: 4242, Created: 301}},
		{name: "the leader is not held", stamp: 300, held: false, leader: Identity{PID: 4242, Created: 300}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newProcFixture(t)
			rec := &signalRecorder{}
			sys := fixtureSystem(f, rec)
			f.set(4242, 'Z', fixtureSelf, 4242, tt.stamp)

			if _, err := sys.openGroup("", tt.leader, tt.held); !errors.Is(err, errGroupGone) {
				t.Fatalf("openGroup = %v, want errGroupGone", err)
			}
			rec.check(t, nil, nil, nil)
		})
	}
}

// TestLinuxGroupStopSignalsTheGroupWhileTheLeaderEntryIsHeld checks that a
// member of the group is ended with one signal to the group, while the entry of
// the leader is held and has the saved stamp.
func TestLinuxGroupStopSignalsTheGroupWhileTheLeaderEntryIsHeld(t *testing.T) {
	f := newProcFixture(t)
	rec := &signalRecorder{}
	sys := fixtureSystem(f, rec)
	leader := Identity{PID: 4242, Created: 300}
	f.set(4242, 'Z', fixtureSelf, 4242, 300)
	member := f.set(4243, 'S', 4242, 4242, 310)

	g, err := sys.openGroup("", leader, true)
	if err != nil {
		t.Fatalf("openGroup = %v", err)
	}
	defer g.close()
	pids, err := g.members()
	if err != nil || !slices.Equal(pids, []int{member.PID}) {
		t.Fatalf("members = %v, %v; want the member only, not the ended leader", pids, err)
	}
	m, err := g.open(member.PID)
	if err != nil {
		t.Fatalf("open = %v", err)
	}
	defer m.close()
	if err := m.terminate(); err != nil {
		t.Fatalf("terminate = %v", err)
	}
	rec.check(t, nil, nil, []sentSignal{{4242, syscall.SIGKILL}})
}

// TestLinuxGroupCallOfThisMachine sends signal 0 to a group through a
// descriptor. The helper is a process that this test started, and signal 0
// sends nothing to it. The test skips on a kernel that has no such call.
func TestLinuxGroupCallOfThisMachine(t *testing.T) {
	m := testManager(t)
	helper := startHelper(t, m, helperSpec(t, roleLeaf))

	fd, err := openPidfd(helper.PID)
	if errors.Is(err, syscall.ENOSYS) {
		t.Skip("this kernel has no process file descriptors")
	}
	if err != nil {
		t.Fatalf("open a descriptor for the helper: %v", err)
	}
	defer fd.close()
	err = fd.signalGroup(0)
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOSYS) {
		t.Skip("this kernel has no signal to a process group through a descriptor")
	}
	if err != nil {
		t.Errorf("signal 0 to the group of the helper: %v", err)
	}
}
