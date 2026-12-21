package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

const (
	// killExitCode is the exit code of a process that Stop ended.
	killExitCode = 1
	// systemPID is the ID of the System process. That ID and the ID 0, the
	// idle process, name no process that a program can stop.
	systemPID = 4
)

// windowsSystem is the process code for Windows.
type windowsSystem struct {
	// open is winsys.OpenProcess. Tests replace it to see what the code
	// does when Windows refuses an open.
	open func(pid uint32, access uint32) (*winsys.Process, error)
}

func newWindowsSystem() windowsSystem { return windowsSystem{open: winsys.OpenProcess} }

func newSystem() system { return newWindowsSystem() }

func (windowsSystem) self() int { return os.Getpid() }

func (windowsSystem) processes() ([]procEntry, error) {
	entries, err := winsys.Processes()
	if err != nil {
		return nil, err
	}
	out := make([]procEntry, 0, len(entries))
	for _, entry := range entries {
		out = append(out, procEntry{
			pid:    int(entry.PID),
			parent: int(entry.ParentPID),
			name:   baseName(entry.Exe),
		})
	}
	return out, nil
}

// baseName returns the file name of a program without its folder. The
// process snapshot of Windows gives file names without a folder. This makes
// sure that no path leaves the package.
func baseName(exe string) string {
	if i := strings.LastIndexAny(exe, `\/`); i >= 0 {
		return exe[i+1:]
	}
	return exe
}

// validPID reports whether pid is the ID of a process that the package can
// look at and stop.
//
// Windows gives out process IDs that are multiples of four, and it ignores
// the two low bits of an ID that a program passes in. So the IDs pid+1,
// pid+2 and pid+3 would all open the process pid, while a comparison of the
// numbers takes them for other processes. Such an ID names no process here,
// and neither does the ID of the System process.
func validPID(pid int) bool {
	return pid > systemPID && pid%4 == 0 && uint64(pid) <= math.MaxUint32
}

// openForLook opens the running process pid to read its creation time, and
// for nothing else. The error is errGone when no process has the ID, and when
// the process has ended and only an open handle keeps it in the system. The
// error is errRefused when Windows does not let the caller look at the
// process.
func (s windowsSystem) openForLook(pid int) (*winsys.Process, error) {
	if !validPID(pid) {
		return nil, errGone
	}
	// The query right alone. Windows refuses a wider open of some processes
	// that it lets the caller look at, and a refusal has a meaning here.
	process, err := s.open(uint32(pid), winsys.ProcessQueryLimited)
	switch {
	case errors.Is(err, winsys.ErrProcessNotFound):
		return nil, errGone
	case errors.Is(err, winsys.ErrProcessDenied):
		// Start creates a process with the access token of the caller, so
		// the user of that token can always open a process that Start
		// made. A process that refuses the look is therefore another
		// process: the process of a saved identity has ended, and its ID
		// went to a process of someone else, such as a service.
		//
		// The limit: a process can change its own access rules, and the
		// caller can run as another user, or with fewer rights, than the
		// program that started the process. In these cases a process from
		// Start reads as another process. That leaves it running. It
		// never ends a process of someone else.
		return nil, errRefused
	case err != nil:
		return nil, err
	}
	ended, err := s.ended(process, pid)
	if err == nil && ended {
		err = errGone
	}
	if err != nil {
		process.Close()
		return nil, err
	}
	return process, nil
}

// ended reports whether the process pid has ended. process is an open handle
// to it, for a look only.
func (s windowsSystem) ended(process *winsys.Process, pid int) (bool, error) {
	// A process without an exit code runs. This needs no wait right.
	// Windows gives the code 259 for such a process, so a process that
	// ended with that code reads as running for as long as a handle keeps
	// it in the system.
	has, err := process.HasExitCode()
	if err != nil || !has {
		return false, err
	}
	// Windows sets the exit code when the end begins. The process can hold
	// its memory and its files for some time after that, and only a wait
	// tells when it is gone. process keeps the ID with this process, so the
	// second open is for the same process.
	waiter, err := s.open(uint32(pid), winsys.ProcessSynchronize)
	switch {
	case errors.Is(err, winsys.ErrProcessDenied), errors.Is(err, winsys.ErrProcessNotFound):
		// Without the wait right the exit code is all that tells.
		return true, nil
	case err != nil:
		return false, err
	}
	defer waiter.Close()
	return waiter.Exited()
}

