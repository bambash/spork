package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/password"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/winsys"
)

// passwordRig runs spork password with fakes for the terminal, the hidden
// input and the home folder.
type passwordRig struct {
	layout   config.Layout
	terminal bool
	answers  []string
	asked    int
	hideErr  error
}

func newPasswordRig(t *testing.T) *passwordRig {
	return &passwordRig{layout: config.Layout{Home: filepath.Join(t.TempDir(), "home")}, terminal: true}
}

func (r *passwordRig) deps() *passwordDeps {
	return &passwordDeps{
		layout:     func() (config.Layout, error) { return r.layout, nil },
		isTerminal: func(io.Reader) bool { return r.terminal },
		readHidden: func(io.Reader) (string, error) {
			if r.hideErr != nil {
				return "", r.hideErr
			}
			r.asked++
			return r.answers[r.asked-1], nil
		},
		random:     bytes.NewReader(bytes.Repeat([]byte{9}, 64)),
		iterations: 1000,
	}
}

// run runs spork password with the arguments and the standard input. It
// returns the standard output, the standard error and the error.
func (r *passwordRig) run(stdin string, args ...string) (string, string, error) {
	cmd := newPasswordCmd(r.deps())
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs(args)
	cmd.SetIn(strings.NewReader(stdin))
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	err := cmd.Execute()
	return out.String(), errOut.String(), err
}

// wantNoPasswordFile checks that the command wrote no password file.
func (r *passwordRig) wantNoPasswordFile(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(r.layout.WorkbenchPasswordFile()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the password file exists or cannot be checked: %v", err)
	}
}

// wantPasswordVerifies checks that the file holds a hash of pw.
func (r *passwordRig) wantPasswordVerifies(t *testing.T, pw string) {
	t.Helper()
	record, err := password.Read(r.layout.WorkbenchPasswordFile())
	if err != nil {
		t.Fatalf("read the password file: %v", err)
	}
	if !record.Verify(pw) {
		t.Error("the saved password does not verify")
	}
}

func TestPasswordSetAsksTwiceAndWritesAHash(t *testing.T) {
	const pw = "an invented test password"
	r := newPasswordRig(t)
	r.answers = []string{pw, pw}
	out, errOut, err := r.run("", "set")
	if err != nil {
		t.Fatalf("set = %v", err)
	}
	if r.asked != 2 {
		t.Errorf("asked %d times, want 2", r.asked)
	}
	if !strings.Contains(errOut, "Workbench password: ") || !strings.Contains(errOut, "Type it again: ") {
		t.Errorf("the prompts are %q", errOut)
	}
	if strings.Contains(out, pw) || strings.Contains(errOut, pw) {
		t.Error("the output holds the password")
	}
	if !strings.Contains(out, "is set") {
		t.Errorf("stdout = %q, want it to say the password is set", out)
	}
	r.wantPasswordVerifies(t, pw)
}

func TestPasswordSetRefusesTwoDifferentAnswers(t *testing.T) {
	const pw = "an invented test password"
	r := newPasswordRig(t)
	r.answers = []string{pw, pw + "x"}
	_, _, err := r.run("", "set")
	if err == nil || !strings.Contains(err.Error(), "[password_mismatch]") {
		t.Fatalf("set = %v, want [password_mismatch]", err)
	}
	r.wantNoPasswordFile(t)
}

func TestPasswordSetNeedsATerminalOrStdin(t *testing.T) {
	r := newPasswordRig(t)
	r.terminal = false
	_, _, err := r.run("", "set")
	if err == nil || !strings.Contains(err.Error(), "[terminal_needed]") {
		t.Fatalf("set = %v, want [terminal_needed]", err)
	}
	if r.asked != 0 {
		t.Errorf("asked %d times, want none", r.asked)
	}
	r.wantNoPasswordFile(t)
}

func TestPasswordSetSaysWhenItCannotHideTheInput(t *testing.T) {
	r := newPasswordRig(t)
	r.hideErr = winsys.ErrUnsupported
	_, _, err := r.run("", "set")
	if err == nil || !strings.Contains(err.Error(), "[terminal_needed]") {
		t.Fatalf("set = %v, want [terminal_needed]", err)
	}
}

func TestPasswordSetReadsOneLineWithStdin(t *testing.T) {
	const pw = "  spaced invented password  "
	r := newPasswordRig(t)
	r.terminal = false
	if _, _, err := r.run(pw+"\r\nnext\n", "set", "--stdin"); err != nil {
		t.Fatalf("set --stdin = %v", err)
	}
	r.wantPasswordVerifies(t, pw)
}

func TestPasswordSetRefusesABadPassword(t *testing.T) {
	r := newPasswordRig(t)
	r.terminal = false
	_, _, err := r.run("shortpw1\n", "set", "--stdin")
	if err == nil || !strings.Contains(err.Error(), "[password_invalid]") {
		t.Fatalf("set = %v, want [password_invalid]", err)
	}
	if strings.Contains(err.Error(), "shortpw1") {
		t.Errorf("the error holds the password: %v", err)
	}
	r.wantNoPasswordFile(t)

	long := strings.Repeat("a", 300) + "\n"
	_, _, err = r.run(long, "set", "--stdin")
	if err == nil || !strings.Contains(err.Error(), "[password_invalid]") {
		t.Fatalf("set of a long line = %v, want [password_invalid]", err)
	}
	r.wantNoPasswordFile(t)
}

func TestPasswordSetIsNotAFlag(t *testing.T) {
	r := newPasswordRig(t)
	r.terminal = false
	if _, _, err := r.run("", "set", "--password", "an invented test password"); err == nil {
		t.Fatal("set --password was accepted, want an unknown flag")
	}
	r.wantNoPasswordFile(t)
}

func TestOnceErrorRunsTheRestoreOnce(t *testing.T) {
	calls := 0
	restore := onceError(func() error {
		calls++
		return errors.New("restore the echo")
	})
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := restore(); err == nil || err.Error() != "restore the echo" {
				t.Errorf("restore = %v, want the error of the first call", err)
			}
		}()
	}
	wg.Wait()
	if calls != 1 {
		t.Errorf("the restore ran %d times, want once", calls)
	}
}

func TestPasswordClearRemovesTheFile(t *testing.T) {
	r := newPasswordRig(t)
	r.terminal = false
	if _, _, err := r.run("an invented test password\n", "set", "--stdin"); err != nil {
		t.Fatalf("set = %v", err)
	}
	out, _, err := r.run("", "clear")
	if err != nil {
		t.Fatalf("clear = %v", err)
	}
	if !strings.Contains(out, "cleared") {
		t.Errorf("stdout = %q, want it to say the password is cleared", out)
	}
	r.wantNoPasswordFile(t)
	if _, _, err := r.run("", "clear"); err != nil {
		t.Errorf("second clear = %v, want nil", err)
	}
}
