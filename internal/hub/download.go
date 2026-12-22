package hub

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/store"
	"github.com/bambash/spork/internal/units"
	"github.com/bambash/spork/internal/winsys"
)

// The limits and the timing of the download manager.
const (
	// maxActiveDownloads is the most downloads that wait, run, are paused or
	// failed.
	maxActiveDownloads = 20
	// maxEndedDownloads is the most finished and cancelled downloads that the
	// list keeps. The oldest leaves first.
	maxEndedDownloads = 20
	// maxChoiceIDBytes is the longest choice ID that Add reads: a kind and a
	// file path.
	maxChoiceIDBytes = 16 + maxFilePathBytes
	// publishEvery is the shortest time between two progress events.
	publishEvery = 500 * time.Millisecond
	// unreadRetry is the time between two tries to read a download list that
	// cannot be read. A request that comes in between tries it as well.
	unreadRetry = 2 * time.Second
	// saveRetry is the time between two tries to save the list after a save
	// failed. The list in memory stays right while the file cannot be written.
	saveRetry = 2 * time.Second
	// defaultDownloadMargin is the free space that must stay on the volume
	// of the models folder when the caller names no other margin.
	defaultDownloadMargin = 2 << 30
	// emptySHA256 is the SHA-256 of an empty file.
	emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

// downloadIDPattern is the form of a download ID.
var downloadIDPattern = regexp.MustCompile(`^d-[0-9a-f]{8}$`)

// The messages of the download manager. They never hold the token.
const (
	msgNoModelsFolder   = "Spork has no models folder to download into. Choose the models folder on the Models page, then try again."
	msgNoRoot           = "Spork finds no models folder at %s. Choose a folder that exists on the Models page, then try again."
	msgFolderExists     = "The folder %s exists already. Spork downloads only into a new folder that it makes. Retry the download that made the folder, or move the folder away."
	msgChoiceNotFound   = "This repo has no such choice at this revision. Open the repo again and pick a choice from its list."
	msgChoiceIncomplete = "This choice misses a part, or the Hub states no size for one of its files, so Spork could not check the download."
	msgDownloadExists   = "This choice of this repo is in the download list already. Resume or retry it there."
	msgQueueFull        = "The download list is full. Cancel a download that has not finished, then try again."
	msgDownloadNotFound = "Spork has no download with this ID."
	msgDownloadState    = "Spork cannot %s a download that is %s."
	msgNoSpace          = "The models folder has %s free. This download needs %s, and %s must stay free. Make room, then try again."
	msgNoSpaceRun       = "The models folder ran out of free space during the download. The files that arrived stay. Make room, then retry."
	msgHashMismatch     = "A file did not have the size or the SHA-256 that the Hub states, so Spork deleted it. The other files stay. Retry downloads the deleted files again."
	msgFolderRun        = "Spork writes only into the folder that it made for this download directly inside the models folder. That folder changed, or it is no longer inside the models folder, so Spork wrote nothing."
	msgDownloadFailed   = "The download from the Hugging Face Hub stopped. The files that arrived stay, and Retry goes on from there."
	msgNotRemoved       = "Spork did not remove the folder of this download, because it is not the folder that Spork made for it."
	msgResumeUnknown    = "Spork cannot read its record of the part that arrived, so it stopped. The files stay. Another program may hold the record. Wait a minute, then select Retry."
	msgNoCommit         = "The Hugging Face Hub gave no commit for this revision, so Spork cannot tell which files to download. Try another revision, or try again later."
)

// DownloadOptions holds what NewDownloads takes from its caller.
type DownloadOptions struct {
	// Client is the Hub client. It is required. Add reads the repo through
	// it, and each file downloads through its fetch client with the token
	// that its token function gives at that moment.
	Client *Client
	// StateFile is the path of the download list, such as
	// state/downloads.json. It is required.
	StateFile string
	// ModelsDir returns the managed models folder as the settings hold it
	// now: a full path, or "" when the user has chosen none. It is required.
	// A download writes only into a folder that it makes directly inside it.
	ModelsDir func() string
	// Events gets the events of the downloads. Nil drops them.
	Events events.Publisher
	// FreeSpace returns the free bytes of the volume of a folder. Nil asks
	// the system. When it fails, the check is skipped.
	FreeSpace func(dir string) (uint64, error)
	// SpaceMargin is the free space that must stay after a download. Zero
	// means 2 GB as Windows counts (2^31 bytes).
	SpaceMargin uint64
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Logger gets the log records. Nil drops them.
	Logger *slog.Logger
	// ReadFile reads the download list. Nil means the system. A test gives a
	// function that fails.
	ReadFile func(path string) ([]byte, error)
}

// Downloads is the download manager of the Hub: a list of downloads that
// a state file keeps, and one download that runs at a time. A download
// gets the files of one choice of one repo at one commit into a new folder
// directly inside the managed models folder, and checks each file against
// the size and the SHA-256 that the Hub states.
//
// It sends a request only for a download: Add reads the repo, and Run gets
// the files. Run takes the waiting downloads in the order they were added.
// At the start that includes a download that was running when the daemon
// stopped. A paused download waits for Resume.
type Downloads struct {
	client    *Client
	file      *store.File
	modelsDir func() string
	events    events.Publisher
	freeSpace func(dir string) (uint64, error)
	margin    uint64
	now       func() time.Time
	log       *slog.Logger
	// after returns the channel that Run waits on while the list cannot be
	// read. Tests replace it.
	after func(time.Duration) <-chan time.Time
	// joinedHook is called inside the read that joins the list, once the jobs
	// are set and before the read ends. Tests only; nil in production.
	joinedHook func()

	// wake tells Run that a download may wait. It holds one signal at most.
	wake chan struct{}
	// ready is set once the list is settled: read, moved aside, or missing.
	// The list is then never read again.
	ready atomic.Bool
	// saveMu serializes the writes of the list. It is taken before mu, and
	// never while mu is held.
	saveMu sync.Mutex

	// mu guards the fields below.
	mu   sync.Mutex
	jobs []*apitypes.HubDownload
	// unsaved says that the last save of the list failed. While no download
	// runs, Run tries the save again every saveRetry until one succeeds.
	unsaved bool
	// runID is the ID of the download that runs, stopRun ends its run, and
	// runDone is closed when Run has finished with it. They are empty while
	// no download runs.
	runID   string
	stopRun context.CancelFunc
	runDone chan struct{}
	// speedAt and speedBytes are the time and the bytes of the last speed
	// sample of the download that runs.
	speedAt    time.Time
	speedBytes int64
	// published is the time of the last progress event.
	published time.Time
	// removing holds the IDs of the downloads whose folder Cancel removes.
	// Retry and Resume refuse them, and next skips them, until the removal
	// has ended. The set is not saved.
	removing map[string]bool
	// beforeRemove is a test hook: Cancel calls it after it set removing and
	// before it removes the folder. Nil in production.
	beforeRemove func()
}

// downloadState is the content of the state file.
type downloadState struct {
	Jobs []apitypes.HubDownload `json:"jobs"`
}

// NewDownloads returns the download manager and reads the download list. A
// download that was running when the daemon stopped waits again, so Run
// goes on with it. It sends no request.
func NewDownloads(opts DownloadOptions) (*Downloads, error) {
	if opts.Client == nil || opts.StateFile == "" || opts.ModelsDir == nil {
		return nil, errors.New("hub: DownloadOptions needs Client, StateFile and ModelsDir")
	}
	d := &Downloads{
		client:    opts.Client,
		modelsDir: opts.ModelsDir,
		events:    opts.Events,
		freeSpace: opts.FreeSpace,
		margin:    opts.SpaceMargin,
		now:       opts.Now,
		log:       opts.Logger,
		after:     time.After,
		wake:      make(chan struct{}, 1),
		removing:  map[string]bool{},
	}
	if d.freeSpace == nil {
		d.freeSpace = systemFreeSpace
	}
	if d.margin == 0 {
		d.margin = defaultDownloadMargin
	}
	if d.now == nil {
		d.now = time.Now
	}
	if d.log == nil {
		d.log = slog.New(slog.DiscardHandler)
	}
	// The list is read here once and waits for a held file. A list that still
	// cannot be read is tried again by Run and by the requests.
	d.file = store.NewFile(opts.StateFile, store.FileOptions{Now: d.now, ReadFile: opts.ReadFile})
	d.settled(d.file.Read(d.adopt))
	return d, nil
}

// systemFreeSpace returns the free bytes of the volume that holds dir.
func systemFreeSpace(dir string) (uint64, error) {
	space, err := winsys.DiskFreeSpace(dir)
	return space.FreeBytes, err
}

// adopt sets the list from the content of the state file. It runs inside the
// read of the file, so the file cannot change under it. A file that does not
// decode returns its error, and the file is moved aside. A download that is
// not valid is left out: the file is data on the disk.
func (d *Downloads) adopt(data []byte) error {
	var state downloadState
	if err := json.Unmarshal(data, &state); err != nil {
		return err
	}
	jobs := make([]*apitypes.HubDownload, 0, len(state.Jobs))
	for _, job := range state.Jobs {
		if !validJob(job) {
			d.log.Warn("hub: a download in the list is not valid, so it is left out", "id", job.ID)
			continue
		}
		job.BytesPerSecond = 0
		if job.State == apitypes.HubDownloadRunning {
			// The daemon stopped while the download ran. It goes on from the
			// bytes on the disk.
			job.State = apitypes.HubDownloadQueued
		}
		for i := range job.Files {
			if job.Files[i].State == apitypes.HubDownloadFileRunning {
				job.Files[i].State = apitypes.HubDownloadFileWaiting
			}
		}
		jobs = append(jobs, &job)
	}
	d.mu.Lock()
	d.jobs = jobs
	d.mu.Unlock()
	if d.joinedHook != nil {
		d.joinedHook()
	}
	return nil
}

// settled records the first read of the state file, at the start. A file
// that cannot be read keeps the downloads waiting, and known tries again.
// Any other outcome settles the list.
func (d *Downloads) settled(err error) {
	var unread *store.NotReadError
	if errors.As(err, &unread) {
		d.log.Warn("hub: the download list cannot be read, so the downloads wait; Spork tries again",
			"file", unread.File, "error", unread.Err)
		return
	}
	d.ready.Store(true)
	d.logDamaged(err)
}

// logDamaged logs a state file that was moved aside. The file name goes to
// the log, and the content does not.
func (d *Downloads) logDamaged(err error) {
	var damaged *store.DamagedError
	if errors.As(err, &damaged) {
		d.log.Warn("hub: the download list does not parse, so it was moved aside and the list starts empty",
			"file", damaged.File, "moved_to", damaged.MovedTo)
	}
}

// joined runs when a try of the read has settled the list after the start.
// It publishes one event, so that an open page reads the list again, and it
// wakes Run. The event is that of the first download that has not failed: a
// failed download would raise its notice a second time.
func (d *Downloads) joined(err error) {
	if err == nil {
		d.log.Info("hub: the download list can be read now")
	}
	d.logDamaged(err)
	d.mu.Lock()
	for _, job := range d.jobs {
		if job.State != apitypes.HubDownloadFailed {
			d.publishLocked(apitypes.TopicHubDownload, job)
			break
		}
	}
	d.mu.Unlock()
	d.signal()
}

// known returns nil when the download list is settled. Otherwise it tries to
// read the file once, and returns the *store.NotReadError of that try. It
// holds no lock: the read takes the lock of the file, and then mu.
func (d *Downloads) known() error {
	if d.ready.Load() {
		return nil
	}
	settled, err := d.file.Retry(d.adopt)
	var unread *store.NotReadError
	if errors.As(err, &unread) {
		return unread
	}
	d.ready.Store(true)
	if settled {
		d.joined(err)
	}
	return nil
}

// validJob reports whether a download of the state file has the form that
// Add gives a download.
func validJob(j apitypes.HubDownload) bool {
	if !downloadIDPattern.MatchString(j.ID) || !ValidRepoID(j.Repo) || !ValidRevision(j.Revision) ||
		!ValidRevision(j.Commit) || len(j.Files) == 0 {
		return false
	}
	// The folder is a full clean path with one plain name at its end.
	if !filepath.IsAbs(j.Folder) || filepath.Clean(j.Folder) != j.Folder {
		return false
	}
	if base := filepath.Base(j.Folder); base == "." || base == ".." || base == string(filepath.Separator) {
		return false
	}
	switch j.State {
	case apitypes.HubDownloadQueued, apitypes.HubDownloadRunning, apitypes.HubDownloadPaused,
		apitypes.HubDownloadDone, apitypes.HubDownloadFailed, apitypes.HubDownloadCancelled:
	default:
		return false
	}
	for _, f := range j.Files {
		if !ValidFilePath(f.Path) || f.SizeBytes < 0 || (f.SHA256 != "" && !sha256Pattern.MatchString(f.SHA256)) {
			return false
		}
	}
	return true
}

// List returns the downloads in the order they were added.
func (d *Downloads) List(context.Context) (apitypes.HubDownloadList, error) {
	if err := d.known(); err != nil {
		return apitypes.HubDownloadList{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	out := apitypes.HubDownloadList{Downloads: make([]apitypes.HubDownload, 0, len(d.jobs))}
	for _, job := range d.jobs {
		out.Downloads = append(out.Downloads, cloneJob(job))
	}
	return out, nil
}

// Add puts a download of a choice in the list and returns it in the state
// queued. It reads the repo from the Hub at the revision of the request,
// takes the files of the choice from that answer, and keeps the commit that
// the answer names. It makes the folder of the download at once and writes
// the source record into it.
func (d *Downloads) Add(ctx context.Context, req apitypes.HubDownloadRequest) (apitypes.HubDownload, error) {
	if err := d.known(); err != nil {
		return apitypes.HubDownload{}, err
	}
	if req.Choice == "" || len(req.Choice) > maxChoiceIDBytes {
		return apitypes.HubDownload{}, invalid(apitypes.HubChoiceParameter,
			"The choice is missing or too long. Give the ID of a choice of the repo.")
	}
	root := d.modelsDir()
	if root == "" {
		return apitypes.HubDownload{}, &Error{Code: apitypes.CodeHubNoModelsFolder, Message: msgNoModelsFolder}
	}
	// The daemon reads the files of the choice from the Hub itself. The
	// request names the choice only.
	repo, err := d.client.Repo(ctx, req.Repo, req.Revision)
	if err != nil {
		return apitypes.HubDownload{}, err
	}
	at := slices.IndexFunc(repo.Choices, func(c apitypes.HubChoice) bool { return c.ID == req.Choice })
	if at < 0 {
		return apitypes.HubDownload{}, &Error{Code: apitypes.CodeHubChoiceNotFound, Message: msgChoiceNotFound}
	}
	choice := repo.Choices[at]
	files, ok := downloadFiles(choice)
	if !ok {
		return apitypes.HubDownload{}, &Error{Code: apitypes.CodeHubChoiceIncomplete, Message: msgChoiceIncomplete}
	}
	// The download keeps the commit of the answer. A branch name is not a
	// commit, so an answer without one refuses the download.
	commit := repo.Commit
	if commit == "" {
		return apitypes.HubDownload{}, &Error{Code: apitypes.CodeHubBadAnswer, Message: msgNoCommit}
	}
	folder := filepath.Join(root, folderName(repo.ID, choice))

	save := false
	d.mu.Lock()
	defer d.unlock(&save)
	active := 0
	for _, job := range d.jobs {
		if isEnded(job.State) {
			continue
		}
		active++
		if strings.EqualFold(job.Repo, repo.ID) && job.Commit == commit && job.Choice == choice.ID {
			return apitypes.HubDownload{}, &Error{Code: apitypes.CodeHubDownloadExists, Message: msgDownloadExists}
		}
	}
	if active >= maxActiveDownloads {
		return apitypes.HubDownload{}, &Error{Code: apitypes.CodeHubQueueFull, Message: msgQueueFull}
	}
	if err := d.checkSpace(root, *choice.SizeBytes); err != nil {
		return apitypes.HubDownload{}, err
	}
	if err := newFolder(root, folder); err != nil {
		return apitypes.HubDownload{}, err
	}
	job := &apitypes.HubDownload{
		ID: d.newIDLocked(), Repo: repo.ID, Revision: repo.Revision, Commit: commit,
		Choice: choice.ID, Kind: choice.Kind, Label: choice.Label, Folder: folder,
		State: apitypes.HubDownloadQueued, TotalBytes: *choice.SizeBytes, Files: files,
		CreatedAt: d.now().UTC(),
	}
	if err := writeRecord(*job, false); err != nil {
		// The folder is new and holds nothing else.
		_ = os.RemoveAll(folder)
		return apitypes.HubDownload{}, err
	}
	d.jobs = append(d.jobs, job)
	d.trimLocked()
	save = true
	d.publishLocked(apitypes.TopicHubDownload, job)
	d.signal()
	return cloneJob(job), nil
}

// downloadFiles returns the files of a download of the choice. ok is false
// for a choice that misses a part, and for one with a file that the Hub
// states no size for: without a size no download can be checked.
func downloadFiles(choice apitypes.HubChoice) (files []apitypes.HubDownloadFile, ok bool) {
	if !choice.Complete || choice.SizeBytes == nil {
		return nil, false
	}
	for _, f := range choice.Files {
		if f.SizeBytes == nil {
			return nil, false
		}
		check := apitypes.HubCheckSHA256
		if f.SHA256 == "" {
			check = apitypes.HubCheckSize
		}
		files = append(files, apitypes.HubDownloadFile{
			Path: f.Path, SizeBytes: *f.SizeBytes, SHA256: f.SHA256, Check: check,
			State: apitypes.HubDownloadFileWaiting,
		})
	}
	return files, len(files) > 0
}

// Pause stops a download that runs or waits. Its part files stay, and
// Resume goes on from them.
func (d *Downloads) Pause(_ context.Context, id string) (apitypes.HubDownload, error) {
	if err := d.known(); err != nil {
		return apitypes.HubDownload{}, err
	}
	save := false
	d.mu.Lock()
	defer d.unlock(&save)
	job, err := d.jobInLocked(id, "pause", apitypes.HubDownloadQueued, apitypes.HubDownloadRunning)
	if err != nil {
		return apitypes.HubDownload{}, err
	}
	if d.runID == id {
		d.stopRun()
	}
	job.State, job.BytesPerSecond = apitypes.HubDownloadPaused, 0
	save = true
	d.publishLocked(apitypes.TopicHubDownload, job)
	return cloneJob(job), nil
}

// Resume puts a paused download back in the queue.
func (d *Downloads) Resume(_ context.Context, id string) (apitypes.HubDownload, error) {
	if err := d.known(); err != nil {
		return apitypes.HubDownload{}, err
	}
	save := false
	d.mu.Lock()
	defer d.unlock(&save)
	job, err := d.jobInLocked(id, "resume", apitypes.HubDownloadPaused)
	if err != nil {
		return apitypes.HubDownload{}, err
	}
	if d.removing[id] {
		return apitypes.HubDownload{}, removingError("resume")
	}
	job.State = apitypes.HubDownloadQueued
	save = true
	d.publishLocked(apitypes.TopicHubDownload, job)
	d.signal()
	return cloneJob(job), nil
}

// Retry puts a failed or cancelled download back in the queue. A file that
// failed its check downloads again; the part files of the others count.
func (d *Downloads) Retry(_ context.Context, id string) (apitypes.HubDownload, error) {
	if err := d.known(); err != nil {
		return apitypes.HubDownload{}, err
	}
	save := false
	d.mu.Lock()
	defer d.unlock(&save)
	job, err := d.jobInLocked(id, "retry", apitypes.HubDownloadFailed, apitypes.HubDownloadCancelled)
	if err != nil {
		return apitypes.HubDownload{}, err
	}
	if d.removing[id] {
		return apitypes.HubDownload{}, removingError("retry")
	}
	job.State, job.Failure, job.EndedAt = apitypes.HubDownloadQueued, nil, nil
	for i := range job.Files {
		if job.Files[i].State == apitypes.HubDownloadFileFailed {
			job.Files[i].State = apitypes.HubDownloadFileWaiting
		}
	}
	save = true
	d.publishLocked(apitypes.TopicHubDownload, job)
	d.signal()
	return cloneJob(job), nil
}

// Cancel ends a download that has not finished. With removeFiles it then
// removes the folder of the download with every file in it, after the run
// has let go of its files. Without it the files stay, and Retry goes on from
// them.
func (d *Downloads) Cancel(ctx context.Context, id string, removeFiles bool) (apitypes.HubDownload, error) {
	if err := d.known(); err != nil {
		return apitypes.HubDownload{}, err
	}
	d.mu.Lock()
	job, err := d.jobInLocked(id, "cancel", apitypes.HubDownloadQueued, apitypes.HubDownloadRunning,
		apitypes.HubDownloadPaused, apitypes.HubDownloadFailed, apitypes.HubDownloadCancelled)
	if err != nil {
		d.mu.Unlock()
		return apitypes.HubDownload{}, err
	}
	var running chan struct{}
	if d.runID == id {
		d.stopRun()
		running = d.runDone
	}
	if job.State != apitypes.HubDownloadCancelled {
		now := d.now().UTC()
		job.State, job.EndedAt, job.BytesPerSecond = apitypes.HubDownloadCancelled, &now, 0
	}
	if removeFiles {
		// Retry and Resume refuse the download until the removal has ended.
		d.removing[id] = true
	}
	d.trimLocked()
	d.publishLocked(apitypes.TopicHubDownload, job)
	snapshot := cloneJob(job)
	d.mu.Unlock()
	// The write runs without mu. removing is set already, so a request that
	// comes in now cannot start the folder again.
	d.save()
	if !removeFiles {
		return snapshot, nil
	}
	return d.removeAfterRun(ctx, id, running, snapshot)
}

// removeAfterRun removes the folder of a cancelled download after its run
// has let go of the files, then clears the removing mark and resets the
// files of the download. The removal runs without the lock.
func (d *Downloads) removeAfterRun(ctx context.Context, id string, running chan struct{}, snapshot apitypes.HubDownload) (apitypes.HubDownload, error) {
	err := d.waitAndRemove(ctx, running, snapshot)
	save := false
	d.mu.Lock()
	defer d.unlock(&save)
	delete(d.removing, id)
	if err != nil {
		return apitypes.HubDownload{}, err
	}
	job := d.findLocked(id)
	if job == nil {
		return snapshot, nil
	}
	for i := range job.Files {
		job.Files[i].State, job.Files[i].DoneBytes = apitypes.HubDownloadFileWaiting, 0
	}
	job.DoneBytes = 0
	save = true
	d.publishLocked(apitypes.TopicHubDownload, job)
	return cloneJob(job), nil
}

// waitAndRemove waits until the run has ended, calls the test hook, and
// removes the folder of the download. It holds no lock.
func (d *Downloads) waitAndRemove(ctx context.Context, running chan struct{}, snapshot apitypes.HubDownload) error {
	// The run holds the part file open until it has ended.
	if running != nil {
		select {
		case <-running:
		case <-ctx.Done():
			return fmt.Errorf("wait for the download to stop: %w", ctx.Err())
		}
	}
	if d.beforeRemove != nil {
		d.beforeRemove()
	}
	return removeFolder(d.modelsDir(), snapshot)
}

// removingError returns the wrong-state error of an action on a download
// whose folder is being removed.
func removingError(verb string) error {
	return &Error{Code: apitypes.CodeHubDownloadState, Message: fmt.Sprintf(msgDownloadState, verb, "being removed")}
}

// Forget takes the ended downloads whose folder is folder out of the list,
// after the delete of a model removed that folder. It refuses with
// CodeHubDownloadState, and changes nothing, when a download of that folder
// has not ended or its folder is being removed. A folder that no download
// of the list has is no error. The event of each download that leaves
// carries the download as it was; the workbench reads the list again on
// every event of the topic.
func (d *Downloads) Forget(_ context.Context, folder string) error {
	if err := d.known(); err != nil {
		return err
	}
	save := false
	d.mu.Lock()
	defer d.unlock(&save)
	var gone []*apitypes.HubDownload
	for _, job := range d.jobs {
		if !sameDir(job.Folder, folder) {
			continue
		}
		if !isEnded(job.State) || d.removing[job.ID] {
			return &Error{Code: apitypes.CodeHubDownloadState, Message: fmt.Sprintf(msgDownloadState, "remove", job.State)}
		}
		gone = append(gone, job)
	}
	if len(gone) == 0 {
		return nil
	}
	d.jobs = slices.DeleteFunc(d.jobs, func(job *apitypes.HubDownload) bool { return slices.Contains(gone, job) })
	save = true
	for _, job := range gone {
		d.publishLocked(apitypes.TopicHubDownload, job)
	}
	return nil
}

// Run takes the waiting downloads, one at a time and in the order they were
// added, until ctx ends. A download that runs when ctx ends stays in the
// state running in the state file, so the next start goes on with it. The
// daemon runs it in a goroutine of its own.
func (d *Downloads) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if d.known() != nil {
			// The list cannot be read, so nothing runs. A request or the
			// timer tries the read again.
			select {
			case <-ctx.Done():
				return
			case <-d.wake:
			case <-d.after(unreadRetry):
			}
			continue
		}
		job, runCtx, ok := d.next(ctx)
		if !ok {
			d.mu.Lock()
			unsaved := d.unsaved
			d.mu.Unlock()
			var retry <-chan time.Time
			if unsaved {
				retry = d.after(saveRetry)
			}
			select {
			case <-ctx.Done():
				return
			case <-d.wake:
			case <-retry:
				d.save()
			}
			continue
		}
		err := d.download(runCtx, job)
		d.finish(ctx, job.ID, err)
	}
}

// next marks the first waiting download as running and returns it with the
// context of its run. ok is false when no download waits.
func (d *Downloads) next(ctx context.Context) (apitypes.HubDownload, context.Context, bool) {
	save := false
	d.mu.Lock()
	defer d.unlock(&save)
	for _, job := range d.jobs {
		if job.State != apitypes.HubDownloadQueued || d.removing[job.ID] {
			continue
		}
		job.State = apitypes.HubDownloadRunning
		job.Failure, job.EndedAt, job.BytesPerSecond = nil, nil, 0
		runCtx, stop := context.WithCancel(ctx)
		d.runID, d.stopRun, d.runDone = job.ID, stop, make(chan struct{})
		d.speedAt = time.Time{}
		save = true
		d.publishLocked(apitypes.TopicHubDownload, job)
		return cloneJob(job), runCtx, true
	}
	return apitypes.HubDownload{}, nil, false
}

// download gets every file of the download that is not complete. A file
// that fails its check is deleted, marked failed, and the other files go
// on. Any other error stops the download at once and keeps the part file.
func (d *Downloads) download(ctx context.Context, job apitypes.HubDownload) error {
	root := d.modelsDir()
	if err := claimFolder(root, job); err != nil {
		return err
	}
	var need int64
	for _, f := range job.Files {
		if f.State != apitypes.HubDownloadFileDone {
			need += f.SizeBytes
		}
	}
	if err := d.checkSpace(root, need); err != nil {
		return err
	}
	var failed []string
	for i, f := range job.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		dest, err := fileDest(job.Folder, f.Path)
		if err != nil {
			return err
		}
		if f.State == apitypes.HubDownloadFileDone && hasSize(dest, f.SizeBytes) {
			continue
		}
		d.setFile(job.ID, i, apitypes.HubDownloadFileRunning, 0)
		err = d.downloadFile(ctx, job, i, dest)
		switch {
		case err == nil:
			d.setFile(job.ID, i, apitypes.HubDownloadFileDone, f.SizeBytes)
		case ctx.Err() == nil && checkFailed(err):
			d.log.Warn("hub: a downloaded file failed its check and was deleted", "id", job.ID, "file", f.Path, "error", err)
			d.setFile(job.ID, i, apitypes.HubDownloadFileFailed, 0)
			failed = append(failed, f.Path)
		default:
			d.setFile(job.ID, i, apitypes.HubDownloadFileWaiting, -1)
			return err
		}
	}
	if len(failed) > 0 {
		return &hashError{paths: failed}
	}
	return writeRecord(job, true)
}