// openRunning opens the running process pid for the given rights, and for
// the rights to look and to wait. The error is errGone when no process has
// the ID, and when the process has ended and only an open handle keeps it in
// the system.
func (s windowsSystem) openRunning(pid int, access uint32) (*winsys.Process, error) {
	if !validPID(pid) {
		return nil, errGone
	}
	process, err := s.open(uint32(pid), access|winsys.ProcessQueryLimited|winsys.ProcessSynchronize)
	if errors.Is(err, winsys.ErrProcessNotFound) {
		return nil, errGone
	}
	if err != nil {
		return nil, err
	}
	exited, err := process.Exited()
	if err == nil && exited {
		err = errGone
	}
	if err != nil {
		process.Close()
		return nil, err
	}
	return process, nil
}

func (s windowsSystem) created(pid int) (int64, error) {
	process, err := s.openForLook(pid)
	if err != nil {
		return 0, err
	}
	defer process.Close()
	return process.CreationTime()
}

// ask runs the helper command, which sends a break event to the console
// process group of id. A process gets a break event only from a process on
// its own console, and the caller must not leave its own console, so a
// short-lived helper process does it.
func (s windowsSystem) ask(ctx context.Context, id Identity, helper []string) error {
	if id.PID == os.Getpid() {
		return errStopSelf
	}
	if len(helper) == 0 {
		return errNoHelper
	}
	// The open handle keeps the process ID with this process while the
	// helper runs. The helper gets only the ID, and it must not attach to a
	// process that got the ID in the meantime.
	process, err := s.openForLook(id.PID)
	if errors.Is(err, errGone) || errors.Is(err, errRefused) {
		// id is gone, or another process has its ID.
		return nil
	}
	if err != nil {
		return err
	}
	defer process.Close()
	created, err := process.CreationTime()
	if err != nil {
		return err
	}
	if created != id.Created {
		return nil
	}

	args := append(slices.Clone(helper[1:]), strconv.Itoa(id.PID))
	cmd := exec.CommandContext(ctx, helper[0], args...)
	// The helper is a console program. Started detached it has no console,
	// so Windows opens no console window for it when the caller has none.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: winsys.DetachedProcess}
	// When ctx ends, the helper is ended. Do not wait for its output longer
	// than this after that.
	cmd.WaitDelay = time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("run the stop helper: %w: %s", err, firstLine(out))
	}
	return nil
}

// firstLine returns the first line of the output of a command, cut to a
// length that fits a log message.
func firstLine(out []byte) string {
	out = bytes.TrimSpace(out)
	if i := bytes.IndexAny(out, "\r\n"); i >= 0 {
		out = out[:i]
	}
	const limit = 300
	if len(out) > limit {
		out = out[:limit]
	}
	return string(bytes.ToValidUTF8(out, []byte("\uFFFD")))
}

func (s windowsSystem) kill(id Identity) error {
	if id.PID == os.Getpid() {
		return errStopSelf
	}
	process, err := s.openRunning(id.PID, winsys.ProcessTerminate)
	if errors.Is(err, errGone) {
		return nil
	}
	if err != nil {
		// A refused open is an error here. It does not say whose process
		// this is: Windows can refuse the right to end a process that it
		// lets the caller look at.
		return err
	}
	defer process.Close()
	// The check and the end use one handle. The handle keeps the process ID
	// with this process, so no other process can get between them.
	created, err := process.CreationTime()
	if err != nil {
		return err
	}
	if created != id.Created {
		return nil
	}
	if err := process.Terminate(killExitCode); err != nil {
		// Windows refuses to end a process that ended by itself just now.
		if exited, exitErr := process.Exited(); exitErr == nil && exited {
			return nil
		}
		return err
	}
	return nil
}

// killGroup does nothing: Windows has no call that ends a process group.
func (windowsSystem) killGroup(Identity) error { return nil }

