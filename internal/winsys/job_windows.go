package winsys

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Job calls that golang.org/x/sys/windows does not wrap. The library and the
// procedures load on first use.
var (
	procOpenJobObjectW   = kernel32.NewProc("OpenJobObjectW")
	procCreateJobObjectW = kernel32.NewProc("CreateJobObjectW")
	procSetLastError     = kernel32.NewProc("SetLastError")
	procIsProcessInJob   = kernel32.NewProc("IsProcessInJob")
)

// Access rights of a job object.
const (
	jobAssignProcess uint32 = 0x0001
	jobQuery         uint32 = 0x0004
	jobTerminate     uint32 = 0x0008
)

// Information classes of QueryInformationJobObject that the package reads.
const (
	jobObjectBasicAccountingInformation int32 = 1
	jobObjectBasicProcessIDList         int32 = 3
)

// jobBasicAccounting is JOBOBJECT_BASIC_ACCOUNTING_INFORMATION. Only
// ActiveProcesses is read; the other fields keep the layout.
type jobBasicAccounting struct {
	TotalUserTime             int64
	TotalKernelTime           int64
	ThisPeriodTotalUserTime   int64
	ThisPeriodTotalKernelTime int64
	TotalPageFaultCount       uint32
	TotalProcesses            uint32
	ActiveProcesses           uint32
	TotalTerminatedProcesses  uint32
}

// jobProcessIDList is the header of JOBOBJECT_BASIC_PROCESS_ID_LIST. The
// process IDs follow it in memory, one pointer-sized value each.
type jobProcessIDList struct {
	NumberOfAssignedProcesses uint32
	NumberOfProcessIDsInList  uint32
	ProcessIDList             [1]uintptr
}

// jobListTries is how often ProcessIDs asks again when processes join the job
// between two calls.
const jobListTries = 4

// Job is an open handle to a named job object. A job groups processes: a
// process that is assigned to it, and each process that a member starts while
// it is in the job, stays in the job. Closing the handle does not end the
// processes. Call Terminate to end them.
//
// The job is created without KILL_ON_JOB_CLOSE and without any breakaway flag,
// so a process cannot leave it.
type Job struct {
	handle windows.Handle
}

