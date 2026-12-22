//go:build !windows

package configtest

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/config"
)

// looseMaskEnv marks the child process of TestHomeIsPrivateUnderALooseMask.
const looseMaskEnv = "SPORK_TEST_LOOSE_MASK"

// TestHomeIsPrivateUnderALooseMask runs TestLooseMaskChild in a process of its
// own with the mask 0002. The mask belongs to the whole process, so a test
// that sets it here changes the folders of the tests beside it.
func TestHomeIsPrivateUnderALooseMask(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "sh", "-c", `umask 0002 && exec "$0" "$@"`,
		exe, "-test.run=^TestLooseMaskChild$", "-test.v")
	cmd.Env = append(os.Environ(), looseMaskEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the child under the mask 0002: %v\n%s", err, out)
	}
	// A child that skipped or ran nothing also ends with 0.
	if !strings.Contains(string(out), "--- PASS: TestLooseMaskChild") {
		t.Fatalf("the child did not run its test:\n%s", out)
	}
}

// TestLooseMaskChild is the body of the child process. It skips unless the
// parent sets looseMaskEnv.
func TestLooseMaskChild(t *testing.T) {
	if os.Getenv(looseMaskEnv) == "" {
		t.Skip("runs only as the child of TestHomeIsPrivateUnderALooseMask")
	}

	// The control: the mask must give a group-writable folder. Otherwise
	// this test proves nothing.
	loose := t.TempDir()
	info, err := os.Stat(loose)
	if err != nil {
		t.Fatalf("stat the control folder: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o775 {
		t.Fatalf("control mode = %o, want 775: the mask did not apply", got)
	}

	// The product check stays strict: a loose home is refused.
	var p config.Problem
	err = (config.Layout{Home: loose}).Ensure()
	if !errors.As(err, &p) || p.Code != config.CodeHomeOpen {
		t.Fatalf("Ensure on the loose home = %v, want code %s", err, config.CodeHomeOpen)
	}

	// The helper gives a private home, and Ensure accepts it.
	home := Home(t)
	info, err = os.Stat(home)
	if err != nil {
		t.Fatalf("stat the home: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Errorf("Home mode = %o, want 700", got)
	}
	if err := (config.Layout{Home: home}).Ensure(); err != nil {
		t.Errorf("Ensure on a Home folder under the mask 0002: %v", err)
	}
}
