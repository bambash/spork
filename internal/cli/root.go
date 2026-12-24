// Package cli is the spork command line. Each command is built by its own
// constructor and registered in NewRoot.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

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
		Short: "Run Basalt on RTX Spark and RTX Blackwell",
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

	root.AddCommand(newServeCmd(nil))
	root.AddCommand(newStartCmd(nil))
	root.AddCommand(newStopCmd(nil))
	root.AddCommand(newRestartCmd(nil))
	root.AddCommand(newStatusCmd(nil))
	root.AddCommand(newNotificationsCmd(nil))
	root.AddCommand(newOpenCmd(nil))
	root.AddCommand(newConfigCmd())
	root.AddCommand(newDoctorCmd(nil))
	root.AddCommand(newKeysCmd())
	root.AddCommand(newPasswordCmd(nil))
	root.AddCommand(newCertCmd(nil))
	root.AddCommand(newBenchCmd(nil))
	root.AddCommand(newReportCmd(nil))
	root.AddCommand(newModelsCmd(nil))
	root.AddCommand(newRecipesCmd(nil))
	root.AddCommand(newPullCmd(nil), newDownloadsCmd(nil))
	root.AddCommand(newEnginesCmd(nil))
	root.AddCommand(newLaunchCmd(nil))
	root.AddCommand(newFitCmd(nil))
	root.AddCommand(newLoadCmd(nil))
	root.AddCommand(newUnloadCmd(nil))
	root.AddCommand(newPsCmd(nil))
	root.AddCommand(newTopCmd(nil))
	root.AddCommand(newLogsCmd(nil))
	root.AddCommand(newRunCmd(nil))
	root.AddCommand(newUsageCmd(nil))
	root.AddCommand(newVersionCmd(nil))
	root.AddCommand(newProcSignalCmd())
	root.AddCommand(newFakeEngineCmd())
	return root
}

func newVersionCmd(deps *daemonDeps) *cobra.Command {
	if deps == nil {
		deps = defaultDaemonDeps()
	}
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print the version of this build",
		Long: "Print the version of this build. When the daemon runs and knows of a newer\n" +
			"release of Spork, a second line on standard error names it.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			info := version.Get()
			if asJSON {
				return writeJSON(cmd.OutOrStdout(), info)
			}
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), info.String()); err != nil {
				return err
			}
			writeSporkUpdate(cmd.Context(), cmd.ErrOrStderr(), deps)
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

// versionProbeTime is the most time that "spork version" waits for the daemon.
// The version of the build prints first, so a busy daemon costs only the wait.
const versionProbeTime = 2 * time.Second

// writeSporkUpdate prints the newer release of Spork that the running daemon
// knows of. It prints nothing when no daemon runs, when the daemon does not
// answer within versionProbeTime, or when it knows of no newer release. It
// asks only the local daemon.
func writeSporkUpdate(ctx context.Context, w io.Writer, deps *daemonDeps) {
	layout, err := resolveLayout()
	if err != nil {
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, versionProbeTime)
	defer cancel()
	p, err := deps.probe(probeCtx, layout)
	if err != nil {
		return
	}
	if p.client != nil {
		p.client.Close()
	}
	if p.state == stateRunning && p.meta.SporkUpdate != nil {
		fmt.Fprintf(w, "Spork %s is available: %s\n", p.meta.SporkUpdate.Version, p.meta.SporkUpdate.URL)
	}
}
