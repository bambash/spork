package cli

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/engine/fake"
)

// exitError is the error of a command that ends the process with a code of
// its own. Its message is empty, because the command has already said what
// happened. Main returns the code and prints nothing for it.
type exitError int

func (e exitError) Error() string { return "" }

// ExitCode returns the code that the process ends with.
func (e exitError) ExitCode() int { return int(e) }

// newFakeEngineCmd returns the hidden command that runs the fake engine.
// The adapter of the fake engine plans a start of the Spork program with
// this command, so a test and a demo run a real engine process with no
// model. The command is hidden because it is of no use by hand.
//
// The engine listens on 127.0.0.1 or on ::1 only. It reads its key from a
// file, so the key is never on the command line. Its exit code tells the
// fleet why it ended: see the exit codes of the fake package.
func newFakeEngineCmd() *cobra.Command {
	var cfg fake.ProcessConfig
	cmd := &cobra.Command{
		Use:    fake.Command,
		Short:  "Run the pretend engine of the tests and the demos",
		Hidden: true,
		// The adapter reads the exit code of a usage error as a refused
		// setting, so a word that is not an option must end with that code.
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageError{fmt.Errorf("%s takes options only", fake.Command)}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if code := fake.Run(ctx, cfg, cmd.ErrOrStderr()); code != fake.ExitOK {
				return exitError(code)
			}
			return nil
		},
	}
	// The flags are the ones of the fake package, so the options that the
	// adapter names are the options that this command takes.
	flags := flag.NewFlagSet(fake.Command, flag.ContinueOnError)
	cfg.Bind(flags)
	cmd.Flags().AddGoFlagSet(flags)
	return cmd
}
