//go:build !windows && !linux

package proc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

// errNoSystem is the error of every process call on a system that the
// package does not support. The log functions work everywhere.
var errNoSystem = fmt.Errorf("proc: no process support on this system: %w", errors.ErrUnsupported)

type noSystem struct{}

func newSystem() system { return noSystem{} }

func (noSystem) self() int { return os.Getpid() }

func (noSystem) processes() ([]procEntry, error) { return nil, errNoSystem }

func (noSystem) created(int) (int64, error) { return 0, errNoSystem }

func (noSystem) ask(context.Context, Identity, []string) error { return errNoSystem }

func (noSystem) kill(Identity) error { return errNoSystem }

func (noSystem) killGroup(Identity) error { return errNoSystem }

func (noSystem) wait(context.Context, Identity) (int, bool, error) { return 0, false, errNoSystem }

func launch(Spec, []*os.File) (*os.Process, bool, error) { return nil, false, errNoSystem }

func launchInGroup(Spec, []*os.File, string) (launched, error) { return launched{}, errNoSystem }

func (noSystem) openGroup(string, Identity, bool) (groupHandle, error) { return nil, errNoSystem }

func (noSystem) holdGroup(string) (io.Closer, error) { return nil, errNoSystem }

// waitExit waits for the end of the process and returns its exit code.
func waitExit(process *os.Process, _ bool) (int, bool, error) {
	state, err := process.Wait()
	if err != nil {
		return 0, false, err
	}
	return exitCodeOf(state), true, nil
}

func stampOf(*os.Process) (int64, error) { return 0, errNoSystem }
