package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// reportAPI is what the report command asks of the daemon. *client.Client
// has these methods.
type reportAPI interface {
	Do(ctx context.Context, method, path string, in, out any) error
	Close()
}

// reportDeps are the parts of the report command that tests replace.
type reportDeps struct {
	layout func() (config.Layout, error)
	api    func(config.Layout) (reportAPI, error)
}

// reportTimeout is the time limit of the report command. The daemon may
// probe an engine folder and run Doctor, which takes some seconds.
const reportTimeout = 60 * time.Second

// reportFormURL is the address of the device report form. The command prints
// it on standard error, so that the report on standard output stays clean.
const reportFormURL = "https://github.com/bambash/spork/issues/new?template=device.yml"

// defaultReportDeps returns the real dependencies.
func defaultReportDeps() *reportDeps {
	return &reportDeps{
		layout: func() (config.Layout, error) {
			layout, _, err := loadConfig()
			return layout, err
		},
		api: func(layout config.Layout) (reportAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
	}
}

// newReportCmd builds spork report.
func newReportCmd(deps *reportDeps) *cobra.Command {
	if deps == nil {
		deps = defaultReportDeps()
	}
	var runs []string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Print a device report of this machine and its benchmark results",
		Long: "Print a device report in Markdown: the device, the GPU, the memory, the driver,\n" +
			"the system, Spork, the engines, the benchmark results, and the Doctor findings.\n" +
			"Spork must be running. Spork sends the report nowhere: read it, then paste it\n" +
			"into the Device report form on GitHub.\n\n" +
			"Without --run, the report holds the newest finished benchmark." + exitCodesHelp,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			return runReport(ctx, deps, runs, asJSON, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().StringArrayVar(&runs, "run", nil, "put the saved benchmark with this ID in the report; repeat for more, up to 10")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

// runReport asks the daemon for the report and prints it. Without runs, the
// report holds the newest finished benchmark, if there is one.
func runReport(ctx context.Context, deps *reportDeps, runs []string, asJSON bool, out, errOut io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, reportTimeout)
	defer cancel()

	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return reportCallError(err)
	}
	defer api.Close()

	if runs == nil {
		runs = []string{}
	}
	if len(runs) == 0 {
		var list apitypes.BenchListResponse
		if err := api.Do(ctx, http.MethodGet, "/api/v1/bench", nil, &list); err != nil {
			return reportCallError(err)
		}
		for _, r := range list.Results {
			if r.State == apitypes.BenchDone {
				runs = []string{r.ID}
				break
			}
		}
	}

	var report apitypes.BenchReport
	req := apitypes.BenchReportRequest{Runs: runs}
	if err := api.Do(ctx, http.MethodPost, "/api/v1/bench/report", req, &report); err != nil {
		return reportCallError(err)
	}
	if asJSON {
		return writeJSON(out, report)
	}
	if _, err := io.WriteString(out, report.Markdown); err != nil {
		return err
	}
	_, err = fmt.Fprintf(errOut, "Read the report before you post it. Spork sent nothing.\nPaste it into the form at %s\n", reportFormURL)
	return err
}

// reportCallError turns an error of the report calls into the error of the
// command, with its exit code.
func reportCallError(err error) error {
	switch {
	case errors.Is(err, client.ErrNotRunning):
		return exitWithError{exitNotRunning, errors.New("the Spork daemon is not running. Start it with 'spork start', then run 'spork report' again")}
	case errors.Is(err, client.ErrNoAnswer):
		return noAnswerError(err)
	case errors.Is(err, context.DeadlineExceeded):
		return exitWithError{exitNoAnswer, fmt.Errorf("the Spork daemon did not answer within %d seconds, the time limit of this command. Try again", int(reportTimeout/time.Second))}
	}
	return daemonRefusal(err)
}
