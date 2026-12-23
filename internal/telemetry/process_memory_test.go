package telemetry

import (
	"errors"
	"testing"

	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/winsys"
)

// fakeProcess is an open process of a test. Its values are invented.
type fakeProcess struct {
	created    int64
	working    uint64
	workingErr error
	closed     *int
}

func (p *fakeProcess) CreationTime() (int64, error) { return p.created, nil }

func (p *fakeProcess) WorkingSetBytes() (uint64, error) { return p.working, p.workingErr }

func (p *fakeProcess) Close() error {
	*p.closed++
	return nil
}

// fakeTable is the process table of a test: the processes that exist, and the
// processes whose open is refused. Each open is counted in opens.
type fakeTable struct {
	processes map[uint32]*fakeProcess
	refused   map[uint32]error
	closed    int
	opens     int
}

func (table *fakeTable) open(pid uint32) (memoryProcess, error) {
	table.opens++
	if err, ok := table.refused[pid]; ok {
		return nil, err
	}
	process, ok := table.processes[pid]
	if !ok {
		return nil, winsys.ErrProcessNotFound
	}
	process.closed = &table.closed
	return process, nil
}

// The GPU entries of the test. The process IDs and the adapters are invented.
var testGPU = []winsys.GPUProcessMemory{
	{PID: 100, Adapter: "luid_a", DedicatedBytes: 4 << 30},
	{PID: 100, Adapter: "luid_b", DedicatedBytes: 0},
	{PID: 101, Adapter: "luid_a", DedicatedBytes: 2 << 30},
	{PID: 900, Adapter: "luid_a", DedicatedBytes: 8 << 30},
}

func gpuReturning(entries []winsys.GPUProcessMemory) func() ([]winsys.GPUProcessMemory, error) {
	return func() ([]winsys.GPUProcessMemory, error) { return entries, nil }
}

func TestTheSumCoversEveryKeptProcess(t *testing.T) {
	table := &fakeTable{processes: map[uint32]*fakeProcess{
		100: {created: 1, working: 3 << 30},
		101: {created: 2, working: 1 << 30},
	}}
	ids := []proc.Identity{{PID: 100, Created: 1}, {PID: 101, Created: 2}}
	got, err := readProcessMemory(ids, table.open, gpuReturning(testGPU))
	if err != nil {
		t.Fatalf("readProcessMemory: %v", err)
	}
	if got.RAMBytes == nil || *got.RAMBytes != 4<<30 {
		t.Errorf("RAMBytes = %v, want %d", got.RAMBytes, int64(4<<30))
	}
	// Process 100 holds 4 GiB on adapter luid_a and 0 on luid_b, and process
	// 101 holds 2 GiB on luid_a: 6 GiB on that adapter.
	if got.GPUBytes == nil || *got.GPUBytes != 6<<30 {
		t.Errorf("GPUBytes = %v, want %d", got.GPUBytes, int64(6<<30))
	}
}

func TestAnotherProcessIsNotCounted(t *testing.T) {
	table := &fakeTable{processes: map[uint32]*fakeProcess{
		100: {created: 1, working: 1 << 30},
	}}
	ids := []proc.Identity{{PID: 100, Created: 1}}
	got, err := readProcessMemory(ids, table.open, gpuReturning(testGPU))
	if err != nil {
		t.Fatalf("readProcessMemory: %v", err)
	}
	// Process 900 has 8 GiB on luid_a and is not in the list.
	if got.GPUBytes == nil || *got.GPUBytes != 4<<30 {
		t.Errorf("GPUBytes = %v, want %d", got.GPUBytes, int64(4<<30))
	}
	if got.RAMBytes == nil || *got.RAMBytes != 1<<30 {
		t.Errorf("RAMBytes = %v, want %d", got.RAMBytes, int64(1<<30))
	}
}

func TestAProcessListedTwiceCountsOnce(t *testing.T) {
	table := &fakeTable{processes: map[uint32]*fakeProcess{
		100: {created: 1, working: 1 << 30},
	}}
	ids := []proc.Identity{{PID: 100, Created: 1}, {PID: 100, Created: 1}}
	got, err := readProcessMemory(ids, table.open, gpuReturning(testGPU))
	if err != nil {
		t.Fatalf("readProcessMemory: %v", err)
	}
	if got.RAMBytes == nil || *got.RAMBytes != 1<<30 {
		t.Errorf("RAMBytes = %v, want %d: a process counts once", got.RAMBytes, int64(1<<30))
	}
	if got.GPUBytes == nil || *got.GPUBytes != 4<<30 {
		t.Errorf("GPUBytes = %v, want %d: a process counts once", got.GPUBytes, int64(4<<30))
	}
}

