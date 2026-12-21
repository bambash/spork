package winsys

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// roleTree is a helper that starts one child of its own with roleSleep, prints
// the child's ID, and then sleeps. Its child is the grandchild of a test. It
// is selected in init, not in TestMain, which is in process_windows_test.go and
// rejects roles it does not know.
const roleTree = "job-tree"

// exitJob is the exit code that Terminate gives the members of a job in the
// tests.
const exitJob = 7

// detachedFlag is DETACHED_PROCESS. A detached helper has no console. Windows
// creates a console host only for a console program that has one, so no
// console host joins the job of the test.
const detachedFlag uint32 = 0x00000008

func init() {
	if os.Getenv(roleEnv) == roleTree {
		os.Exit(runTree())
	}
}

// runTree is the body of the roleTree helper. The grandchild has no output: its
// output goes to the null device, so it cannot block the helper.
func runTree() int {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "find the test binary:", err)
		return 2
	}
	grandchild := exec.Command(exe)
	grandchild.Env = append(os.Environ(), roleEnv+"="+roleSleep)
	grandchild.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedFlag}
	if err := grandchild.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "start the grandchild:", err)
		return 1
	}
	fmt.Printf("grandchild %d\n", grandchild.Process.Pid)
	fmt.Println("ready")
	time.Sleep(roleLifetime)
	return exitNoBreak
}

// newJobName returns a new name of the form of ValidJobName. The 128 random
// bits make a clash with another test impossible in practice.
func newJobName(t *testing.T) string {
	t.Helper()
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		t.Fatalf("random name: %v", err)
	}
	name := jobNamePrefix + hex.EncodeToString(random)
	if !ValidJobName(name) {
		t.Fatalf("the generated name %q has no valid form", name)
	}
	return name
}

// createJob creates a job of a new name. The test ends the job's processes and
// closes its handle when the test ends. These are the only processes that the
// test ends by name: they are members of a job that the test created.
func createJob(t *testing.T) (*Job, string) {
	t.Helper()
	name := newJobName(t)
	job, err := CreateJob(name)
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	t.Cleanup(func() {
		if job.handle != 0 {
			_ = job.Terminate(exitJob)
			_ = job.Close()
		}
	})
	return job, name
}

// startSuspended starts the test binary as a helper with its first thread
// suspended, and returns it with a reader of its output. The helper runs no
// code until the test assigns and resumes it. inherit lists the handles that
// the child inherits. The helper is killed and waited for when the test ends,
// whatever happened before.
func startSuspended(t *testing.T, role string, inherit []syscall.Handle) (*helper, *bufio.Reader) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test binary: %v", err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), roleEnv+"="+role)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags:              detachedFlag | CreateSuspended,
		AdditionalInheritedHandles: inherit,
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("make the output pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the %s helper: %v", role, err)
	}

	// A command can be waited for once, and this goroutine is the only caller
	// of Wait. The helper ends only when the test kills it, after the reads.
	h := &helper{cmd: cmd, ended: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(h.ended)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-h.ended
	})
	return h, bufio.NewReader(stdout)
}

// startInJob starts a suspended helper with startSuspended, assigns it to job,
// and so resumes it. The helper is ended when the test ends. Its cleanup runs
// before the cleanup of the job, which ends the rest.
func startInJob(t *testing.T, job *Job, role string, inherit []syscall.Handle) (*helper, *bufio.Reader) {
	t.Helper()
	h, reader := startSuspended(t, role, inherit)
	if err := job.Assign(uint32(h.pid())); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	return h, reader
}

// readLine reads one line of a helper's output. It fails the test after the
// timeout, so a helper that prints nothing does not stop the test run.
func readLine(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	lines := make(chan string, 1)
	go func() {
		line, _ := r.ReadString('\n')
		lines <- strings.TrimSpace(line)
	}()
	select {
	case line := <-lines:
		return line
	case <-time.After(15 * time.Second):
		t.Fatal("the helper printed no line")
		return ""
	}
}

