package proc

import (
	"fmt"
	"os"
	"os/signal"

	"github.com/bambash/spork/internal/winsys"
)

// SendBreak asks the process pid to stop: it sends a break event to the
// console process group that pid leads. Start makes every process it starts
// the leader of such a group. SendBreak is the body of the hidden command
// "spork proc-signal", which Stop runs as its helper.
//
// Windows delivers a break event only to processes on the console of the
// sender. So SendBreak leaves the console of the calling process and attaches
// to the console of pid. Call it only in a helper process that has no other
// work and then ends.
//
// SendBreak cannot check that pid leads a process group. For a process that
// leads no group and whose parent is on the same console, Windows reports no
// error and sends the event to every process on that console. Stop runs its
// helper for a root from Start only.
//
// SendBreak does not check which process has the ID. Stop holds the process
// open while its helper runs, so the ID cannot pass to another process.
func SendBreak(pid int) error {
	if !validPID(pid) {
		return fmt.Errorf("send break event: %d is not a process ID", pid)
	}
	// Windows can deliver the event to this process too. A program that
	// listens for the event survives it; without a listener the Go runtime
	// ends the program.
	signal.Notify(make(chan os.Signal, 1), os.Interrupt)

	// A process has one console at most. A helper that was started detached
	// has none, and then this call fails. Both cases are fine.
	_ = winsys.FreeConsole()
	if err := winsys.AttachConsole(uint32(pid)); err != nil {
		return fmt.Errorf("send break event: %w", err)
	}
	if err := winsys.SendConsoleBreak(uint32(pid)); err != nil {
		return fmt.Errorf("send break event: %w", err)
	}
	return nil
}
