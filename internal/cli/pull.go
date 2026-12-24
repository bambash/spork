package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// hubCallTimeout is the longest wait for a call that makes the daemon ask the
// Hub: a read of a repo and the add of a download. The Hub can take 30 seconds
// or more, so these calls get more time than the other calls of the daemon.
const hubCallTimeout = 45 * time.Second

// The codes of the refusals of spork pull that come from the command itself.
// The refusals of the daemon keep their own codes.
const (
	// codeChoiceNeeded: the repository has more than one choice, and no
	// --choice names one.
	codeChoiceNeeded = "choice_needed"
	// codeChoiceAmbiguous: --choice fits more than one choice of the repository.
	codeChoiceAmbiguous = "choice_ambiguous"
	// codeNoDownloadSource: the catalog names no download for the model.
	codeNoDownloadSource = "no_download_source"
	// codeDownloadFailed: a download failed, and the daemon gave no code.
	codeDownloadFailed = "download_failed"
	// codeDownloadCancelled: the download was canceled during the wait.
	codeDownloadCancelled = "download_cancelled"
	// codeDownloadPaused: the download was paused during the wait.
	codeDownloadPaused = "download_paused"
	// codeDownloadMissing: the daemon stopped listing the download during the
	// wait.
	codeDownloadMissing = "download_missing"
	// codeModelNotListed: the download is done, and the model list does not
	// show its model.
	codeModelNotListed = "model_not_listed"
)

// errPullMissing says that the daemon did not list the download for several
// looks in a row.
var errPullMissing = errors.New("the download is not listed")

// pullTarget is the download that a MODEL names.
type pullTarget struct {
	name string // for people, already safe for a terminal
	// inCatalog says that the target came from the catalog. Its output names
	// the repository on a line of its own.
	inCatalog bool
	repo      string
	commit    string
	choice    string
	size      *int64 // nil when the Hub gave no size
}

// pullOptions are the flags and the argument of spork pull.
type pullOptions struct {
	arg, choice         string
	yes, noWait, asJSON bool
}

// pullModel is the model of a finished download in the JSON of spork pull.
type pullModel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// pullOutput is the JSON of spork pull. Model is null until the model is in
// the list of the daemon.
type pullOutput struct {
	Download downloadEntry `json:"download"`
	Model    *pullModel    `json:"model"`
}

