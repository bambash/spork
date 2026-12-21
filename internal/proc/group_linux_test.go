package proc

import (
	"errors"
	"syscall"
	"testing"
)

// TestLinuxLeaderIsNotCollectedBeforeTheGroupIsSignalled starts a leader in a
// group, ends it, and checks that its entry is kept until the group has ended.
// The leader is a child of this test, so the test may end it.
func TestLinuxLeaderIsNotCollectedBeforeTheGroupIsSignalled(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleLeaf)
	spec.Group = true
	root := startHelper(t, m, spec)

	if err := syscall.Kill(root.PID, syscall.SIGKILL); err != nil {
		t.Fatalf("kill the leader: %v", err)
	}
	code, known, err := m.Wait(testContext(t), root)
	if err != nil || !known || code != 128+int(syscall.SIGKILL) {
		t.Fatalf("Wait = %d, %v, %v; want the SIGKILL code", code, known, err)
	}
	st, err := linuxSystem{root: procfs}.stat(root.PID)
	if err != nil || !st.ended() {
		t.Fatalf("the entry of the leader = %+v, %v; want an ended entry that is not collected", st, err)
	}

	if err := m.Stop(testContext(t), root, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if _, err := (linuxSystem{root: procfs}).stat(root.PID); !errors.Is(err, errGone) {
		t.Errorf("after Stop the entry of the leader = %v; want it collected", err)
	}
}