// waitUntil calls check until it returns true, and fails the test after the
// deadline. It is used where the system needs a short time after a call, such
// as the end of a job's processes.
func waitUntil(t *testing.T, what string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not true after 15 seconds", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestJobNameIsRefusedWithoutASystemCall(t *testing.T) {
	names := []string{
		`Global\spork-group-0123456789abcdef0123456789abcdef`,
		`Local\spork-group-0123456789abcdef0123456789abcdef`,
		"spork-group-0123456789ABCDEF0123456789ABCDEF",
		"spork-group-0123456789abcdef",
		"",
	}
	for _, name := range names {
		if job, err := CreateJob(name); !errors.Is(err, ErrJobName) || job != nil {
			t.Errorf("CreateJob(%q) = %v, %v; want ErrJobName", name, job, err)
		}
		if job, err := OpenJob(name); !errors.Is(err, ErrJobName) || job != nil {
			t.Errorf("OpenJob(%q) = %v, %v; want ErrJobName", name, job, err)
		}
	}
}

func TestCreateJobRefusesANameThatExists(t *testing.T) {
	job, name := createJob(t)
	second, err := CreateJob(name)
	if !errors.Is(err, ErrJobExists) {
		second.Close()
		t.Fatalf("second CreateJob: error = %v, want ErrJobExists", err)
	}
	// The refusal closes its handle and leaves the first job as it was.
	if _, err := job.ActiveProcesses(); err != nil {
		t.Errorf("the first job after the refusal: %v", err)
	}
}

func TestOpenJobOfAMissingNameIsNotFound(t *testing.T) {
	job, err := OpenJob(newJobName(t))
	if !errors.Is(err, ErrJobNotFound) {
		job.Close()
		t.Fatalf("OpenJob: error = %v, want ErrJobNotFound", err)
	}
}

// After the last handle closes, the name is gone: no process holds a handle
// to this job.
func TestAfterTheLastHandleClosesTheNameIsGone(t *testing.T) {
	name := newJobName(t)
	job, err := CreateJob(name)
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	if err := job.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := OpenJob(name); !errors.Is(err, ErrJobNotFound) {
		t.Errorf("OpenJob after the last handle closed: error = %v, want ErrJobNotFound", err)
	}
}

// The job has no kill-on-close flag and no breakaway flag.
func TestJobLimitsAllowNoBreakaway(t *testing.T) {
	job, _ := createJob(t)
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	var returned uint32
	err := windows.QueryInformationJobObject(job.handle, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), &returned)
	if err != nil {
		t.Fatalf("QueryInformationJobObject: %v", err)
	}
	forbidden := uint32(windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE |
		windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK |
		windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK)
	if flags := info.BasicLimitInformation.LimitFlags; flags&forbidden != 0 {
		t.Errorf("limit flags = %#x, want none of %#x", flags, forbidden)
	}
}

func TestAJobTakesASuspendedProcessAndResumesIt(t *testing.T) {
	job, _ := createJob(t)
	child, reader := startInJob(t, job, roleSleep, nil)
	// The child prints its line only after it was resumed, so the line proves
	// that the resume happened.
	if line := readLine(t, reader); line != "ready" {
		t.Fatalf("the child printed %q, want ready", line)
	}

	process, err := OpenProcess(uint32(child.pid()), ProcessQueryLimited)
	if err != nil {
		t.Fatalf("OpenProcess: %v", err)
	}
	defer process.Close()
	if in, err := job.Contains(process); err != nil || !in {
		t.Errorf("Contains(child) = %v, %v; want true, nil", in, err)
	}
	ids, err := job.ProcessIDs()
	if err != nil {
		t.Fatalf("ProcessIDs: %v", err)
	}
	if !containsID(ids, uint32(child.pid())) {
		t.Errorf("ProcessIDs = %v, want it to hold %d", ids, child.pid())
	}
	if n, err := job.ActiveProcesses(); err != nil || n < 1 {
		t.Errorf("ActiveProcesses = %d, %v; want at least 1, nil", n, err)
	}
}