// wait waits on a handle of the process. The handle also gives the exit code
// of a process that the caller did not start.
func (s windowsSystem) wait(ctx context.Context, id Identity) (int, bool, error) {
	if !validPID(id.PID) {
		return 0, false, nil
	}
	process, err := s.open(uint32(id.PID), winsys.ProcessQueryLimited|winsys.ProcessSynchronize)
	switch {
	case errors.Is(err, winsys.ErrProcessNotFound):
		return 0, false, nil
	case errors.Is(err, winsys.ErrProcessDenied):
		// The refusal can be for the wait right alone, so it does not say
		// whose process this is. Only a look says that.
		return s.waitByLooks(ctx, id)
	case err != nil:
		return 0, false, err
	}
	defer process.Close()
	created, err := process.CreationTime()
	if err != nil {
		return 0, false, err
	}
	if created != id.Created {
		// The process of this identity is gone, and its ID has a new owner.
		return 0, false, nil
	}
	for {
		exited, err := process.Wait(waitSlice)
		if err != nil {
			return 0, false, err
		}
		if exited {
			break
		}
		if err := ctx.Err(); err != nil {
			return 0, false, err
		}
	}
	code, err := process.ExitCode()
	if err != nil {
		return 0, false, err
	}
	return int(code), true, nil
}

// waitByLooks waits for a process that Windows does not let the caller wait
// for. It looks at the process again and again until the process is gone. It
// returns at once when the process with the ID is not id. It cannot give the
// exit code.
func (s windowsSystem) waitByLooks(ctx context.Context, id Identity) (int, bool, error) {
	ticker := time.NewTicker(waitSlice)
	defer ticker.Stop()
	for {
		created, err := s.created(id.PID)
		switch {
		case errors.Is(err, errGone), errors.Is(err, errRefused):
			return 0, false, nil
		case err != nil:
			return 0, false, err
		case created != id.Created:
			return 0, false, nil
		}
		select {
		case <-ctx.Done():
			return 0, false, ctx.Err()
		case <-ticker.C:
		}
	}
}

// waitExit waits for the end of the process and returns its exit code. Windows
// keeps the exit code of a process until the last handle closes, so nothing
// needs a process to stay uncollected: keep has no effect here.
func waitExit(process *os.Process, _ bool) (int, bool, error) {
	state, err := process.Wait()
	if err != nil {
		return 0, false, err
	}
	return exitCodeOf(state), true, nil
}

// startFunc is the signature of os.StartProcess. Tests replace the function
// to see the creation flags.
type startFunc func(name string, argv []string, attr *os.ProcAttr) (*os.Process, error)

// launch starts the process of spec with the given standard files. tied
// reports that the process runs inside a job of the caller.
func launch(spec Spec, files []*os.File) (process *os.Process, tied bool, err error) {
	return launchWith(os.StartProcess, spec, files)
}

func launchWith(start startFunc, spec Spec, files []*os.File) (process *os.Process, tied bool, err error) {
	// No console window, but a console: the stop helper attaches to it, and
	// no event on the console of the caller reaches the process. A process
	// group of its own, so that a break event can name the process.
	const flags = winsys.CreateNoWindow | winsys.CreateNewProcessGroup

	argv := append([]string{spec.Program}, spec.Args...)
	attr := &os.ProcAttr{
		Dir:   spec.Dir,
		Env:   completeEnv(spec.Env),
		Files: files,
		// A job can end all its processes when it closes, and the new
		// process must not end with the caller. Leave the jobs of the
		// caller.
		Sys: &syscall.SysProcAttr{CreationFlags: flags | winsys.CreateBreakawayFromJob},
	}
	process, err = start(spec.Program, argv, attr)
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		return process, false, err
	}
	// A job of the caller does not let a process leave. Start the process
	// inside the job: that is better than no start. The caller must know,
	// because such a process ends when the job ends its processes. When the
	// error had another reason, the second try fails in the same way.
	attr.Sys = &syscall.SysProcAttr{CreationFlags: flags}
	process, err = start(spec.Program, argv, attr)
	return process, err == nil, err
}

// stampOf returns the creation stamp of a process that the caller started
// and has not released. The handle of the caller keeps the ID with the
// process, also when the process has ended already.
func stampOf(process *os.Process) (int64, error) {
	if !validPID(process.Pid) {
		return 0, fmt.Errorf("%d is not a process ID", process.Pid)
	}
	opened, err := winsys.OpenProcess(uint32(process.Pid), winsys.ProcessQueryLimited)
	if err != nil {
		return 0, err
	}
	defer opened.Close()
	return opened.CreationTime()
}