// downloadFile gets one file of the download to dest.
func (d *Downloads) downloadFile(ctx context.Context, job apitypes.HubDownload, index int, dest string) error {
	f := job.Files[index]
	if f.SizeBytes == 0 {
		// The Hub states an empty file, so there is nothing to ask for.
		if f.SHA256 != "" && f.SHA256 != emptySHA256 {
			return &fetch.HashMismatchError{URL: f.Path, Want: f.SHA256, Got: emptySHA256}
		}
		return store.WriteFileAtomic(dest, nil, 0o644)
	}
	req := fetch.DownloadRequest{
		URL:        d.client.base + "/" + job.Repo + "/resolve/" + url.PathEscape(job.Commit) + "/" + escapePath(f.Path),
		Dest:       dest,
		SHA256:     f.SHA256,
		Size:       f.SizeBytes,
		Unverified: f.SHA256 == "",
		Progress:   func(done, _ int64) { d.progress(job.ID, index, done) },
	}
	// The token is read now, for this file. Package fetch sends it to the
	// host of the Hub only, and never after a redirect to another host, such
	// as the storage of the large files.
	if token := d.client.tokenNow(); token != "" {
		req.Header = http.Header{"Authorization": {"Bearer " + token}}
	}
	_, err := d.client.fetch.Download(ctx, req)
	return err
}