// The test process is not in a job the test created, so the check is false
// for it, and its ID is not in the list.
func TestAProcessThatIsNotInTheJobIsNotAMember(t *testing.T) {
	job, _ := createJob(t)
	self, err := OpenProcess(uint32(os.Getpid()), ProcessQueryLimited)
	if err != nil {
		t.Fatalf("OpenProcess of this process: %v", err)
	}
	defer self.Close()
	if in, err := job.Contains(self); err != nil || in {
		t.Errorf("Contains(this process) = %v, %v; want false, nil", in, err)
	}
	ids, err := job.ProcessIDs()
	if err != nil {
		t.Fatalf("ProcessIDs: %v", err)
	}
	if containsID(ids, uint32(os.Getpid())) {
		t.Errorf("ProcessIDs = %v holds this process", ids)
	}
}

func TestAnEmptyJobHasNoProcesses(t *testing.T) {
	job, _ := createJob(t)
	ids, err := job.ProcessIDs()
	if err != nil || len(ids) != 0 {
		t.Errorf("ProcessIDs of an empty job = %v, %v; want none, nil", ids, err)
	}
	if n, err := job.ActiveProcesses(); err != nil || n != 0 {
		t.Errorf("ActiveProcesses of an empty job = %d, %v; want 0, nil", n, err)
	}
}

// An ID that no process has is refused by the open, and the job is not
// changed.
func TestAssignOfAnUnusedIDFails(t *testing.T) {
	job, _ := createJob(t)
	const unused = 0xFFFFFFF0
	if err := job.Assign(unused); err == nil {
		t.Error("Assign of an unused process ID succeeded")
	}
	if n, err := job.ActiveProcesses(); err != nil || n != 0 {
		t.Errorf("ActiveProcesses after the refused Assign = %d, %v; want 0, nil", n, err)
	}
}

// Closing the handle leaves the processes running: the job has no kill on
// close. The test ends the child itself, through its helper handle.
func TestAJobDoesNotEndItsProcessesWhenItsHandleCloses(t *testing.T) {
	job, _ := createJob(t)
	child, reader := startInJob(t, job, roleSleep, nil)
	if line := readLine(t, reader); line != "ready" {
		t.Fatalf("the child printed %q, want ready", line)
	}
	if err := job.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	process, err := OpenProcess(uint32(child.pid()), ProcessSynchronize)
	if err != nil {
		t.Fatalf("OpenProcess: %v", err)
	}
	defer process.Close()
	if exited, err := process.Wait(300 * time.Millisecond); err != nil || exited {
		t.Errorf("Wait after the job closed = %v, %v; want false, nil: the child must still run", exited, err)
	}
}

// Ending the job ends the child and the grandchild that the child started. The
// grandchild joins the job because the job forbids a breakaway.
func TestEndingTheJobEndsTheChildAndTheGrandchild(t *testing.T) {
	job, _ := createJob(t)
	child, reader := startInJob(t, job, roleTree, nil)

	var grandchild int
	if _, err := fmt.Sscanf(readLine(t, reader), "grandchild %d", &grandchild); err != nil {
		t.Fatalf("the helper did not print the grandchild: %v", err)
	}
	if line := readLine(t, reader); line != "ready" {
		t.Fatalf("the helper printed %q, want ready", line)
	}
	ids, err := job.ProcessIDs()
	if err != nil {
		t.Fatalf("ProcessIDs: %v", err)
	}
	if !containsID(ids, uint32(child.pid())) || !containsID(ids, uint32(grandchild)) {
		t.Fatalf("ProcessIDs = %v, want the child %d and the grandchild %d", ids, child.pid(), grandchild)
	}

	grand, err := OpenProcess(uint32(grandchild), ProcessSynchronize|ProcessQueryLimited)
	if err != nil {
		t.Fatalf("OpenProcess of the grandchild: %v", err)
	}
	defer grand.Close()

	if err := job.Terminate(exitJob); err != nil {
		t.Fatalf("Terminate: %v", err)
	}
	if code := waitExit(t, child); code != exitJob {
		t.Errorf("the child ended with code %d, want %d", code, exitJob)
	}
	if exited, err := grand.Wait(15 * time.Second); err != nil || !exited {
		t.Fatalf("the grandchild did not end: %v, %v", exited, err)
	}
	if code, err := grand.ExitCode(); err != nil || code != exitJob {
		t.Errorf("the grandchild's exit code = %d, %v; want %d", code, err, exitJob)
	}
	waitUntil(t, "the job has no active process", func() bool {
		n, err := job.ActiveProcesses()
		return err == nil && n == 0
	})
}

