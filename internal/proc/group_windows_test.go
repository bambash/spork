package proc

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/winsys"
)

// fakeJob stands for the job object of a start. Each call can be made to fail,
// and the fake counts the handles that it released and the job it closed.
type fakeJob struct {
	inheritErr error
	assignErr  error
	released   int
	closed     int
	assigned   []uint32
	// real, when set, gives the handle of a real job, so that the process can
	// inherit a valid handle.
	real *winsys.Job
}

func (j *fakeJob) InheritableHandle() (uintptr, func(), error) {
	if j.inheritErr != nil {
		return 0, func() {}, j.inheritErr
	}
	if j.real == nil {
		return 1, func() { j.released++ }, nil
	}
	handle, release, err := j.real.InheritableHandle()
	if err != nil {
		return 0, func() {}, err
	}
	return handle, func() { release(); j.released++ }, nil
}

func (j *fakeJob) Assign(pid uint32) error {
	j.assigned = append(j.assigned, pid)
	return j.assignErr
}

func (j *fakeJob) Close() error {
	j.closed++
	if j.real != nil {
		return j.real.Close()
	}
	return nil
}

// failingCalls returns the calls of a start in a group, with the given job, and
// a start function that records the processes it made. The plain start is the
// real one, so the fallback is a real process of the test binary.
func failingCalls(job *fakeJob, createErr error, started *[]uint32) groupCalls {
	return groupCalls{
		createJob: func(string) (groupJob, error) {
			if createErr != nil {
				return nil, createErr
			}
			return job, nil
		},
		start: func(name string, argv []string, attr *os.ProcAttr) (*os.Process, error) {
			p, err := os.StartProcess(name, argv, attr)
			if err == nil && started != nil {
				*started = append(*started, uint32(p.Pid))
			}
			return p, err
		},
		plain: launch,
	}
}

// startWithCalls starts a helper of the test binary through a Manager whose
// group start uses the given calls, and returns the identity and the messages.
func startWithCalls(t *testing.T, calls groupCalls) (Identity, *lockedBuffer) {
	t.Helper()
	m, messages := testManagerWithMessages(t)
	m.launchGroup = func(spec Spec, files []*os.File, name string) (launched, error) {
		return launchInGroupWith(calls, spec, files, name)
	}
	spec := helperSpec(t, roleLeaf)
	spec.Group = true
	return startHelper(t, m, spec), messages
}

// checkFallback checks the result of a start whose group failed: the start has
// no group, the warning was logged once with the cause, and the group name is
// not in the log.
func checkFallback(t *testing.T, id Identity, messages *lockedBuffer, cause string) {
	t.Helper()
	if id.Group != "" {
		t.Errorf("Group = %q; want none after the failure", id.Group)
	}
	log := messages.String()
	if n := strings.Count(log, "could not join a group of its own"); n != 1 {
		t.Errorf("the warning was logged %d times; want once. Log:\n%s", n, log)
	}
	if !strings.Contains(log, cause) {
		t.Errorf("the warning does not hold the cause %q. Log:\n%s", cause, log)
	}
	if strings.Contains(log, "spork-group-") {
		t.Error("the log holds the group name")
	}
}

func TestAStartWhoseJobCannotBeCreatedFallsBackAndLogsTheCause(t *testing.T) {
	var started []uint32
	job := &fakeJob{}
	calls := failingCalls(job, errors.New("name in use"), &started)
	id, messages := startWithCalls(t, calls)

	if len(started) != 0 {
		t.Errorf("a suspended process was started %d times; want none without a job", len(started))
	}
	checkFallback(t, id, messages, "create the job: name in use")
}

func TestAStartWhoseHandleCannotBeDuplicatedReleasesTheJobAndFallsBack(t *testing.T) {
	var started []uint32
	job := &fakeJob{inheritErr: errors.New("no duplicate")}
	id, messages := startWithCalls(t, failingCalls(job, nil, &started))

	if len(started) != 0 {
		t.Errorf("a suspended process was started %d times; want none", len(started))
	}
	if job.closed != 1 {
		t.Errorf("the job was closed %d times; want once", job.closed)
	}
	checkFallback(t, id, messages, "duplicate the job handle: no duplicate")
}

// TestAStartWhoseJoinFailsEndsTheSuspendedProcessAndFallsBack covers the join
// and the resume, which Assign does together: both leave the process suspended.
func TestAStartWhoseJoinFailsEndsTheSuspendedProcessAndFallsBack(t *testing.T) {
	var started []uint32
	real, err := winsys.CreateJob("spork-group-5e1f0a2c3d4b6f708192a3b4c5d6e7f8")
	if err != nil {
		t.Fatalf("CreateJob = %v", err)
	}
	job := &fakeJob{assignErr: errors.New("access denied"), real: real}
	id, messages := startWithCalls(t, failingCalls(job, nil, &started))

	if len(started) != 1 {
		t.Fatalf("started %d suspended processes; want one", len(started))
	}
	if job.released != 1 {
		t.Errorf("the inheritable handle was released %d times; want once", job.released)
	}
	if job.closed != 1 {
		t.Errorf("the job was closed %d times; want once", job.closed)
	}
	if err := waitForGone(started[0]); err != nil {
		t.Errorf("the suspended process is still there: %v", err)
	}
	checkFallback(t, id, messages, "join the job: access denied")
}

// waitForGone waits until the process with the ID has ended, and returns an
// error when it has not.
func waitForGone(pid uint32) error {
	sys := windowsSystem{open: winsys.OpenProcess}
	deadline := time.Now().Add(waitLimit)
	for {
		_, err := sys.created(int(pid))
		if errors.Is(err, errGone) {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("the process has not ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
