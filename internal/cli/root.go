// Package cli is the spork command line. Each command is built by its own
// constructor and registered in NewRoot.
package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/version"
)

// Exit codes of the spork command.
const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 2
)

// usageError marks an error that came from how the command was called, so
// Main can return ExitUsage for it.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// Main runs the command line and returns the process exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	root := NewRoot(stdout, stderr)
	root.SetArgs(args)
	return exitCodeOf(root.Execute(), stderr)
}

// exitCodeOf prints the error of a command and returns the exit code for
// it. A command that ends the process with a code of its own returns an
// error with an ExitCode method. Such an error with an empty message prints
// nothing, because the command has already said what happened.
func exitCodeOf(err error, stderr io.Writer) int {
	if err == nil {
		return ExitOK
	}
	var coded interface{ ExitCode() int }
	if errors.As(err, &coded) {
		if err.Error() != "" {
			fmt.Fprintln(stderr, "spork:", err)
		}
		return coded.ExitCode()
	}
	fmt.Fprintln(stderr, "spork:", err)
	var usage usageError
	if errors.As(err, &usage) {
		fmt.Fprintln(stderr, "Run 'spork --help' for the list of commands.")
		return ExitUsage
	}
	return ExitError
}

// NewRoot builds the command tree. Register each new command here, one line
// per command, in the order the help should show them.
func NewRoot(stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:   "spork",
		Short: "The local inference workshoppe for RTX Spark",
		Long: "Spork checks the machine, manages inference engines and models,\n" +
			"and serves them to your agents and chat clients.",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return usageError{err}
	})
	root.CompletionOptions.HiddenDefaultCmd = true

	root.AddCommand(newServeCmd(nil))
	root.AddCommand(newStartCmd(nil))
	root.AddCommand(newStopCmd(nil))
	root.AddCommand(newRestartCmd(nil))
	root.AddCommand(newStatusCmd(nil))
	root.AddCommand(newOpenCmd(nil))
	root.AddCommand(newConfigCmd())
	root.AddCommand(newDoctorCmd(nil))
	root.AddCommand(newKeysCmd())
	root.AddCommand(newPasswordCmd(nil))
	root.AddCommand(newReportCmd(nil))
	root.AddCommand(newModelsCmd(nil))
	root.AddCommand(newLaunchCmd(nil))
	root.AddCommand(newVersionCmd())
	root.AddCommand(newProcSignalCmd())
	root.AddCommand(newFakeEngineCmd())
	return root
}

func newVersionCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print the version of this build",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			info := version.Get()
			if asJSON {
				return writeJSON(cmd.OutOrStdout(), info)
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), info.String())
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}