// While a process holds the inherited handle, the name stays in use, so a
// second handle can open the job by name. This is the case of a daemon that
// ended while its engine runs.
func TestTheInheritedHandleKeepsTheNameWhileTheChildRuns(t *testing.T) {
	job, name := createJob(t)
	dup, release, err := job.InheritableHandle()
	if err != nil {
		t.Fatalf("InheritableHandle: %v", err)
	}
	child, _ := startInJob(t, job, roleSleep, []syscall.Handle{syscall.Handle(dup)})
	release()
	release()
	if err := job.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	open, err := OpenJob(name)
	if err != nil {
		t.Fatalf("OpenJob while the child holds the handle: %v", err)
	}
	if n, err := open.ActiveProcesses(); err != nil || n != 1 {
		t.Errorf("ActiveProcesses through the open handle = %d, %v; want 1, nil", n, err)
	}
	if err := open.Close(); err != nil {
		t.Fatalf("Close of the opened job: %v", err)
	}

	if err := child.cmd.Process.Kill(); err != nil {
		t.Fatalf("end the child: %v", err)
	}
	waitExit(t, child)
	waitUntil(t, "the name is gone after the child ended", func() bool {
		open, err := OpenJob(name)
		if err == nil {
			open.Close()
			return false
		}
		return errors.Is(err, ErrJobNotFound)
	})
}

// Two handles to one job name reach the same job: a process in it is listed
// by both.
func TestOpenJobFindsTheJobByItsName(t *testing.T) {
	job, name := createJob(t)
	child, reader := startInJob(t, job, roleSleep, nil)
	if line := readLine(t, reader); line != "ready" {
		t.Fatalf("the child printed %q, want ready", line)
	}
	open, err := OpenJob(name)
	if err != nil {
		t.Fatalf("OpenJob: %v", err)
	}
	defer open.Close()
	ids, err := open.ProcessIDs()
	if err != nil {
		t.Fatalf("ProcessIDs of the opened job: %v", err)
	}
	if !containsID(ids, uint32(child.pid())) {
		t.Errorf("the opened job lists %v, want it to hold %d", ids, child.pid())
	}
}

// The inherited duplicate is closed by its function. Calling the function
// again does nothing.
func TestInheritableHandleCanBeReleasedTwice(t *testing.T) {
	job, _ := createJob(t)
	_, release, err := job.InheritableHandle()
	if err != nil {
		t.Fatalf("InheritableHandle: %v", err)
	}
	release()
	release()
}

func TestJobCloseTwice(t *testing.T) {
	job, _ := createJob(t)
	if err := job.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := job.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func TestJobConstantsMatchWindows(t *testing.T) {
	tests := []struct {
		name      string
		got, want uint32
	}{
		{"CreateSuspended", CreateSuspended, windows.CREATE_SUSPENDED},
		{"detachedFlag", detachedFlag, windows.DETACHED_PROCESS},
		{"ProcessSetQuota", ProcessSetQuota, windows.PROCESS_SET_QUOTA},
		{"jobObjectBasicAccountingInformation", uint32(jobObjectBasicAccountingInformation), uint32(windows.JobObjectBasicAccountingInformation)},
		{"jobObjectBasicProcessIDList", uint32(jobObjectBasicProcessIDList), uint32(windows.JobObjectBasicProcessIdList)},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %#x, want %#x", tt.name, tt.got, tt.want)
		}
	}
}

// The layout of the structures that the calls read. A change of a field type
// moves the offsets, and the calls would read the wrong values.
func TestJobStructureLayouts(t *testing.T) {
	if got := unsafe.Sizeof(jobBasicAccounting{}); got != 48 {
		t.Errorf("size of the accounting information = %d, want 48", got)
	}
	var list jobProcessIDList
	if got := unsafe.Offsetof(list.ProcessIDList); got != 8 {
		t.Errorf("offset of the process IDs = %d, want 8", got)
	}
}