// finish records the end of a run. A download that an action paused or
// cancelled keeps the state of that action. A download whose run ended
// because ctx ended stays running, so the next start goes on with it.
func (d *Downloads) finish(ctx context.Context, id string, err error) {
	save := false
	d.mu.Lock()
	defer d.unlock(&save)
	d.stopRun()
	close(d.runDone)
	d.runID, d.stopRun, d.runDone = "", nil, nil
	job := d.findLocked(id)
	if job == nil {
		return
	}
	job.BytesPerSecond = 0
	if job.State == apitypes.HubDownloadRunning && ctx.Err() == nil {
		now := d.now().UTC()
		job.EndedAt = &now
		if err == nil {
			job.State, job.DoneBytes = apitypes.HubDownloadDone, job.TotalBytes
		} else {
			d.log.Warn("hub: a download failed", "id", id, "error", err)
			job.State, job.Failure = apitypes.HubDownloadFailed, failureOf(err)
		}
		d.trimLocked()
	}
	save = true
	d.publishLocked(apitypes.TopicHubDownload, job)
	if job.State == apitypes.HubDownloadDone {
		d.publishLocked(apitypes.TopicHubDownloadFinished, job)
	}
}

// setFile sets the state of a file of a download. done is the bytes of the
// file on the disk, or -1 to keep the number that the download holds.
func (d *Downloads) setFile(id string, index int, state apitypes.HubDownloadFileState, done int64) {
	save := false
	d.mu.Lock()
	defer d.unlock(&save)
	job := d.findLocked(id)
	if job == nil || index >= len(job.Files) {
		return
	}
	job.Files[index].State = state
	if done >= 0 {
		job.Files[index].DoneBytes = done
	}
	job.DoneBytes = doneBytes(job)
	// A file that starts reports the bytes of an earlier run first. They
	// are no speed.
	d.speedAt = time.Time{}
	save = true
	d.publishLocked(apitypes.TopicHubDownload, job)
}

