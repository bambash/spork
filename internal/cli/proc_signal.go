package cli

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/proc"
)

// newProcSignalCmd builds the helper command that asks a process to stop.
// The daemon runs it on Windows, where a break event reaches only the
// processes on the console of its sender: the helper leaves its console,
// attaches to the console of the process, and sends the event. The command
// is hidden because it is of no use to a person.
//
// The process must be one that Spork started, because only such a process
// leads a process group. For a process inside the tree of another process,
// Windows sends the event to every process on that console.
func newProcSignalCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "proc-signal <pid>",
		Short:  "Ask a process that Spork started to stop",
		Hidden: true,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.ExactArgs(1)(cmd, args); err != nil {
				return usageError{err}
			}
			return nil
		},
		RunE: func(_ *cobra.Command, args []string) error {
			pid, err := strconv.Atoi(args[0])
			if err != nil {
				return usageError{fmt.Errorf("%q is not a process ID", args[0])}
			}
			return proc.SendBreak(pid)
		},
	}
}