// The names of the procedures that the package loads. The library is
// kernel32, as Windows documents for both calls. The argument counts are
// pinned by the Go signatures in job_signatures_test.go.
func TestJobProcedureNames(t *testing.T) {
	if kernel32.Name != "kernel32.dll" {
		t.Errorf("library = %q, want kernel32.dll", kernel32.Name)
	}
	tests := []struct {
		proc *windows.LazyProc
		want string
	}{
		{procOpenJobObjectW, "OpenJobObjectW"},
		{procIsProcessInJob, "IsProcessInJob"},
	}
	for _, tt := range tests {
		if tt.proc.Name != tt.want {
			t.Errorf("procedure = %q, want %q", tt.proc.Name, tt.want)
		}
	}
}

// A closed job and a zero Job refuse every method with ErrJobClosed. The guard
// is the first statement of each method, so no system call is made. The
// arguments are chosen so that a call which reached the system would fail with
// another error.
func TestAClosedOrZeroJobRefusesEveryMethod(t *testing.T) {
	closed, _ := createJob(t)
	if err := closed.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for label, job := range map[string]*Job{"closed": closed, "zero": {}} {
		calls := []struct {
			name string
			call func() error
		}{
			{"Assign", func() error { return job.Assign(0xFFFFFFF0) }},
			{"Contains", func() error { _, err := job.Contains(&Process{}); return err }},
			{"ProcessIDs", func() error { _, err := job.ProcessIDs(); return err }},
			{"ActiveProcesses", func() error { _, err := job.ActiveProcesses(); return err }},
			{"InheritableHandle", func() error { _, _, err := job.InheritableHandle(); return err }},
			{"Terminate", func() error { return job.Terminate(exitJob) }},
		}
		for _, tt := range calls {
			if err := tt.call(); !errors.Is(err, ErrJobClosed) {
				t.Errorf("%s job, %s: error = %v, want ErrJobClosed", label, tt.name, err)
			}
		}
	}
	if err := (&Job{}).Close(); err != nil {
		t.Errorf("Close of a zero job: %v, want nil", err)
	}
}

// A job from OpenJob reads: it lists its members, counts them and tests
// membership. Terminate is refused with ErrJobNotOwned, and the member still
// runs.
func TestOpenJobReadsButCannotEnd(t *testing.T) {
	job, name := createJob(t)
	child, reader := startInJob(t, job, roleSleep, nil)
	if line := readLine(t, reader); line != "ready" {
		t.Fatalf("the child printed %q, want ready", line)
	}
	open, err := OpenJob(name)
	if err != nil {
		t.Fatalf("OpenJob: %v", err)
	}
	defer open.Close()

	process, err := OpenProcess(uint32(child.pid()), ProcessQueryLimited|ProcessSynchronize)
	if err != nil {
		t.Fatalf("OpenProcess: %v", err)
	}
	defer process.Close()
	if in, err := open.Contains(process); err != nil || !in {
		t.Errorf("Contains through the opened job = %v, %v; want true, nil", in, err)
	}
	ids, err := open.ProcessIDs()
	if err != nil || !containsID(ids, uint32(child.pid())) {
		t.Errorf("ProcessIDs through the opened job = %v, %v; want the child %d", ids, err, child.pid())
	}
	if n, err := open.ActiveProcesses(); err != nil || n != 1 {
		t.Errorf("ActiveProcesses through the opened job = %d, %v; want 1, nil", n, err)
	}

	if err := open.Terminate(exitJob); !errors.Is(err, ErrJobNotOwned) {
		t.Errorf("Terminate on an opened job: error = %v, want ErrJobNotOwned", err)
	}
	if exited, err := process.Wait(300 * time.Millisecond); err != nil || exited {
		t.Errorf("the member after the refused Terminate: exited = %v, %v; want false, nil", exited, err)
	}
}