// progress takes the bytes on the disk of a file that downloads. It updates
// the speed once a second, and sends an event at most every publishEvery.
func (d *Downloads) progress(id string, index int, done int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	job := d.findLocked(id)
	if job == nil || job.State != apitypes.HubDownloadRunning || index >= len(job.Files) {
		return
	}
	job.Files[index].DoneBytes = done
	job.DoneBytes = doneBytes(job)
	now := d.now()
	switch elapsed := now.Sub(d.speedAt); {
	case d.speedAt.IsZero():
		d.speedAt, d.speedBytes = now, job.DoneBytes
	case elapsed >= time.Second:
		job.BytesPerSecond = max(0, float64(job.DoneBytes-d.speedBytes)/elapsed.Seconds())
		d.speedAt, d.speedBytes = now, job.DoneBytes
	}
	if now.Sub(d.published) < publishEvery {
		return
	}
	d.published = now
	d.publishLocked(apitypes.TopicHubDownload, job)
}

// checkSpace fails with the code CodeHubNoSpace when the volume of dir has
// less free space than need and the margin. A volume that cannot be
// measured passes: a full disk still ends the write with an error.
func (d *Downloads) checkSpace(dir string, need int64) error {
	free, err := d.freeSpace(dir)
	if err != nil {
		if !errors.Is(err, winsys.ErrUnsupported) {
			d.log.Warn("hub: the free space cannot be measured", "error", err)
		}
		return nil
	}
	want := uint64(max(need, 0))
	if want+d.margin <= free {
		return nil
	}
	return &Error{Code: apitypes.CodeHubNoSpace, Message: fmt.Sprintf(msgNoSpace, sizeOf(free), sizeOf(want), sizeOf(d.margin))}
}