func TestAReusedIDIsLeftOut(t *testing.T) {
	// Process 100 ended, and Windows gave its ID to a newer process: the
	// creation time differs from the saved identity.
	table := &fakeTable{processes: map[uint32]*fakeProcess{
		100: {created: 99, working: 5 << 30},
		101: {created: 2, working: 1 << 30},
	}}
	ids := []proc.Identity{{PID: 100, Created: 1}, {PID: 101, Created: 2}}
	got, err := readProcessMemory(ids, table.open, gpuReturning(testGPU))
	if err != nil {
		t.Fatalf("readProcessMemory: %v", err)
	}
	if got.RAMBytes == nil || *got.RAMBytes != 1<<30 {
		t.Errorf("RAMBytes = %v, want %d: the reused ID must not count", got.RAMBytes, int64(1<<30))
	}
	if got.GPUBytes == nil || *got.GPUBytes != 2<<30 {
		t.Errorf("GPUBytes = %v, want %d: the reused ID must not count", got.GPUBytes, int64(2<<30))
	}
}

func TestAProcessThatEndedGivesNothing(t *testing.T) {
	table := &fakeTable{processes: map[uint32]*fakeProcess{}}
	ids := []proc.Identity{{PID: 100, Created: 1}}
	gpuCalls := 0
	gpu := func() ([]winsys.GPUProcessMemory, error) {
		gpuCalls++
		return testGPU, nil
	}
	got, err := readProcessMemory(ids, table.open, gpu)
	if err != nil {
		t.Fatalf("readProcessMemory: %v", err)
	}
	if got.RAMBytes != nil || got.GPUBytes != nil {
		t.Errorf("got %+v, want both nil", got)
	}
	if gpuCalls != 0 {
		t.Errorf("the GPU counters were read %d times for no process, want 0", gpuCalls)
	}
}

func TestARefusedOpenGivesNilAndAnError(t *testing.T) {
	table := &fakeTable{
		processes: map[uint32]*fakeProcess{101: {created: 2, working: 1 << 30}},
		refused:   map[uint32]error{100: winsys.ErrProcessDenied},
	}
	ids := []proc.Identity{{PID: 100, Created: 1}, {PID: 101, Created: 2}}
	got, err := readProcessMemory(ids, table.open, gpuReturning(testGPU))
	if err == nil {
		t.Error("readProcessMemory: no error for a refused open")
	}
	if !errors.Is(err, winsys.ErrProcessDenied) {
		t.Errorf("error = %v, want it to hold ErrProcessDenied", err)
	}
	if got.RAMBytes != nil || got.GPUBytes != nil {
		t.Errorf("got %+v, want both nil after a refused open", got)
	}
}

func TestTwoAdaptersGiveTheLargerAndNotTheSum(t *testing.T) {
	entries := []winsys.GPUProcessMemory{
		{PID: 100, Adapter: "luid_a", DedicatedBytes: 4 << 30},
		{PID: 100, Adapter: "luid_b", DedicatedBytes: 3 << 30},
	}
	table := &fakeTable{processes: map[uint32]*fakeProcess{100: {created: 1, working: 1}}}
	got, err := readProcessMemory([]proc.Identity{{PID: 100, Created: 1}}, table.open, gpuReturning(entries))
	if err != nil {
		t.Fatalf("readProcessMemory: %v", err)
	}
	if got.GPUBytes == nil || *got.GPUBytes != 4<<30 {
		t.Errorf("GPUBytes = %v, want the larger adapter %d", got.GPUBytes, int64(4<<30))
	}
}

// A partial sum is never given: an unreadable entry of a kept process makes
// the GPU number nil, even when the readable entries add up to zero.
func TestAnUnreadableEntryOfAKeptProcessGivesNilAndNotAPartialSum(t *testing.T) {
	entries := []winsys.GPUProcessMemory{
		{PID: 100, Adapter: "luid_a", DedicatedBytes: 0},
		{PID: 100, Adapter: "luid_a", Unreadable: true},
	}
	table := &fakeTable{processes: map[uint32]*fakeProcess{100: {created: 1, working: 1}}}
	got, err := readProcessMemory([]proc.Identity{{PID: 100, Created: 1}}, table.open, gpuReturning(entries))
	if err != nil {
		t.Fatalf("readProcessMemory: %v", err)
	}
	if got.GPUBytes != nil {
		t.Errorf("GPUBytes = %d, want nil for an unreadable entry", *got.GPUBytes)
	}
	if got.RAMBytes == nil {
		t.Error("RAMBytes is nil, but the working set read worked")
	}
}