// newPullCmd builds spork pull. A nil deps means the real dependencies.
func newPullCmd(deps *hubDeps) *cobra.Command {
	if deps == nil {
		deps = defaultHubDeps()
	}
	var o pullOptions
	cmd := &cobra.Command{
		Use:   "pull [MODEL]",
		Short: "Download a model into the main models folder",
		Long: "Download a model into the main models folder. MODEL is a name of the catalog,\n" +
			"or a repository of the Hugging Face Hub as owner/name.\n\n" +
			"Without MODEL, in a terminal, the command lists the recommended models and asks\n" +
			"for a number. A repository with several choices asks for one too.\n\n" +
			"The command prints the size of the download and the free space, and asks for a\n" +
			"yes. Without a terminal it needs --yes. The running Spork downloads the files.\n\n" +
			"Ctrl+C ends the wait only, and the download goes on. See it with spork downloads.",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 1 {
				return usageError{errors.New("spork pull takes one MODEL: a name of the catalog, or owner/name")}
			}
			if len(args) == 1 && strings.TrimSpace(args[0]) == "" {
				return usageError{errors.New("spork pull takes one MODEL: a name of the catalog, or owner/name")}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				o.arg = args[0]
			}
			return runPull(commandContext(cmd), deps, o, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().StringVar(&o.choice, "choice", "", "the choice of a repository with more than one: its ID, its label, or its quantization")
	cmd.Flags().BoolVar(&o.yes, "yes", false, "download without a question, for scripts; the size and the free space are still printed")
	cmd.Flags().BoolVar(&o.noWait, "no-wait", false, "start the download and return at once")
	cmd.Flags().BoolVar(&o.asJSON, "json", false, "print the download as JSON")
	cmd.ValidArgsFunction = completePull(deps)
	return cmd
}

// pullRun is one run of spork pull. result gets the words for people. With
// --json the words go to standard error, and standard output gets one JSON
// document. The progress of a wait always goes to stderr.
type pullRun struct {
	deps   *hubDeps
	api    hubAPI
	opts   pullOptions
	result io.Writer
	stdout io.Writer
	stderr io.Writer
	reader *bufio.Reader
	// interactive says that the command may ask for a number: a terminal, and
	// no --yes.
	interactive bool
}

// checkPullArgs refuses a call that cannot work with its input, before any
// request. Without a MODEL, the command can only ask, so it needs a terminal
// and no --yes. A MODEL without a terminal needs --yes.
func checkPullArgs(o pullOptions, terminal bool) error {
	if o.arg != "" {
		if !o.yes && !terminal {
			return confirmNeeded("The input is not a terminal, so spork pull cannot ask. " +
				"Pass --yes to download without a question. Nothing was downloaded.")
		}
		return nil
	}
	switch {
	case o.choice != "":
		return usageError{errors.New("--choice needs a MODEL: a repository as owner/name")}
	case o.yes:
		return usageError{errors.New("--yes needs a MODEL")}
	case !terminal:
		return usageError{errors.New("spork pull needs a MODEL when the input is not a terminal")}
	}
	return nil
}

// runPull downloads a model. It asks before the download unless --yes is
// given. It refuses a call that cannot ask, before any request.
func runPull(ctx context.Context, deps *hubDeps, o pullOptions, in io.Reader, stdout, stderr io.Writer) error {
	terminal := deps.isTerminal(in)
	if err := checkPullArgs(o, terminal); err != nil {
		return err
	}
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.hub(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	r := &pullRun{deps: deps, api: api, opts: o, result: stdout, stdout: stdout, stderr: stderr,
		reader: bufio.NewReader(in), interactive: !o.yes && terminal}
	if o.asJSON {
		r.result = stderr
	}
	err = r.run(ctx)
	if errors.Is(err, errNothingPicked) {
		fmt.Fprintln(r.result, "Nothing was downloaded.")
		return nil
	}
	return err
}

// run finds the target and downloads it. A stop of a numbered list ends the
// command with nothing downloaded, and that is not an error here.
func (r *pullRun) run(ctx context.Context) error {
	target, err := r.findTarget(ctx)
	if err != nil {
		return err
	}
	return r.download(ctx, target)
}

// findTarget returns the download that the person names. Without a MODEL, it
// lists the recommended models and returns the one that is picked. A
// repository with several choices lists them too, in a terminal.
func (r *pullRun) findTarget(ctx context.Context) (pullTarget, error) {
	if r.opts.arg == "" {
		return r.pickRecommended(ctx)
	}
	var pick choicePicker
	if r.interactive {
		pick = r.chooseChoice
	}
	return findPullTarget(ctx, r.api, r.opts.arg, r.opts.choice, pick)
}

// download finds the download of the target. A download that is in progress is
// joined. A download that is done, and whose model is listed, ends the command.
// Any other download is added.
func (r *pullRun) download(ctx context.Context, target pullTarget) error {
	list, err := bounded(ctx, r.api.HubDownloads)
	if err != nil {
		return hubError(err)
	}
	var old *apitypes.HubDownload
	if job, ok := matchingDownload(list, target); ok {
		switch job.State {
		case apitypes.HubDownloadQueued, apitypes.HubDownloadRunning:
			fmt.Fprintf(r.result, "%s is downloading already.\n", downloadName(job))
			if r.opts.noWait {
				return r.end(job, nil, nil)
			}
			return r.wait(ctx, job)
		case apitypes.HubDownloadPaused:
			return serveError{exit: exitRefused, code: apitypes.CodeHubDownloadExists,
				message: fmt.Sprintf("The download of %s is paused. Resume it with spork downloads resume %s.",
					downloadName(job), plain(job.ID))}
		case apitypes.HubDownloadFailed:
			return serveError{exit: exitRefused, code: apitypes.CodeHubDownloadExists,
				message: fmt.Sprintf("The download of %s failed. Go on with spork downloads retry %s.",
					downloadName(job), plain(job.ID))}
		case apitypes.HubDownloadDone:
			models, err := bounded(ctx, r.api.Models)
			if err != nil {
				return hubError(err)
			}
			if m, ok := modelInFolder(models, job.Folder); ok {
				fmt.Fprintf(r.result, "%s is already installed as %s.\n", downloadName(job), plain(m.ID))
				return r.end(job, &pullModel{ID: m.ID, Name: m.Name}, nil)
			}
		case apitypes.HubDownloadCancelled:
			old = &job
		}
	}
	return r.fresh(ctx, target, old)
}

// fresh adds a download of the target, after the plan and the question. old is
// the cancelled download of the same target, whose files may still be there.
func (r *pullRun) fresh(ctx context.Context, t pullTarget, old *apitypes.HubDownload) error {
	storage, err := bounded(ctx, r.api.LibraryStorage)
	if err != nil {
		return hubError(err)
	}
	free, ok := mainFolderFree(storage)
	if !ok {
		return serveError{exit: exitRefused, code: apitypes.CodeHubNoModelsFolder,
			message: "Spork has no main models folder. Set it with spork config set models.dir FOLDER, then run spork restart."}
	}
	r.printPlan(t, free)
	if !r.opts.yes && !askYes(r.reader, r.result, "Download it?") {
		fmt.Fprintln(r.result, "Nothing was downloaded.")
		return nil
	}

	actx, cancel := context.WithTimeout(ctx, hubCallTimeout)
	job, err := r.api.AddHubDownload(actx, apitypes.HubDownloadRequest{Repo: t.repo, Revision: t.commit, Choice: t.choice})
	cancel()
	if err != nil {
		return pullAddError(err, old)
	}
	if r.opts.noWait {
		fmt.Fprintf(r.result, "Spork is downloading %s. See it with spork downloads.\n", downloadName(job))
		return r.end(job, nil, nil)
	}
	return r.wait(ctx, job)
}

// printPlan prints the size of the download and the free space, before the
// question.
func (r *pullRun) printPlan(t pullTarget, free *int64) {
	fmt.Fprintf(r.result, "Model:       %s\n", t.name)
	if t.inCatalog {
		fmt.Fprintf(r.result, "Repository:  %s\n", plain(t.repo))
	}
	fmt.Fprintf(r.result, "Download:    %s\n", sizeOrUnknown(t.size))
	fmt.Fprintf(r.result, "Free space:  %s\n", sizeOrUnknown(free))
}

// end prints the JSON of the download, when the command has one, and returns
// err. A refusal before the download prints nothing, so it does not call end.
func (r *pullRun) end(job apitypes.HubDownload, model *pullModel, err error) error {
	if r.opts.asJSON {
		if werr := writeJSON(r.stdout, pullOutput{Download: downloadEntryOf(job), Model: model}); werr != nil {
			return werr
		}
	}
	return err
}

// pullNoAnswer is the refusal of a call that ran out of its time. Its words
// are those of every command of Spork (lateError on no_answer.go).
func pullNoAnswer() error {
	return lateError(hubCallTimeout)
}

// pullAddError is the error of the add of a download. old is the cancelled
// download of the same target, when there is one.
func pullAddError(err error, old *apitypes.HubDownload) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, client.ErrNoAnswer) {
		return lateAction("The download may have started. See spork downloads.")
	}
	var ce *client.Error
	if errors.As(err, &ce) && ce.Code == apitypes.CodeHubFolderRefused {
		// The message of the daemon names the full folder, which no output
		// holds (D1604). The words here say what to look at instead.
		if old != nil && old.State == apitypes.HubDownloadCancelled {
			id := plain(old.ID)
			return serveError{exit: exitRefused, code: ce.Code,
				message: fmt.Sprintf("The files of an earlier download of %s are still there. "+
					"Go on with spork downloads retry %s, or remove them with spork downloads cancel %s --remove-files.",
					downloadName(*old), id, id)}
		}
		return serveError{exit: exitRefused, code: ce.Code,
			message: "Spork could not make a new folder for this download in the main models folder. " +
				"A folder of an earlier download may be there already. See spork models list and spork downloads --all."}
	}
	return hubError(err)
}

// wait follows the download until it ends, and then reports the end. A Ctrl+C
// ends the wait and leaves the download as it is.
func (r *pullRun) wait(ctx context.Context, job apitypes.HubDownload) error {
	prog := &progressWriter{w: r.stderr, terminal: r.deps.isTerminal(r.stderr)}
	last := job
	missing := 0
	var endErr error
	// from is the percent of the first line of a log, or -1 before that line.
	from := -1
	p := jobPoll[apitypes.HubDownload]{
		interrupts: r.deps.interrupts,
		every:      r.deps.poll,
		read: func(c context.Context) (apitypes.HubDownload, error) {
			list, err := r.api.HubDownloads(c)
			if err != nil {
				return apitypes.HubDownload{}, err
			}
			got, found := downloadByID(list, job.ID)
			if !found {
				missing++
				if missing >= instanceMissingLimit {
					return apitypes.HubDownload{}, errPullMissing
				}
				return last, nil
			}
			missing = 0
			return got, nil
		},
		show: func(got apitypes.HubDownload) bool {
			last = got
			if ended, err := pullEnd(got); ended {
				endErr = err
				return true
			}
			if !prog.terminal && got.State == apitypes.HubDownloadRunning {
				// The first line of a log says how far the download is. The later lines
				// come in steps of ten, and none goes below the first line.
				pct := percentOf(got)
				if from < 0 {
					from = pct
				} else {
					pct = max(pct/10*10, from)
				}
				prog.show(pullLogLine(got, pct))
				return false
			}
			prog.show(pullLine(got, prog.terminal))
			return false
		},
	}
	got, err := pollJob(ctx, p, job)
	prog.clear()
	switch {
	case errors.Is(err, errWaitInterrupted):
		return r.end(got, nil, interruptedPull(got))
	case errors.Is(err, errPullMissing):
		return r.end(got, nil, pullMissing(got))
	case errors.Is(err, client.ErrNotRunning):
		return r.end(got, nil, serveError{exit: exitNotRunning, code: codeNotRunning,
			message: fmt.Sprintf("Spork stopped while %s was downloading. The download goes on when Spork starts again.",
				downloadName(got))})
	case err != nil:
		return r.end(got, nil, hubError(err))
	case endErr != nil:
		return r.end(got, nil, endErr)
	}
	return r.finishDone(ctx, got)
}

// finishDone reports a finished download: the model that it made, once the
// model list shows it.
func (r *pullRun) finishDone(ctx context.Context, job apitypes.HubDownload) error {
	model, found, err := r.findModel(ctx, job)
	if err != nil {
		return r.end(job, nil, err)
	}
	if !found {
		return r.end(job, nil, serveError{exit: exitFailed, code: codeModelNotListed,
			message: fmt.Sprintf("%s is downloaded, and the model list does not show it. The Models page says why.",
				downloadName(job))})
	}
	if model.Kind == apitypes.ModelKindDraft || model.Kind == apitypes.ModelKindOther {
		fmt.Fprintf(r.result, "Downloaded %s.\n", downloadName(job))
	} else {
		fmt.Fprintf(r.result, "Downloaded %s. Load it with spork load %s.\n", downloadName(job), plain(model.ID))
	}
	return r.end(job, &pullModel{ID: model.ID, Name: model.Name}, nil)
}

// findModel reads the models until the model of the download is listed, or
// the limit of looks is spent. Another program can hold a new file open for a
// moment, so the look is not made once (D1575-2).
func (r *pullRun) findModel(ctx context.Context, job apitypes.HubDownload) (apitypes.Model, bool, error) {
	for look := 1; ; look++ {
		models, err := bounded(ctx, r.api.Models)
		switch {
		case err == nil:
			if m, ok := modelInFolder(models, job.Folder); ok {
				return m, true, nil
			}
			if look >= instanceMissingLimit {
				return apitypes.Model{}, false, nil
			}
		case noAnswer(err):
			// A busy daemon counts as one of the looks. Only the last look's
			// silence is an error.
			if look >= instanceMissingLimit {
				return apitypes.Model{}, false, pullNoAnswer()
			}
		default:
			return apitypes.Model{}, false, hubError(err)
		}
		timer := time.NewTimer(r.deps.poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return apitypes.Model{}, false, ctx.Err()
		case <-timer.C:
		}
	}
}

// choicePicker asks the person for one of the choices of a repository. It is
// nil when the command cannot ask.
type choicePicker func(apitypes.HubRepo) (apitypes.HubChoice, error)

// findPullTarget returns the download that the argument names. A name with a
// slash is a repository of the Hub. Any other name is a name of the catalog.
func findPullTarget(ctx context.Context, api hubAPI, arg, choice string, pick choicePicker) (pullTarget, error) {
	if strings.Contains(arg, "/") {
		return repoTarget(ctx, api, arg, choice, pick)
	}
	if choice != "" {
		return pullTarget{}, usageError{errors.New("--choice needs a repository as owner/name")}
	}
	return catalogTarget(ctx, api, arg)
}

// repoTarget reads the repository and picks its choice. Without --choice and
// with a picker, the picker asks; otherwise several choices are a refusal.
func repoTarget(ctx context.Context, api hubAPI, repoID, choice string, pick choicePicker) (pullTarget, error) {
	cctx, cancel := context.WithTimeout(ctx, hubCallTimeout)
	defer cancel()
	repo, err := api.HubRepo(cctx, repoID, "")
	if err != nil {
		if noAnswer(err) {
			return pullTarget{}, pullNoAnswer()
		}
		return pullTarget{}, hubError(err)
	}
	if len(repo.Choices) == 0 {
		return pullTarget{}, serveError{exit: exitNotFound, code: apitypes.CodeHubChoiceNotFound,
			message: fmt.Sprintf("The repository %s holds no model that Spork can download.", plain(repo.ID))}
	}
	c, err := pickChoice(repo, choice, pick)
	if err != nil {
		return pullTarget{}, err
	}
	commit := repo.Commit
	if commit == "" {
		commit = repo.Revision
	}
	return pullTarget{
		name: plain(repo.ID) + ", " + choiceLabel(c),
		repo: repo.ID, commit: commit, choice: c.ID, size: c.SizeBytes,
	}, nil
}

// pickChoice returns the choice that --choice names, or the only choice of the
// repository. Without --choice and with several choices, pick asks for one when
// it is set. Otherwise the choices are a refusal. The first step with exactly
// one match wins: the ID, then the label, then the quantization, without regard
// to case for the last two.
func pickChoice(repo apitypes.HubRepo, choice string, pick choicePicker) (apitypes.HubChoice, error) {
	if choice == "" {
		if len(repo.Choices) == 1 {
			return repo.Choices[0], nil
		}
		if pick != nil {
			return pick(repo)
		}
		return apitypes.HubChoice{}, choiceNeeded(repo)
	}
	steps := []func(apitypes.HubChoice) bool{
		func(c apitypes.HubChoice) bool { return c.ID == choice },
		func(c apitypes.HubChoice) bool { return strings.EqualFold(c.Label, choice) },
		func(c apitypes.HubChoice) bool { return strings.EqualFold(c.Quant, choice) },
	}
	for _, step := range steps {
		var hits []apitypes.HubChoice
		for _, c := range repo.Choices {
			if step(c) {
				hits = append(hits, c)
			}
		}
		switch len(hits) {
		case 0:
			continue
		case 1:
			return hits[0], nil
		default:
			return apitypes.HubChoice{}, serveError{exit: exitNotFound, code: codeChoiceAmbiguous,
				message: fmt.Sprintf("%q fits %d choices of %s. Pass the ID of one.", choice, len(hits), plain(repo.ID)),
				detail:  choiceLines(hits)}
		}
	}
	return apitypes.HubChoice{}, serveError{exit: exitNotFound, code: apitypes.CodeHubChoiceNotFound,
		message: fmt.Sprintf("The repository %s has no choice %q. Pass an ID, a label or a quantization of it.",
			plain(repo.ID), choice)}
}

// choiceNeeded is the refusal of a repository with several choices and no
// --choice. It lists every choice, so that no ID is hidden.
func choiceNeeded(repo apitypes.HubRepo) error {
	return serveError{exit: exitNotFound, code: codeChoiceNeeded,
		message: fmt.Sprintf("The repository %s has %d choices. Pass one with --choice.", plain(repo.ID), len(repo.Choices)),
		detail:  choiceLines(repo.Choices)}
}

// choiceLines lists choices, one on each line, with the ID and the size of each.
// The sizes start in one column.
func choiceLines(choices []apitypes.HubChoice) string {
	var b strings.Builder
	tw := newTable(&b)
	for _, c := range choices {
		fmt.Fprintf(tw, "  %s\t%s\n", plain(c.ID), sizeOrUnknown(c.SizeBytes))
	}
	_ = tw.Flush()
	return "\n" + strings.TrimSuffix(b.String(), "\n")
}

// choiceLabel is the label of a choice for people. A checkpoint has no label.
func choiceLabel(c apitypes.HubChoice) string {
	if c.Label == "" {
		return "checkpoint"
	}
	return plain(c.Label)
}

// catalogTarget finds the variant that a name of the catalog means. The first
// step with a match wins: the ID of a variant, the ID of a family, then the
// name of a family without regard to case. A family means its first variant
// with a download source. There is no match by prefix.
func catalogTarget(ctx context.Context, api hubAPI, name string) (pullTarget, error) {
	catalog, err := bounded(ctx, api.Catalog)
	if err != nil {
		return pullTarget{}, hubError(err)
	}
	for _, fam := range catalog.Families {
		for _, v := range fam.Variants {
			if v.ID == name {
				return variantTarget(fam, v, name)
			}
		}
	}
	for _, fam := range catalog.Families {
		if fam.ID == name {
			return familyTarget(fam, name)
		}
	}
	for _, fam := range catalog.Families {
		if strings.EqualFold(fam.Name, name) {
			return familyTarget(fam, name)
		}
	}
	return pullTarget{}, serveError{exit: exitNotFound, code: apitypes.CodeModelNotFound,
		message: fmt.Sprintf("The catalog has no model %q. Pass a name of the catalog, or a repository as owner/name.", name),
		detail:  downloadableIDs(catalog)}
}

// variantTarget is the target of a variant that the name names. A variant
// without a download source gives the refusal of no source.
func variantTarget(fam apitypes.CatalogFamily, v apitypes.CatalogVariant, name string) (pullTarget, error) {
	if v.Download == nil {
		return pullTarget{}, noDownloadSource(name)
	}
	return catalogPullTarget(fam, v), nil
}

// familyTarget is the target of a family: its first variant with a download
// source, as Setup picks it.
func familyTarget(fam apitypes.CatalogFamily, name string) (pullTarget, error) {
	for _, v := range fam.Variants {
		if v.Download != nil {
			return catalogPullTarget(fam, v), nil
		}
	}
	return pullTarget{}, noDownloadSource(name)
}

// catalogPullTarget is the target of a variant with a download source.
func catalogPullTarget(fam apitypes.CatalogFamily, v apitypes.CatalogVariant) pullTarget {
	d := v.Download
	size := d.SizeBytes
	return pullTarget{
		name:      strings.TrimSpace(plain(fam.Name) + " " + plain(v.Quant)),
		inCatalog: true,
		repo:      d.Repo,
		commit:    d.Revision,
		choice:    d.Choice,
		size:      &size,
	}
}

// noDownloadSource is the refusal of a catalog name that has no download.
func noDownloadSource(name string) error {
	return serveError{exit: exitNotFound, code: codeNoDownloadSource,
		message: fmt.Sprintf("The catalog names no download for %s. Pass a repository as owner/name.", plain(name))}
}

// downloadableIDs lists the variant IDs of the catalog that have a download
// source, up to listLimit of them, for the refusal of an unknown name.
func downloadableIDs(catalog apitypes.Catalog) string {
	var b strings.Builder
	n := 0
	for _, fam := range catalog.Families {
		for _, v := range fam.Variants {
			if v.Download == nil {
				continue
			}
			n++
			if n <= listLimit {
				fmt.Fprintf(&b, "\n  %s", plain(v.ID))
			}
		}
	}
	if n > listLimit {
		fmt.Fprintf(&b, "\n  and %d more", n-listLimit)
	}
	return b.String()
}

// matchingDownload returns the download of the list that has the repo, the
// commit and the choice of the target. A download that is not over is
// preferred. Otherwise the last matching download is returned.
func matchingDownload(list []apitypes.HubDownload, t pullTarget) (apitypes.HubDownload, bool) {
	var found apitypes.HubDownload
	ok := false
	for _, job := range list {
		if !strings.EqualFold(job.Repo, t.repo) || job.Commit != t.commit || job.Choice != t.choice {
			continue
		}
		if !downloadOver(job.State) {
			return job, true
		}
		found, ok = job, true
	}
	return found, ok
}

// mainFolderFree returns the free space of the main models folder. The
// pointer is nil when the system does not say. ok is false when the storage
// view has no main folder.
func mainFolderFree(s apitypes.LibraryStorage) (free *int64, ok bool) {
	for _, f := range s.Folders {
		if f.Managed {
			return f.FreeBytes, true
		}
	}
	return nil, false
}

// modelInFolder returns the first model whose path is inside the folder of a
// download.
func modelInFolder(models []apitypes.Model, folder string) (apitypes.Model, bool) {
	if folder == "" {
		return apitypes.Model{}, false
	}
	for _, m := range models {
		if insideFolder(folder, m.Path) {
			return m, true
		}
	}
	return apitypes.Model{}, false
}

// insideFolder reports whether path is the folder or lies below it. A path
// with no name is never inside. filepath.Rel ignores the case of the names on
// Windows, and a folder whose name starts the same way is not inside.
func insideFolder(folder, path string) bool {
	if path == "" {
		return false
	}
	rel, err := filepath.Rel(folder, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// downloadByID returns the download of the list with the ID.
func downloadByID(list []apitypes.HubDownload, id string) (apitypes.HubDownload, bool) {
	for _, job := range list {
		if job.ID == id {
			return job, true
		}
	}
	return apitypes.HubDownload{}, false
}

// pullEnd reports whether a look at a download ends the wait, and the error
// that the end gives. Done ends the wait without an error.
func pullEnd(job apitypes.HubDownload) (bool, error) {
	switch job.State {
	case apitypes.HubDownloadDone:
		return true, nil
	case apitypes.HubDownloadFailed:
		code := codeDownloadFailed
		if job.Failure != nil && job.Failure.Code != "" {
			code = plain(job.Failure.Code)
		}
		var lines []string
		if job.Failure != nil {
			if msg := plain(withoutFolder(job.Failure.Message, job.Folder)); msg != "" {
				lines = append(lines, msg)
			}
		}
		lines = append(lines, "Go on with spork downloads retry "+plain(job.ID)+".")
		return true, serveError{exit: exitFailed, code: code,
			message: fmt.Sprintf("%s did not download.", downloadName(job)),
			detail:  "\n" + strings.Join(lines, "\n")}
	case apitypes.HubDownloadCancelled:
		return true, serveError{exit: exitFailed, code: codeDownloadCancelled,
			message: fmt.Sprintf("The download of %s was canceled.", downloadName(job))}
	case apitypes.HubDownloadPaused:
		return true, serveError{exit: exitFailed, code: codeDownloadPaused,
			message: fmt.Sprintf("The download of %s is paused. Resume it with spork downloads resume %s.",
				downloadName(job), plain(job.ID))}
	}
	return false, nil
}

// interruptedPull is the end of a wait that a Ctrl+C ended. The download goes on.
func interruptedPull(job apitypes.HubDownload) error {
	return serveError{exit: exitInterrupted, code: codeInterrupted,
		message: fmt.Sprintf("Stopped waiting. Spork goes on downloading %s. See it with spork downloads, or stop it with spork downloads cancel %s.",
			downloadName(job), plain(job.ID))}
}

// pullMissing is the end of a wait in which the daemon stopped listing the download.
func pullMissing(job apitypes.HubDownload) error {
	return serveError{exit: exitFailed, code: codeDownloadMissing,
		message: fmt.Sprintf("Spork no longer lists the download of %s. See spork models list.", downloadName(job))}
}

// pullLine is the line of progress of a download that is not over. A terminal
// gets the sizes and the speed in one line that changes in place. Elsewhere
// the percent comes in steps of ten, so that a log gets few lines.
func pullLine(job apitypes.HubDownload, terminal bool) string {
	name := downloadName(job)
	if job.State == apitypes.HubDownloadQueued {
		return "Waiting for another download to end."
	}
	pct := percentOf(job)
	if !terminal {
		return pullLogLine(job, pct/10*10)
	}
	line := fmt.Sprintf("Downloading %s: %d%%", name, pct)
	if job.TotalBytes > 0 {
		line += fmt.Sprintf(", %s of %s", bytesText(job.DoneBytes), bytesText(job.TotalBytes))
	}
	if job.BytesPerSecond > 0 {
		line += ", " + bytesText(int64(job.BytesPerSecond)) + "/s"
	}
	return line
}

// pullLogLine is the line of progress for a log. The caller gives the percent.
func pullLogLine(job apitypes.HubDownload, pct int) string {
	name := downloadName(job)
	if job.TotalBytes <= 0 {
		return fmt.Sprintf("Downloading %s: %d%%", name, pct)
	}
	return fmt.Sprintf("Downloading %s: %d%% of %s", name, pct, bytesText(job.TotalBytes))
}

// sizeOrUnknown is a size for people, or "not known" when there is none.
func sizeOrUnknown(n *int64) string {
	if n == nil {
		return "not known"
	}
	return bytesText(*n)
}

// completePull returns the ValidArgsFunction of spork pull. The first argument
// completes the variants of the catalog that have a download source.
func completePull(deps *hubDeps) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		const directive = cobra.ShellCompDirectiveNoFileComp
		if len(args) > 0 {
			return nil, directive
		}
		return catalogEntries(commandContext(cmd), deps), directive
	}
}

// catalogEntries returns the completion entries of the catalog variants that
// have a download source. It asks the daemon for the catalog only, never for
// a repository, because a repository is a request to the Hub. It returns none
// when anything fails.
func catalogEntries(ctx context.Context, deps *hubDeps) []string {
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
	catalog, err := api.Catalog(cctx)
	if err != nil {
		return nil
	}
	entries := []string{}
	for _, fam := range catalog.Families {
		for _, v := range fam.Variants {
			if v.Download == nil {
				continue
			}
			name := strings.TrimSpace(fam.Name + " " + v.Quant)
			if e, ok := completionEntry(modelRef{ID: v.ID, Name: name}); ok {
				entries = append(entries, e)
			}
		}
	}
	return entries
}