// jobInLocked returns the download with the ID when its state is one of
// states.
func (d *Downloads) jobInLocked(id, verb string, states ...apitypes.HubDownloadState) (*apitypes.HubDownload, error) {
	job := d.findLocked(id)
	if job == nil {
		return nil, &Error{Code: apitypes.CodeHubDownloadNotFound, Message: msgDownloadNotFound}
	}
	if !slices.Contains(states, job.State) {
		return nil, &Error{Code: apitypes.CodeHubDownloadState, Message: fmt.Sprintf(msgDownloadState, verb, job.State)}
	}
	return job, nil
}

// findLocked returns the download with the ID, or nil.
func (d *Downloads) findLocked(id string) *apitypes.HubDownload {
	for _, job := range d.jobs {
		if job.ID == id {
			return job
		}
	}
	return nil
}

// newIDLocked returns a download ID that no download in the list has.
func (d *Downloads) newIDLocked() string {
	for {
		var b [4]byte
		_, _ = rand.Read(b[:])
		id := "d-" + hex.EncodeToString(b[:])
		if d.findLocked(id) == nil {
			return id
		}
	}
}

// trimLocked drops the oldest finished and cancelled downloads beyond
// maxEndedDownloads. Their folders stay.
func (d *Downloads) trimLocked() {
	ended := 0
	for _, job := range d.jobs {
		if isEnded(job.State) {
			ended++
		}
	}
	drop := ended - maxEndedDownloads
	if drop <= 0 {
		return
	}
	d.jobs = slices.DeleteFunc(d.jobs, func(job *apitypes.HubDownload) bool {
		if drop > 0 && isEnded(job.State) {
			drop--
			return true
		}
		return false
	})
}

