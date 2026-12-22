package fleet

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"testing"

	"github.com/bambash/spork/internal/engine/fake"
	"github.com/bambash/spork/internal/proc"
)

// TestMain makes the test program stand in for the Spork program in the
// tests that start a real process. The fleet starts the Spork program in
// three ways, and the test program answers to each:
//
//   - with the hidden command of the fake engine as its first argument, it
//     runs the fake engine and no test;
//   - with the hidden command of the stop helper, it asks a process to stop
//     and runs no test;
//   - with the command replaceCommand, it replaces itself with the program
//     that follows, as a launcher that uses exec does, and runs no test.
//
// No test starts any other program.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case fake.Command:
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			code := fake.Main(ctx, os.Args[2:], os.Stderr)
			stop()
			os.Exit(code)
		case stopHelperCommand:
			os.Exit(stopHelper(os.Args[2:]))
		case replaceCommand:
			os.Exit(replaceProgram(os.Args[2:]))
		}
	}
	os.Exit(m.Run())
}

// replaceCommand is the hidden command that makes the test program replace
// itself with another program. A real launcher does so on Linux, with exec.
const replaceCommand = "replace-program"

// replaceProgram replaces this process with the program args[0], as a launcher
// that uses exec does. It returns only when that fails.
func replaceProgram(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "the replacement needs a program")
		return 2
	}
	err := syscall.Exec(args[0], args, os.Environ())
	fmt.Fprintln(os.Stderr, err)
	return 1
}

// stopHelper is the body of the stop helper: the call that the hidden
// command "spork proc-signal" makes.
func stopHelper(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "the stop helper takes one process ID")
		return 2
	}
	pid, err := strconv.Atoi(args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "not a process ID:", args[0])
		return 2
	}
	if err := proc.SendBreak(pid); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
