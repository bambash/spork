package proc

import (
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
)

// orphanFixture starts a group whose first process starts a leaf and ends.
// It returns the first process, the leaf that the test can check, and the log.
func orphanFixture(t *testing.T, m *Manager) (root, leaf Identity) {
	t.Helper()
	spec := helperSpec(t, roleOrphan)
	spec.Group = true
	root = startHelper(t, m, spec)
	if root.Group == "" && runtime.GOOS == "windows" {
		t.Fatal("the start gave no group on Windows, where the group is a job object")
	}
	line := waitForLine(t, spec.LogFile, "identity ")
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "identity ")), &leaf); err != nil {
		t.Fatalf("bad identity line %q: %v", line, err)
	}
	// The leaf must also go when a test fails.
	endAtCleanup(t, m, leaf)
	waitUntil(t, "the first process has ended", func() bool { return !m.Alive(root) })
	return root, leaf
}

func TestStopOfAGroupEndsTheChildThatOutlivesTheFirstProcess(t *testing.T) {
	m := testManager(t)
	root, leaf := orphanFixture(t, m)

	if !m.Alive(leaf) {
		t.Fatal("the child ended with its first process; the test needs it to outlive the first process")
	}
	if err := m.Stop(testContext(t), root, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v; want nil", err)
	}
	waitUntil(t, "the child has ended", func() bool { return !m.Alive(leaf) })
}

func TestStopOfAGroupWorksFromANewManager(t *testing.T) {
	m := testManager(t)
	root, leaf := orphanFixture(t, m)

	// The identity goes through JSON, as a saved identity does, into a Manager
	// that started nothing.
	saved, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	var back Identity
	if err := json.Unmarshal(saved, &back); err != nil {
		t.Fatal(err)
	}
	fresh := testManager(t)
	err = fresh.Stop(testContext(t), back, StopOptions{})
	if runtime.GOOS == "windows" {
		// The job keeps its name while the first Manager holds it.
		if err != nil {
			t.Fatalf("Stop from a new Manager = %v; want nil", err)
		}
		waitUntil(t, "the child has ended", func() bool { return !fresh.Alive(leaf) })
		return
	}
	// Linux keeps the process group only while the Manager that started the
	// first process holds its entry. The group is then not checked, and the
	// child stays.
	if !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("Stop from a new Manager = %v; want ErrGroupNotFound on Linux", err)
	}
	if !fresh.Alive(leaf) {
		t.Error("the child ended, though its group was not checked")
	}
}

func TestStopOfAGroupEndsNoProcessOutsideIt(t *testing.T) {
	m := testManager(t)
	bystander := startHelper(t, m, helperSpec(t, roleLeaf))
	root, leaf := orphanFixture(t, m)

	if err := m.Stop(testContext(t), root, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v; want nil", err)
	}
	waitUntil(t, "the child has ended", func() bool { return !m.Alive(leaf) })
	if !m.Alive(bystander) {
		t.Error("a process outside the group was ended by the stop of the group")
	}
}

func TestNestedJobRefusalStartsWithoutAGroupAndLogsOnce(t *testing.T) {
	m, messages := testManagerWithMessages(t)
	// The start in a group is refused: the process starts as a start without one.
	m.launchGroup = func(spec Spec, files []*os.File, _ string) (launched, error) {
		process, tied, err := launch(spec, files)
		return launched{process: process, tied: tied}, err
	}
	spec := helperSpec(t, roleLeaf)
	spec.Group = true
	id := startHelper(t, m, spec)

	if id.Group != "" {
		t.Errorf("Group = %q; want none after a refused group", id.Group)
	}
	if n := strings.Count(messages.String(), "could not join a group of its own"); n != 1 {
		t.Errorf("the warning was logged %d times; want once. Log:\n%s", n, messages.String())
	}
	// The process is an ordinary start: its own tree ends.
	if err := m.Stop(testContext(t), id, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if m.Alive(id) {
		t.Error("the process runs after Stop")
	}
}

func TestStopOfAGroupEndsTheFirstProcessAndItsChild(t *testing.T) {
	m := testManager(t)
	spec := helperSpec(t, roleTree)
	spec.Group = true
	root := startHelper(t, m, spec)
	leafPID := readyPID(t, spec.LogFile, "leaf")
	tree, err := m.Tree(root)
	if err != nil {
		t.Fatalf("Tree: %v", err)
	}
	leaf, ok := find(tree, leafPID)
	if !ok {
		t.Fatalf("Tree = %v, which does not hold the child %d", tree, leafPID)
	}

	if err := m.Stop(testContext(t), root, StopOptions{}); err != nil {
		t.Fatalf("Stop = %v; want nil", err)
	}
	if m.Alive(root) || m.Alive(leaf) {
		t.Error("the first process or its child runs after Stop")
	}
}

// A new Manager ends a process of a tree whose first process has ended. The
// identity of the process goes through JSON, as a saved identity does, and a
// wrong creation stamp ends nothing.
func TestANewManagerEndsAProcessOfAnEarlierTree(t *testing.T) {
	m := testManager(t)
	root, leaf, _ := startTree(t, m, modeIgnore)
	if err := m.sys.kill(root); err != nil {
		t.Fatalf("kill the first process: %v", err)
	}
	waitUntil(t, "the first process has ended", func() bool { return !m.Alive(root) })

	saved, err := json.Marshal(leaf)
	if err != nil {
		t.Fatal(err)
	}
	var back Identity
	if err := json.Unmarshal(saved, &back); err != nil {
		t.Fatal(err)
	}
	fresh := testManager(t)
	wrong := back
	wrong.Created++
	if err := fresh.Stop(testContext(t), wrong, StopOptions{}); !errors.Is(err, ErrIdentityMismatch) {
		t.Fatalf("Stop with a wrong creation stamp = %v; want ErrIdentityMismatch", err)
	}
	if !m.Alive(leaf) {
		t.Fatal("the leaf ended with a wrong identity")
	}
	if err := fresh.Stop(testContext(t), back, StopOptions{}); err != nil {
		t.Fatalf("Stop with the saved identity = %v; want nil", err)
	}
	waitUntil(t, "the leaf has ended", func() bool { return !fresh.Alive(leaf) })
}