// unlock releases mu, then saves the list when *save is set. A method sets
// save where it changed the list. The write runs without mu, so a progress
// event or a request does not wait for the disk.
func (d *Downloads) unlock(save *bool) {
	d.mu.Unlock()
	if *save {
		d.save()
	}
}

// save writes the list to the state file. The copy is taken under mu, and
// the write is not. saveMu keeps two writes in the order of their copies. A
// failure is logged: the list in memory stays right, and the next change
// writes the file again. The caller must not hold mu.
func (d *Downloads) save() {
	d.saveMu.Lock()
	defer d.saveMu.Unlock()
	d.mu.Lock()
	state := downloadState{Jobs: make([]apitypes.HubDownload, 0, len(d.jobs))}
	for _, job := range d.jobs {
		state.Jobs = append(state.Jobs, cloneJob(job))
	}
	d.mu.Unlock()
	err := d.file.Save(func(path string) error { return store.WriteJSON(path, state, 0o600) })
	var unread *store.NotReadError
	switch {
	case err == nil:
		d.mu.Lock()
		was := d.unsaved
		d.unsaved = false
		d.mu.Unlock()
		if was {
			d.log.Info("hub: the download list is saved again")
		}
	case errors.As(err, &unread):
		d.log.Warn("hub: the download list could not be saved", "error", err)
	default:
		d.mu.Lock()
		first := !d.unsaved
		d.unsaved = true
		d.mu.Unlock()
		if first {
			d.log.Warn("hub: the download list could not be saved; Spork tries again", "error", err)
			d.signal()
		}
	}
}