// An unreadable entry of another process does not spoil the sum of the kept ones.
func TestAnUnreadableEntryOfAnotherProcessIsNotCounted(t *testing.T) {
	entries := []winsys.GPUProcessMemory{
		{PID: 100, Adapter: "luid_a", DedicatedBytes: 4 << 30},
		{PID: 900, Adapter: "luid_a", Unreadable: true},
	}
	table := &fakeTable{processes: map[uint32]*fakeProcess{100: {created: 1, working: 1}}}
	got, err := readProcessMemory([]proc.Identity{{PID: 100, Created: 1}}, table.open, gpuReturning(entries))
	if err != nil {
		t.Fatalf("readProcessMemory: %v", err)
	}
	if got.GPUBytes == nil || *got.GPUBytes != 4<<30 {
		t.Errorf("GPUBytes = %v, want %d", got.GPUBytes, int64(4<<30))
	}
}

func TestNoEntryGivesNilAndNotZero(t *testing.T) {
	table := &fakeTable{processes: map[uint32]*fakeProcess{100: {created: 1, working: 1 << 30}}}
	got, err := readProcessMemory([]proc.Identity{{PID: 100, Created: 1}}, table.open, gpuReturning(nil))
	if err != nil {
		t.Fatalf("readProcessMemory: %v", err)
	}
	if got.GPUBytes != nil {
		t.Errorf("GPUBytes = %d, want nil with no entry", *got.GPUBytes)
	}
	if got.RAMBytes == nil || *got.RAMBytes != 1<<30 {
		t.Errorf("RAMBytes = %v, want %d", got.RAMBytes, int64(1<<30))
	}
}

func TestAFailedCounterReadKeepsTheRAM(t *testing.T) {
	table := &fakeTable{processes: map[uint32]*fakeProcess{100: {created: 1, working: 1 << 30}}}
	gpu := func() ([]winsys.GPUProcessMemory, error) { return nil, winsys.ErrUnsupported }
	got, err := readProcessMemory([]proc.Identity{{PID: 100, Created: 1}}, table.open, gpu)
	if !errors.Is(err, winsys.ErrUnsupported) {
		t.Errorf("error = %v, want it to hold ErrUnsupported", err)
	}
	if got.GPUBytes != nil {
		t.Errorf("GPUBytes = %d, want nil after a failed read", *got.GPUBytes)
	}
	if got.RAMBytes == nil || *got.RAMBytes != 1<<30 {
		t.Errorf("RAMBytes = %v, want %d", got.RAMBytes, int64(1<<30))
	}
}

func TestAFailedWorkingSetReadGivesNoRAMSum(t *testing.T) {
	table := &fakeTable{processes: map[uint32]*fakeProcess{
		100: {created: 1, working: 1 << 30},
		101: {created: 2, workingErr: winsys.ErrUnsupported},
	}}
	ids := []proc.Identity{{PID: 100, Created: 1}, {PID: 101, Created: 2}}
	got, err := readProcessMemory(ids, table.open, gpuReturning(testGPU))
	if err == nil {
		t.Error("readProcessMemory: no error for a failed working set read")
	}
	if got.RAMBytes != nil {
		t.Errorf("RAMBytes = %d, want nil: a partial sum is never given", *got.RAMBytes)
	}
	if got.GPUBytes == nil {
		t.Error("GPUBytes = nil, want the GPU reading to stay")
	}
}

func TestEveryHandleIsClosed(t *testing.T) {
	table := &fakeTable{
		processes: map[uint32]*fakeProcess{
			100: {created: 1, working: 1},
			101: {created: 99, working: 1},
		},
		refused: map[uint32]error{102: winsys.ErrProcessDenied},
	}
	ids := []proc.Identity{
		{PID: 100, Created: 1},
		{PID: 101, Created: 2},
		{PID: 102, Created: 3},
		{PID: 103, Created: 4},
	}
	if _, err := readProcessMemory(ids, table.open, gpuReturning(nil)); err == nil {
		t.Error("readProcessMemory: no error for a refused open")
	}
	// Two processes were opened: 100 and 101. Process 103 does not exist.
	if table.opens != 4 {
		t.Errorf("opens = %d, want 4", table.opens)
	}
	if table.closed != 2 {
		t.Errorf("closed = %d, want 2: every opened handle is closed", table.closed)
	}
}

func TestNoProcessGivesNothingAndNoError(t *testing.T) {
	table := &fakeTable{processes: map[uint32]*fakeProcess{}}
	got, err := readProcessMemory(nil, table.open, gpuReturning(testGPU))
	if err != nil {
		t.Errorf("readProcessMemory: error %v, want none", err)
	}
	if got.RAMBytes != nil || got.GPUBytes != nil {
		t.Errorf("got %+v, want both nil", got)
	}
}
