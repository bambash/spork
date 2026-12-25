package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
)

// usageKeyText is a key for people: its name and its ID, or a dash for a
// request without a key. A daemon of an earlier version gives no ID, and the
// name then stands alone.
func usageKeyText(name, id string) string {
	switch {
	case name == "" && id == "":
		return "-"
	case id == "":
		return plain(name)
	}
	return plain(name) + " (" + plain(id) + ")"
}

// newUsageRequestsCmd returns spork usage requests. A nil deps means the real
// dependencies.
func newUsageRequestsCmd(deps *usageDeps) *cobra.Command {
	if deps == nil {
		deps = defaultUsageDeps()
	}
	var count int
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "requests",
		Short: "Show the last requests, newest first",
		Long: "Show the last requests that reached a model, newest first. Spork must be running.\n" +
			"Spork keeps the last requests in memory only, so the list starts empty after a start.",
		Args:              usageArgs(0, 0),
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if count < 1 {
				return usageError{fmt.Errorf("usage requests: -n must be a whole number of 1 or more")}
			}
			return runUsageRequests(commandContext(cmd), deps, count, asJSON, cmd.OutOrStdout())
		},
	}
	cmd.Flags().IntVarP(&count, "count", "n", 20, "print at most this many requests")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the requests as JSON")
	return cmd
}

// usageRequestsDoc is the JSON of spork usage requests.
type usageRequestsDoc struct {
	Requests []apitypes.UsageRequest `json:"requests"`
	Capacity int                     `json:"capacity"`
}

// runUsageRequests prints the newest requests of the log. The record of each
// request holds the name and the ID of its key.
func runUsageRequests(ctx context.Context, deps *usageDeps, count int, asJSON bool, stdout io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	answer, err := bounded(ctx, api.UsageRequests)
	if err != nil {
		return apiError(err)
	}
	picked := answer.Requests
	if len(picked) > count {
		picked = picked[:count]
	}
	if asJSON {
		for i := range picked {
			picked[i].At = picked[i].At.UTC()
		}
		return writeJSON(stdout, usageRequestsDoc{Requests: picked, Capacity: answer.Capacity})
	}
	if len(picked) == 0 {
		_, err := fmt.Fprintln(stdout, "The request log is empty.")
		return err
	}
	tw := newTable(stdout)
	fmt.Fprintln(tw, "TIME\tKEY\tMODEL\tPROMPT TOKENS\tOUTPUT TOKENS\tDURATION\tRESULT")
	for _, e := range picked {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			e.At.Local().Format(time.DateTime),
			usageKeyText(e.KeyName, e.KeyID),
			plain(e.Model),
			usageCountText(e.PromptTokens),
			usageCountText(e.OutputTokens),
			strconv.FormatFloat(e.TotalSeconds, 'f', 1, 64)+" s",
			usageResultText(e))
	}
	return tw.Flush()
}

// usageCountText writes a count of tokens for people, or a dash when the
// reply had no usage object.
func usageCountText(n *int64) string {
	if n == nil {
		return "-"
	}
	return tokensText(*n)
}

// usageResultText writes the status of a request, then its code when it has one.
func usageResultText(e apitypes.UsageRequest) string {
	text := strconv.Itoa(e.Status)
	if e.Code != "" {
		text += " " + plain(e.Code)
	}
	return text
}