// CreateJob creates the job object with the given name in the session
// namespace. It fails with ErrJobExists when a job with the name exists, and
// with ErrJobName when the name is not of the form of ValidJobName. Both checks
// come before any system call.
//
// The handle is not inheritable. Only InheritableHandle makes a handle that a
// process can inherit.
func CreateJob(name string) (*Job, error) {
	if !ValidJobName(name) {
		return nil, fmt.Errorf("create the job: %w", ErrJobName)
	}
	wide, err := windows.UTF16PtrFromString(`Local\` + name)
	if err != nil {
		return nil, fmt.Errorf("create the job: %w", err)
	}
	handle, existed, err := createJobObject(wide)
	if err != nil {
		return nil, fmt.Errorf("create the job: %w", err)
	}
	if existed {
		// Windows returns a handle to the existing job. The handle is closed
		// without ending any process.
		_ = windows.CloseHandle(handle)
		return nil, fmt.Errorf("create the job: %w", ErrJobExists)
	}
	job := &Job{handle: handle}
	if err := job.setLimits(); err != nil {
		_ = job.Close()
		return nil, err
	}
	return job, nil
}

// createJobObject calls CreateJobObjectW with the name and no security
// attributes. existed reports whether the name was in use: Windows then returns
// a handle to the existing job and sets ERROR_ALREADY_EXISTS, and it sets no
// error code otherwise. x/sys does not read that code when the handle is not
// zero, so the call goes through LazyProc.Call, which reads it at once. The
// error code is cleared first, on the same thread, so an old code does not
// count as the answer of this call.
func createJobObject(wide *uint16) (handle windows.Handle, existed bool, err error) {
	if err := findProcs(procCreateJobObjectW, procSetLastError); err != nil {
		return 0, false, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_, _, _ = procSetLastError.Call(0)
	result, _, callErr := procCreateJobObjectW.Call(0, uintptr(unsafe.Pointer(wide)))
	if result == 0 {
		return 0, false, lastError(callErr)
	}
	return windows.Handle(result), errors.Is(callErr, windows.ERROR_ALREADY_EXISTS), nil
}

// setLimits sets the limits of a new job. No limit flag is set. In particular
// KILL_ON_JOB_CLOSE is absent, so closing the last handle leaves the processes
// running, and BREAKAWAY_OK and SILENT_BREAKAWAY_OK are absent, so a process
// cannot start a child outside the job with CREATE_BREAKAWAY_FROM_JOB.
func (j *Job) setLimits() error {
	// The zero value has no limit flag.
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	_, err := windows.SetInformationJobObject(j.handle,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)))
	if err != nil {
		return fmt.Errorf("set the limits of the job: %w", err)
	}
	return nil
}

// OpenJob opens the job with the given name. It fails with ErrJobNotFound
// when no job has the name, and with ErrJobName when the name is not of the
// form of ValidJobName. The check comes before any system call.
//
// The handle has the rights to query the job and to terminate it.
func OpenJob(name string) (*Job, error) {
	if !ValidJobName(name) {
		return nil, fmt.Errorf("open the job: %w", ErrJobName)
	}
	if err := findProcs(procOpenJobObjectW); err != nil {
		return nil, fmt.Errorf("open the job: %w", err)
	}
	wide, err := windows.UTF16PtrFromString(`Local\` + name)
	if err != nil {
		return nil, fmt.Errorf("open the job: %w", err)
	}
	// The name is not inheritable: bInheritHandle is zero.
	result, _, callErr := procOpenJobObjectW.Call(
		uintptr(jobQuery|jobTerminate), 0, uintptr(unsafe.Pointer(wide)))
	if result == 0 {
		err := lastError(callErr)
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return nil, fmt.Errorf("open the job: %w", ErrJobNotFound)
		}
		return nil, fmt.Errorf("open the job: %w", err)
	}
	return &Job{handle: windows.Handle(result)}, nil
}

// Assign puts the process with the given ID in the job and resumes its
// suspended threads. Start the process with CreateSuspended, so that it runs
// no code before it is in the job.
//
// The process must join the job before its first thread runs, so no child of
// it starts outside the job. When Assign fails, the process may still be
// suspended, and the caller ends it.
func (j *Job) Assign(pid uint32) error {
	if j == nil {
		return nilHandle("assign a process to the job")
	}
	// The handle keeps the ID for the two calls below: Windows does not give
	// the ID to another process while this handle is open.
	process, err := windows.OpenProcess(ProcessSetQuota|ProcessTerminate, false, pid)
	if err != nil {
		return fmt.Errorf("open process %d for the job: %w", pid, err)
	}
	defer func() { _ = windows.CloseHandle(process) }()
	if err := windows.AssignProcessToJobObject(j.handle, process); err != nil {
		return fmt.Errorf("assign process %d to the job: %w", pid, err)
	}
	if err := resumeThreads(pid); err != nil {
		return fmt.Errorf("resume process %d: %w", pid, err)
	}
	return nil
}

// resumeThreads resumes every thread of the process with the given ID. The
// threads are found in a snapshot of the thread table. The caller holds a
// handle to the process, so the ID names the same process during the call.
func resumeThreads(pid uint32) error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return fmt.Errorf("create thread snapshot: %w", err)
	}
	defer func() { _ = windows.CloseHandle(snapshot) }()

	var entry windows.ThreadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	resumed := 0
	err = windows.Thread32First(snapshot, &entry)
	for ; !errors.Is(err, windows.ERROR_NO_MORE_FILES); err = windows.Thread32Next(snapshot, &entry) {
		if err != nil {
			return fmt.Errorf("read thread snapshot: %w", err)
		}
		if entry.OwnerProcessID == pid {
			if err := resumeThread(entry.ThreadID); err != nil {
				return err
			}
			resumed++
		}
	}
	if resumed == 0 {
		return fmt.Errorf("find a thread of process %d: %w", pid, windows.ERROR_NOT_FOUND)
	}
	return nil
}

// resumeThread resumes one thread. The handle has the right to suspend and
// resume only.
func resumeThread(tid uint32) error {
	thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, tid)
	if err != nil {
		return fmt.Errorf("open thread %d: %w", tid, err)
	}
	defer func() { _ = windows.CloseHandle(thread) }()
	if _, err := windows.ResumeThread(thread); err != nil {
		return fmt.Errorf("resume thread %d: %w", tid, err)
	}
	return nil
}

// Contains reports whether the process is in the job. The process handle
// needs ProcessQueryLimited. A process that has ended is in no job.
func (j *Job) Contains(p *Process) (bool, error) {
	if j == nil {
		return false, nilHandle("check the job of a process")
	}
	if p == nil {
		return false, nilHandle("check the job of a process")
	}
	if err := findProcs(procIsProcessInJob); err != nil {
		return false, fmt.Errorf("check the job of a process: %w", err)
	}
	var in int32
	result, _, callErr := procIsProcessInJob.Call(
		uintptr(p.handle), uintptr(j.handle), uintptr(unsafe.Pointer(&in)))
	if !succeeded(result) {
		return false, fmt.Errorf("check the job of a process: %w", lastError(callErr))
	}
	return in != 0, nil
}

// ProcessIDs returns the IDs of the processes in the job. The list is out of
// date as soon as it is read: a process can start or end at any time.
func (j *Job) ProcessIDs() ([]uint32, error) {
	if j == nil {
		return nil, nilHandle("list the processes of the job")
	}
	offset := unsafe.Offsetof(jobProcessIDList{}.ProcessIDList)
	// The buffer is made of pointer-sized words, so the header and the IDs are
	// aligned. The count is grown from the number that Windows reports.
	capacity := 8
	for try := 0; try < jobListTries; try++ {
		bytes := int(offset) + capacity*int(unsafe.Sizeof(uintptr(0)))
		words := make([]uintptr, (bytes+int(unsafe.Sizeof(uintptr(0)))-1)/int(unsafe.Sizeof(uintptr(0))))
		var returned uint32
		err := windows.QueryInformationJobObject(j.handle, jobObjectBasicProcessIDList,
			uintptr(unsafe.Pointer(&words[0])),
			uint32(len(words)*int(unsafe.Sizeof(uintptr(0)))),
			&returned)
		header := (*jobProcessIDList)(unsafe.Pointer(&words[0]))
		if errors.Is(err, windows.ERROR_MORE_DATA) {
			// Windows fills in the header even when the buffer is too small.
			capacity = int(header.NumberOfAssignedProcesses) + 8
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list the processes of the job: %w", err)
		}
		count := int(header.NumberOfProcessIDsInList)
		ids := make([]uint32, 0, count)
		for i := 0; i < count; i++ {
			value := *(*uintptr)(unsafe.Add(unsafe.Pointer(&words[0]), int(offset)+i*int(unsafe.Sizeof(uintptr(0)))))
			ids = append(ids, uint32(value))
		}
		return ids, nil
	}
	return nil, fmt.Errorf("list the processes of the job: %w", windows.ERROR_MORE_DATA)
}

// ActiveProcesses returns the number of processes in the job that have not
// ended. It needs the query right of the handle.
func (j *Job) ActiveProcesses() (int, error) {
	if j == nil {
		return 0, nilHandle("count the processes of the job")
	}
	var info jobBasicAccounting
	var returned uint32
	err := windows.QueryInformationJobObject(j.handle, jobObjectBasicAccountingInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), &returned)
	if err != nil {
		return 0, fmt.Errorf("count the processes of the job: %w", err)
	}
	return int(info.ActiveProcesses), nil
}

// InheritableHandle returns a duplicate of the job handle that a child process
// can inherit, as a syscall.Handle value, and the function that closes it. Use
// it only in the AdditionalInheritedHandles of a start, and call the function
// when the start returns. The child keeps its own copy after that. While a process holds a
// handle to the job, the name of the job stays in use, so the job can be
// opened by name.
//
// This is the only handle of this package that can be inherited. The duplicate
// is the only one with the inherit flag, and the function closes it.
func (j *Job) InheritableHandle() (uintptr, func(), error) {
	if j == nil {
		return 0, func() {}, nilHandle("duplicate the job handle")
	}
	self := windows.CurrentProcess()
	var dup windows.Handle
	if err := windows.DuplicateHandle(self, j.handle, self, &dup, 0, true, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return 0, func() {}, fmt.Errorf("duplicate the job handle: %w", err)
	}
	closed := false
	return uintptr(dup), func() {
		if !closed {
			closed = true
			_ = windows.CloseHandle(dup)
		}
	}, nil
}

// Terminate ends every process in the job with exitCode as the exit code. The
// processes end a short time after the call returns. It needs the terminate
// right of the handle.
func (j *Job) Terminate(exitCode uint32) error {
	if j == nil {
		return nilHandle("terminate the job")
	}
	if err := windows.TerminateJobObject(j.handle, exitCode); err != nil {
		return fmt.Errorf("terminate the job: %w", err)
	}
	return nil
}

// Close closes the handle. The processes in the job are not ended. A second
// call does nothing.
func (j *Job) Close() error {
	if j == nil {
		return nilHandle("close the job")
	}
	if j.handle == 0 {
		return nil
	}
	handle := j.handle
	j.handle = 0
	if err := windows.CloseHandle(handle); err != nil {
		return fmt.Errorf("close job handle: %w", err)
	}
	return nil
}
