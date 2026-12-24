package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// hubAPI is what the download commands ask of the daemon. *client.Client has
// these methods.
type hubAPI interface {
	Models(ctx context.Context) ([]apitypes.Model, error)
	Catalog(ctx context.Context) (apitypes.Catalog, error)
	CatalogFit(ctx context.Context) (apitypes.FitListResponse, error)
	LibraryStorage(ctx context.Context) (apitypes.LibraryStorage, error)
	HubRepo(ctx context.Context, repo, revision string) (apitypes.HubRepo, error)
	HubDownloads(ctx context.Context) ([]apitypes.HubDownload, error)
	AddHubDownload(ctx context.Context, req apitypes.HubDownloadRequest) (apitypes.HubDownload, error)
	PauseHubDownload(ctx context.Context, id string) (apitypes.HubDownload, error)
	ResumeHubDownload(ctx context.Context, id string) (apitypes.HubDownload, error)
	RetryHubDownload(ctx context.Context, id string) (apitypes.HubDownload, error)
	CancelHubDownload(ctx context.Context, id string, removeFiles bool) (apitypes.HubDownload, error)
	Close()
}

// hubDeps are the parts of the download commands that tests replace.
type hubDeps struct {
	*serveDeps
	hub func(config.Layout) (hubAPI, error)
}