// Assign on a job from OpenJob is refused by Windows: the handle has no assign
// right. The suspended process stays out of the job.
func TestOpenJobRefusesAssign(t *testing.T) {
	job, name := createJob(t)
	open, err := OpenJob(name)
	if err != nil {
		t.Fatalf("OpenJob: %v", err)
	}
	defer open.Close()

	// The helper is suspended and not assigned. The cleanup ends it.
	child, _ := startSuspended(t, roleSleep, nil)
	if err := open.Assign(uint32(child.pid())); err == nil {
		t.Error("Assign on a job from OpenJob succeeded")
	}
	ids, err := job.ProcessIDs()
	if err != nil || containsID(ids, uint32(child.pid())) {
		t.Errorf("ProcessIDs after the refused Assign = %v, %v; want no %d", ids, err, child.pid())
	}
}

// Contains stays true for a handle to a member that has ended: the handle keeps
// the process record. The job no longer counts the member.
func TestContainsOfAnEndedMemberStaysTrue(t *testing.T) {
	job, _ := createJob(t)
	child, reader := startInJob(t, job, roleSleep, nil)
	if line := readLine(t, reader); line != "ready" {
		t.Fatalf("the child printed %q, want ready", line)
	}
	process, err := OpenProcess(uint32(child.pid()), ProcessQueryLimited|ProcessSynchronize)
	if err != nil {
		t.Fatalf("OpenProcess: %v", err)
	}
	defer process.Close()

	if err := child.cmd.Process.Kill(); err != nil {
		t.Fatalf("end the child: %v", err)
	}
	waitExit(t, child)
	if exited, err := process.Exited(); err != nil || !exited {
		t.Fatalf("Exited after the kill = %v, %v; want true, nil", exited, err)
	}
	if in, err := job.Contains(process); err != nil || !in {
		t.Errorf("Contains on the handle of the ended member = %v, %v; want true, nil", in, err)
	}
	waitUntil(t, "the job has no active process", func() bool {
		n, err := job.ActiveProcesses()
		return err == nil && n == 0
	})
}

// Contains on a live job with a nil process returns ErrNilHandle before any
// system call.
func TestContainsWithANilProcess(t *testing.T) {
	job, _ := createJob(t)
	if in, err := job.Contains(nil); !errors.Is(err, ErrNilHandle) || in {
		t.Errorf("Contains(nil) = %v, %v; want false, ErrNilHandle", in, err)
	}
}

// Terminate on a job with no member succeeds.
func TestTerminateOfAnEmptyJobSucceeds(t *testing.T) {
	job, _ := createJob(t)
	if err := job.Terminate(exitJob); err != nil {
		t.Errorf("Terminate of an empty job: %v", err)
	}
}

// ProcessIDs grows its buffer when the first one is too small. The first size
// is one ID, and two members make the first call fail.
func TestProcessIDsGrowsItsBuffer(t *testing.T) {
	job, _ := createJob(t)
	first, reader := startInJob(t, job, roleSleep, nil)
	if line := readLine(t, reader); line != "ready" {
		t.Fatalf("the first child printed %q, want ready", line)
	}
	second, reader := startInJob(t, job, roleSleep, nil)
	if line := readLine(t, reader); line != "ready" {
		t.Fatalf("the second child printed %q, want ready", line)
	}
	ids, err := job.processIDs(1, jobListTries)
	if err != nil {
		t.Fatalf("processIDs with a first size of 1: %v", err)
	}
	if !containsID(ids, uint32(first.pid())) || !containsID(ids, uint32(second.pid())) {
		t.Errorf("processIDs = %v, want the children %d and %d", ids, first.pid(), second.pid())
	}
}

// When the tries run out before the buffer is large enough, the call fails
// with ERROR_MORE_DATA.
func TestProcessIDsStopsAfterItsTries(t *testing.T) {
	job, _ := createJob(t)
	for i := 0; i < 2; i++ {
		_, reader := startInJob(t, job, roleSleep, nil)
		if line := readLine(t, reader); line != "ready" {
			t.Fatalf("child %d printed %q, want ready", i, line)
		}
	}
	if ids, err := job.processIDs(1, 1); !errors.Is(err, windows.ERROR_MORE_DATA) {
		t.Errorf("processIDs after one try = %v, %v; want ERROR_MORE_DATA", ids, err)
	}
}

// containsID reports whether the list holds id.
func containsID(ids []uint32, id uint32) bool {
	for _, value := range ids {
		if value == id {
			return true
		}
	}
	return false
}
