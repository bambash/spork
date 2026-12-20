package enginemgr

import (
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/bambash/spork/internal/proc"
)

func TestProcRunnerGivesTheExitCodeAndTheTail(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test runs /bin/sh")
	}
	r := NewProcRunner(proc.New(nil))
	res, err := r.Run(t.Context(), Command{
		Program: "/bin/sh", Args: []string{"-c", "echo one; echo two; exit 3"},
		Dir: t.TempDir(), Env: []string{"PATH=/usr/bin:/bin"}, Timeout: 10 * time.Second,
		LogFile: filepath.Join(t.TempDir(), "logs", "run.log"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 3 || !slices.Equal(res.Tail, []string{"one", "two"}) {
		t.Errorf("result = %+v, want the code 3 and the two lines", res)
	}
}

func TestProcRunnerEndsAProgramAfterItsTimeLimit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test runs /bin/sh")
	}
	r := NewProcRunner(proc.New(nil))
	began := time.Now()
	_, err := r.Run(t.Context(), Command{
		Program: "/bin/sh", Args: []string{"-c", "sleep 30"},
		Dir: t.TempDir(), Env: []string{"PATH=/usr/bin:/bin"}, Timeout: 300 * time.Millisecond,
		LogFile: filepath.Join(t.TempDir(), "run.log"),
	})
	if !errors.Is(err, ErrRunTimeout) {
		t.Fatalf("err = %v, want ErrRunTimeout", err)
	}
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("the run took %s", took)
	}
}