// defaultHubDeps returns the real dependencies of the download commands.
func defaultHubDeps() *hubDeps {
	return &hubDeps{
		serveDeps: defaultServeDeps(),
		hub: func(layout config.Layout) (hubAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
	}
}

// downloadEntry is one download in the JSON. The names and the values are
// those of the API. It leaves out the folder and the files (D1604).
type downloadEntry struct {
	ID             string                       `json:"id"`
	Repo           string                       `json:"repo"`
	Revision       string                       `json:"revision"`
	Commit         string                       `json:"commit"`
	Choice         string                       `json:"choice"`
	Kind           apitypes.HubChoiceKind       `json:"kind"`
	Label          string                       `json:"label"`
	State          apitypes.HubDownloadState    `json:"state"`
	TotalBytes     int64                        `json:"total_bytes"`
	DoneBytes      int64                        `json:"done_bytes"`
	BytesPerSecond float64                      `json:"bytes_per_second"`
	Failure        *apitypes.HubDownloadFailure `json:"failure"`
	CreatedAt      time.Time                    `json:"created_at"`
	EndedAt        *time.Time                   `json:"ended_at"`
}

// downloadEntryOf is the JSON entry of a download. A failure message that
// names the folder of the download gets no folder in it.
func downloadEntryOf(job apitypes.HubDownload) downloadEntry {
	e := downloadEntry{
		ID: job.ID, Repo: job.Repo, Revision: job.Revision, Commit: job.Commit,
		Choice: job.Choice, Kind: job.Kind, Label: job.Label, State: job.State,
		TotalBytes: job.TotalBytes, DoneBytes: job.DoneBytes,
		BytesPerSecond: job.BytesPerSecond, CreatedAt: job.CreatedAt, EndedAt: job.EndedAt,
	}
	if job.Failure != nil {
		e.Failure = &apitypes.HubDownloadFailure{
			Code:    job.Failure.Code,
			Message: withoutFolder(job.Failure.Message, job.Folder),
		}
	}
	return e
}

// withoutFolder takes the folder of a download out of a text from the daemon,
// so that no output holds a full path (D1604).
func withoutFolder(text, folder string) string {
	if folder == "" {
		return text
	}
	return strings.ReplaceAll(text, folder, "the download folder")
}

// downloadName is the name of a download for people: its repo and the label
// of its choice. A checkpoint has no label, so it reads as checkpoint.
func downloadName(job apitypes.HubDownload) string {
	label := job.Label
	if label == "" {
		label = "checkpoint"
	}
	return plain(job.Repo) + ", " + plain(label)
}

// percentOf is the share of a download that is on the disk, in whole percent,
// rounded down. A download that is done is 100. Before it is done, the value
// stops at 99, so that a running download never reads as finished.
func percentOf(job apitypes.HubDownload) int {
	if job.State == apitypes.HubDownloadDone {
		return 100
	}
	if job.TotalBytes <= 0 {
		return 0
	}
	p := job.DoneBytes * 100 / job.TotalBytes
	return int(min(max(p, 0), 99))
}

// downloadOver reports whether a download has finished for good: done, or
// cancelled. A failed download is not over, because a retry goes on from it.
func downloadOver(state apitypes.HubDownloadState) bool {
	return state == apitypes.HubDownloadDone || state == apitypes.HubDownloadCancelled
}

// downloadStateText is the state of a download for people. A failed download
// shows the code of its failure in brackets.
func downloadStateText(job apitypes.HubDownload) string {
	if job.State == apitypes.HubDownloadFailed && job.Failure != nil && job.Failure.Code != "" {
		return "failed (" + plain(job.Failure.Code) + ")"
	}
	return plain(string(job.State))
}

// sizeText is the total size of a download, or - when the Hub gave none.
func sizeText(job apitypes.HubDownload) string {
	if job.TotalBytes <= 0 {
		return "-"
	}
	return bytesText(job.TotalBytes)
}

// speedText is the speed of a running download, or - when it has none.
func speedText(job apitypes.HubDownload) string {
	if job.State != apitypes.HubDownloadRunning || job.BytesPerSecond <= 0 {
		return "-"
	}
	return bytesText(int64(job.BytesPerSecond)) + "/s"
}

// failureLine is the line under the table of a failed download. It names the
// next step.
func failureLine(job apitypes.HubDownload) string {
	id := plain(job.ID)
	var b strings.Builder
	b.WriteString(id + ": ")
	if msg := plain(withoutFolder(job.Failure.Message, job.Folder)); msg != "" {
		b.WriteString(msg + " ")
	}
	b.WriteString("Go on with spork downloads retry " + id + ".")
	return b.String()
}

// hubError turns an error of a download call into the error of the command.
// The codes that name a missing repo, choice or download exit with 5, the
// code of a name that fits nothing. Every other error goes through apiError.
func hubError(err error) error {
	var ce *client.Error
	if errors.As(err, &ce) {
		switch ce.Code {
		case apitypes.CodeHubNotFound, apitypes.CodeHubChoiceNotFound, apitypes.CodeHubDownloadNotFound:
			return serveError{exit: exitNotFound, code: ce.Code, message: plain(ce.Message)}
		case apitypes.CodeHubFolderRefused:
			// The message of the daemon names the full folder, which no output
			// holds (D1604). The words here say what to look at instead.
			return serveError{exit: exitRefused, code: ce.Code,
				message: "Spork could not make a new folder for this download in the main models folder. " +
					"See spork models list and spork downloads --all."}
		}
	}
	return apiError(err)
}

// newDownloadsCmd builds spork downloads and its actions. A nil deps means the
// real dependencies, and tests pass their own.
func newDownloadsCmd(deps *hubDeps) *cobra.Command {
	if deps == nil {
		deps = defaultHubDeps()
	}
	var all, asJSON bool
	cmd := &cobra.Command{
		Use:   "downloads",
		Short: "List the downloads of models, and pause, resume, retry or cancel one",
		Long: "List the downloads that run, wait, are paused, or failed. --all adds the\n" +
			"finished and the cancelled ones. The pause, resume, retry, and cancel\n" +
			"subcommands act on one download, by its ID.",
		Args: usageArgs(0, 0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDownloads(commandContext(cmd), deps, all, asJSON, cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "also list the finished and the cancelled downloads")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the downloads as JSON")
	for _, v := range downloadVerbs() {
		cmd.AddCommand(newDownloadVerbCmd(deps, v))
	}
	return cmd
}

// runDownloads prints the downloads that are not over, or all of them with
// all. The failed ones get one line each under the table.
func runDownloads(ctx context.Context, deps *hubDeps, all, asJSON bool, stdout io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.hub(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	list, err := bounded(ctx, api.HubDownloads)
	if err != nil {
		return hubError(err)
	}
	var rows []apitypes.HubDownload
	for _, job := range list {
		if all || !downloadOver(job.State) {
			rows = append(rows, job)
		}
	}
	if asJSON {
		entries := make([]downloadEntry, 0, len(rows))
		for _, job := range rows {
			entries = append(entries, downloadEntryOf(job))
		}
		return writeJSON(stdout, map[string][]downloadEntry{"downloads": entries})
	}
	if len(rows) == 0 {
		msg := "No download runs or waits."
		if all {
			msg = "Spork has no downloads."
		}
		_, err := fmt.Fprintln(stdout, msg)
		return err
	}
	tw := newTable(stdout)
	fmt.Fprintln(tw, "ID\tMODEL\tSTATE\tDONE\tSIZE\tSPEED")
	for _, job := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d%%\t%s\t%s\n",
			plain(job.ID), downloadName(job), downloadStateText(job), percentOf(job), sizeText(job), speedText(job))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, job := range rows {
		if job.State == apitypes.HubDownloadFailed && job.Failure != nil {
			if _, err := fmt.Fprintln(stdout, failureLine(job)); err != nil {
				return err
			}
		}
	}
	return nil
}

// downloadVerb is one action on one download: its subcommand, the states that
// its completion offers, what it calls, and the sentence that it prints.
type downloadVerb struct {
	use, short string
	states     []apitypes.HubDownloadState
	removeFlag bool
	run        func(ctx context.Context, api hubAPI, id string, removeFiles bool) (apitypes.HubDownload, error)
	say        func(job apitypes.HubDownload, id string, removeFiles bool) string
}

// downloadVerbs are the four actions on a download, in the order of the help.
func downloadVerbs() []downloadVerb {
	return []downloadVerb{
		{
			use: "pause ID", short: "Pause a download",
			states: []apitypes.HubDownloadState{apitypes.HubDownloadQueued, apitypes.HubDownloadRunning},
			run: func(ctx context.Context, api hubAPI, id string, _ bool) (apitypes.HubDownload, error) {
				return api.PauseHubDownload(ctx, id)
			},
			say: func(job apitypes.HubDownload, id string, _ bool) string {
				return fmt.Sprintf("Paused %s. Resume it with spork downloads resume %s.", downloadName(job), plain(id))
			},
		},
		{
			use: "resume ID", short: "Resume a paused download",
			states: []apitypes.HubDownloadState{apitypes.HubDownloadPaused},
			run: func(ctx context.Context, api hubAPI, id string, _ bool) (apitypes.HubDownload, error) {
				return api.ResumeHubDownload(ctx, id)
			},
			say: func(job apitypes.HubDownload, _ string, _ bool) string {
				return fmt.Sprintf("Resumed %s. See it with spork downloads.", downloadName(job))
			},
		},
		{
			use: "retry ID", short: "Start a failed or cancelled download again",
			states: []apitypes.HubDownloadState{apitypes.HubDownloadFailed, apitypes.HubDownloadCancelled},
			run: func(ctx context.Context, api hubAPI, id string, _ bool) (apitypes.HubDownload, error) {
				return api.RetryHubDownload(ctx, id)
			},
			say: func(job apitypes.HubDownload, _ string, _ bool) string {
				return fmt.Sprintf("Started %s again. See it with spork downloads.", downloadName(job))
			},
		},
		{
			use: "cancel ID", short: "Cancel a download",
			states:     []apitypes.HubDownloadState{apitypes.HubDownloadQueued, apitypes.HubDownloadRunning, apitypes.HubDownloadPaused, apitypes.HubDownloadFailed, apitypes.HubDownloadCancelled},
			removeFlag: true,
			run: func(ctx context.Context, api hubAPI, id string, removeFiles bool) (apitypes.HubDownload, error) {
				return api.CancelHubDownload(ctx, id, removeFiles)
			},
			say: func(job apitypes.HubDownload, id string, removeFiles bool) string {
				if removeFiles {
					return fmt.Sprintf("Canceled %s and removed its files.", downloadName(job))
				}
				return fmt.Sprintf("Canceled %s. The files that arrived stay. Go on with spork downloads retry %s, or remove them with spork downloads cancel %s --remove-files.",
					downloadName(job), plain(id), plain(id))
			},
		},
	}
}

// newDownloadVerbCmd builds one action subcommand. It takes exactly one ID.
func newDownloadVerbCmd(deps *hubDeps, v downloadVerb) *cobra.Command {
	var removeFiles bool
	cmd := &cobra.Command{
		Use:               v.use,
		Short:             v.short,
		Args:              oneDownloadID,
		ValidArgsFunction: completeDownloads(deps, v.states...),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDownloadVerb(commandContext(cmd), deps, v, args[0], removeFiles, cmd.OutOrStdout())
		},
	}
	if v.removeFlag {
		cmd.Flags().BoolVar(&removeFiles, "remove-files", false, "also remove the files that arrived")
	}
	return cmd
}

// runDownloadVerb makes one action on a download and prints its sentence.
func runDownloadVerb(ctx context.Context, deps *hubDeps, v downloadVerb, id string, removeFiles bool, stdout io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.hub(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	job, err := bounded(ctx, func(c context.Context) (apitypes.HubDownload, error) {
		return v.run(c, api, id, removeFiles)
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return lateAction("The change may still happen. See spork downloads --all.")
		}
		return hubError(err)
	}
	_, err = fmt.Fprintln(stdout, v.say(job, id, removeFiles))
	return err
}

// oneDownloadID checks that an action gets exactly one ID. usageArgs speaks of
// a MODEL, so the download commands have their own check.
func oneDownloadID(cmd *cobra.Command, args []string) error {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return usageError{fmt.Errorf("%s takes one ID. See spork downloads", cmd.CommandPath())}
	}
	return nil
}

// completeDownloads returns the ValidArgsFunction of an action. It offers the
// IDs of the downloads in the given states, for the first argument only.
func completeDownloads(deps *hubDeps, states ...apitypes.HubDownloadState) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		const directive = cobra.ShellCompDirectiveNoFileComp
		if len(args) > 0 {
			return nil, directive
		}
		return downloadEntries(commandContext(cmd), deps, states), directive
	}
}

// downloadEntries returns the completion entries of the downloads in the given
// states. It returns none when anything fails, as completeEntries does: a
// completion never starts the daemon and prints nothing.
func downloadEntries(ctx context.Context, deps *hubDeps, states []apitypes.HubDownloadState) []string {
	layout, err := deps.layout()
	if err != nil {
		return nil
	}
	api, err := deps.hub(layout)
	if err != nil {
		return nil
	}
	defer api.Close()

	limit := deps.completeWait
	if limit <= 0 {
		limit = completeLimit
	}
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	list, err := api.HubDownloads(cctx)
	if err != nil {
		return nil
	}
	entries := []string{}
	for _, job := range list {
		if !slices.Contains(states, job.State) {
			continue
		}
		// The name of a completion is the repo after its slash, and the label.
		repo := job.Repo
		if i := strings.LastIndex(repo, "/"); i >= 0 {
			repo = repo[i+1:]
		}
		if e, ok := completionEntry(modelRef{ID: job.ID, Name: strings.TrimSpace(repo + " " + job.Label)}); ok {
			entries = append(entries, e)
		}
	}
	return entries
}