// publishLocked sends a copy of the download on the topic. Publish never
// waits for a subscriber.
func (d *Downloads) publishLocked(topic string, job *apitypes.HubDownload) {
	if d.events != nil {
		d.events.Publish(topic, cloneJob(job))
	}
}

// signal tells Run that a download may wait.
func (d *Downloads) signal() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// hashError says that files of a download failed their check and were
// deleted.
type hashError struct{ paths []string }

func (e *hashError) Error() string { return "files failed their check: " + strings.Join(e.paths, ", ") }

// checkFailed reports whether err says that a file did not have the size or
// the SHA-256 that the Hub states.
func checkFailed(err error) bool {
	var hash *fetch.HashMismatchError
	var size *fetch.SizeMismatchError
	var large *fetch.TooLargeError
	return errors.As(err, &hash) || errors.As(err, &size) || errors.As(err, &large)
}

// failureOf returns what a download that failed with err tells its user.
// The message never holds the error itself.
func failureOf(err error) *apitypes.HubDownloadFailure {
	var hashes *hashError
	if errors.As(err, &hashes) {
		return &apitypes.HubDownloadFailure{Code: apitypes.HubFailureHashMismatch, Message: msgHashMismatch}
	}
	var coded *Error
	if errors.As(err, &coded) && coded.Code == apitypes.CodeHubNoSpace {
		return &apitypes.HubDownloadFailure{Code: apitypes.HubFailureNoSpace, Message: coded.Message}
	}
	var noSpace *fetch.NoSpaceError
	if errors.As(err, &noSpace) {
		return &apitypes.HubDownloadFailure{Code: apitypes.HubFailureNoSpace, Message: msgNoSpaceRun}
	}
	if errors.Is(err, errFolderRefused) {
		return &apitypes.HubDownloadFailure{Code: apitypes.HubFailureFolderRefused, Message: msgFolderRun}
	}
	if errors.Is(err, fetch.ErrResumeUnknown) {
		return &apitypes.HubDownloadFailure{Code: apitypes.HubFailureHubFailed, Message: msgResumeUnknown}
	}
	var status *fetch.HTTPError
	if errors.As(err, &status) && (status.StatusCode == http.StatusUnauthorized || status.StatusCode == http.StatusForbidden) {
		return &apitypes.HubDownloadFailure{Code: apitypes.HubFailureHubFailed, Message: msgGated}
	}
	return &apitypes.HubDownloadFailure{Code: apitypes.HubFailureHubFailed, Message: msgDownloadFailed}
}

// isEnded reports whether a download in the state is over: finished or
// cancelled.
func isEnded(state apitypes.HubDownloadState) bool {
	return state == apitypes.HubDownloadDone || state == apitypes.HubDownloadCancelled
}

// doneBytes returns the sum of the bytes of the files on the disk.
func doneBytes(job *apitypes.HubDownload) int64 {
	var sum int64
	for _, f := range job.Files {
		sum += f.DoneBytes
	}
	return sum
}

// cloneJob returns a copy of the download that shares no memory with it.
func cloneJob(job *apitypes.HubDownload) apitypes.HubDownload {
	out := *job
	out.Files = slices.Clone(job.Files)
	if job.Failure != nil {
		failure := *job.Failure
		out.Failure = &failure
	}
	if job.EndedAt != nil {
		ended := *job.EndedAt
		out.EndedAt = &ended
	}
	return out
}

// escapePath escapes each part of a path in a repo for an address.
func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// sizeOf returns the text of a size for a message: "19.6 GB".
func sizeOf(n uint64) string {
	size, _ := units.Bytes(int64(min(n, math.MaxInt64)))
	return size.String()
}
