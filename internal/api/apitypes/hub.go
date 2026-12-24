package apitypes

import "time"

// The query parameters of the Hub routes.
const (
	// HubQueryParameter is the search text. The daemon sends it to the Hub
	// and nowhere else.
	HubQueryParameter = "q"
	// HubFormatParameter is a HubFormat. Empty means every format.
	HubFormatParameter = "format"
	// HubTaskParameter is the task of the models, such as
	// "text-generation". Empty means every task.
	HubTaskParameter = "task"
	// HubSortParameter is a HubSort. Empty means HubSortDownloads.
	HubSortParameter = "sort"
	// HubRepoParameter is the ID of a repo: owner/name.
	HubRepoParameter = "repo"
	// HubRevisionParameter is a branch, a tag or a commit of the repo. Empty
	// means main.
	HubRevisionParameter = "revision"
)

// HubFormat is a format of model files that a search can keep.
type HubFormat string

// The formats of a search.
const (
	// HubFormatAny keeps every repo.
	HubFormatAny HubFormat = ""
	// HubFormatPack keeps the repos of Basalt packs.
	HubFormatPack HubFormat = "pack"
	// HubFormatGGUF keeps the repos of GGUF files.
	HubFormatGGUF HubFormat = "gguf"
	// HubFormatSafetensors keeps the repos of safetensors checkpoints.
	HubFormatSafetensors HubFormat = "safetensors"
)

// HubSort is the order of the results of a search, the largest value first.
type HubSort string

// The orders of a search.
const (
	// HubSortDownloads orders by the downloads of the last 30 days.
	HubSortDownloads HubSort = "downloads"
	// HubSortLikes orders by the likes.
	HubSortLikes HubSort = "likes"
	// HubSortUpdated orders by the time of the last change.
	HubSortUpdated HubSort = "updated"
	// HubSortTrending orders by the trend score of the Hub.
	HubSortTrending HubSort = "trending"
)

// HubSearchResponse is the answer of GET /api/v1/hub/search.
type HubSearchResponse struct {
	// TokenPresent says whether Spork found a token of the Hub. The token
	// itself never leaves the daemon.
	TokenPresent bool `json:"token_present"`
	// Results are the repos, in the order of the search. At most 30.
	Results []HubRepoSummary `json:"results"`
}

// HubRepoSummary is one result of a search.
type HubRepoSummary struct {
	// ID is the repo ID: owner/name.
	ID string `json:"id"`
	// Formats are the formats that the tags of the repo name, in the order
	// pack, gguf, safetensors. Empty when the tags name none.
	Formats []HubFormat `json:"formats"`
	// Task is the task of the models, such as "text-generation", or empty.
	Task string `json:"task"`
	// Downloads counts the downloads of the last 30 days.
	Downloads int64 `json:"downloads"`
	// Likes counts the likes.
	Likes int64 `json:"likes"`
}

// HubRepo is the answer of GET /api/v1/hub/repo: one repo at one revision,
// with its files grouped into the choices of a download.
type HubRepo struct {
	// ID is the repo ID: owner/name.
	ID string `json:"id"`
	// Revision is the revision that was asked for: a branch, a tag or a
	// commit.
	Revision string `json:"revision"`
	// Commit is the commit that the revision named at the time of the
	// answer, as 40 hexadecimal digits, or empty when the Hub gave none.
	Commit string `json:"commit"`
	// License is the licence that the model card names, such as
	// "apache-2.0", or empty.
	License string `json:"license"`
	// Gated says that the Hub gives the files only to an account that
	// accepted the terms of the repo.
	Gated bool `json:"gated"`
	// TokenPresent says whether Spork found a token of the Hub.
	TokenPresent bool `json:"token_present"`
	// Task is the task of the models, or empty.
	Task string `json:"task"`
	// Downloads counts the downloads of the last 30 days.
	Downloads int64 `json:"downloads"`
	// Likes counts the likes.
	Likes int64 `json:"likes"`
	// FileCount counts the files of the repo that Spork accepted.
	FileCount int `json:"file_count"`
	// SkippedFiles counts the files whose path Spork refused, such as a
	// path with "..". They are in no choice.
	SkippedFiles int `json:"skipped_files"`
	// Choices are the downloads that the repo offers: the packs first, then
	// the GGUF choices, then the checkpoint, each kind by size.
	Choices []HubChoice `json:"choices"`
}

// HubChoiceKind is the kind of a choice.
type HubChoiceKind string

// The kinds of a choice.
const (
	// HubChoicePack is one Basalt pack, with all its parts.
	HubChoicePack HubChoiceKind = "pack"
	// HubChoiceGGUF is one GGUF model file or split set, with a projector
	// when the repo has one.
	HubChoiceGGUF HubChoiceKind = "gguf"
	// HubChoiceCheckpoint is the whole safetensors checkpoint at the top of
	// the repo.
	HubChoiceCheckpoint HubChoiceKind = "checkpoint"
)

// HubChoice is one download that a repo offers.
type HubChoice struct {
	// ID is unique in the repo and stays the same between two reads of the
	// same revision.
	ID string `json:"id"`
	// Kind is the kind of the choice.
	Kind HubChoiceKind `json:"kind"`
	// Label names the choice for people: the quantisation of a GGUF
	// choice, or the file name of a pack. Empty for the checkpoint.
	Label string `json:"label"`
	// Quant is the quantisation that the file name states, such as
	// "Q4_K_M", or empty.
	Quant string `json:"quant"`
	// SizeBytes is the sum of the sizes of the files. It is null when the
	// Hub gave no size for a file.
	SizeBytes *int64 `json:"size_bytes" tstype:"number | null,required"`
	// Complete is false for a split set or a pack in parts that misses a
	// part.
	Complete bool `json:"complete"`
	// Files are the files of the choice, in the order of their parts.
	Files []HubFile `json:"files"`
}

// HubFileRole says what a file of a choice is for.
type HubFileRole string

// The roles of a file.
const (
	// HubFileWeights is a file of weights: a pack, a GGUF file or part, a
	// safetensors shard.
	HubFileWeights HubFileRole = "weights"
	// HubFileProjector is the vision projector of a GGUF model.
	HubFileProjector HubFileRole = "projector"
	// HubFileOther is any other file of a checkpoint, such as config.json.
	HubFileOther HubFileRole = "other"
)

// HubFile is one file of a choice.
type HubFile struct {
	// Path is the path in the repo, with "/" between folders.
	Path string `json:"path"`
	// SizeBytes is the size, or null when the Hub gave none.
	SizeBytes *int64 `json:"size_bytes" tstype:"number | null,required"`
	// SHA256 is the SHA-256 that the Hub publishes for a file in large-file
	// storage, as 64 lower-case hexadecimal digits. Empty for a small file.
	SHA256 string `json:"sha256"`
	// Role says what the file is for.
	Role HubFileRole `json:"role"`
}

// HubCard is the answer of GET /api/v1/hub/card.
type HubCard struct {
	// Present is false when the repo has no model card.
	Present bool `json:"present"`
	// Text is the Markdown of the card without its metadata block. It is
	// text from the internet: the workbench draws it without HTML, without
	// images and without links that open.
	Text string `json:"text"`
}

// The codes of the Hub routes.
const (
	// CodeHubGated: the Hub gives this repo or its model card only to an
	// account with access. The status is 403.
	CodeHubGated = "hub_gated"
	// CodeHubNotFound: the Hub has no public repo with this ID, or no such
	// revision. The status is 404.
	CodeHubNotFound = "hub_not_found"
	// CodeHubRateLimited: the Hub asks Spork to wait. The detail holds
	// "retry_at" in RFC 3339 when the Hub named a time. The status is 429.
	CodeHubRateLimited = "hub_rate_limited"
	// CodeHubOffline: Spork could not reach the Hub, the Hub did not answer
	// in time, or it answered with a server error. The status is 502.
	CodeHubOffline = "hub_offline"
	// CodeHubAnswerTooLarge: the answer of the Hub is larger than Spork
	// reads. The status is 502.
	CodeHubAnswerTooLarge = "hub_answer_too_large"
	// CodeHubBadAnswer: the Hub sent an answer that Spork cannot read. The
	// status is 502.
	CodeHubBadAnswer = "hub_bad_answer"
)

// HubChoiceParameter is the field of a download request that names the
// choice: the ID of one of the choices of a HubRepo.
const HubChoiceParameter = "choice"

// The topics of the download manager.
const (
	// TopicHubDownload is the topic of the event that the download manager
	// sends when a download changes: its state, the state of a file, and its
	// progress at most twice a second while it runs. Its data is a
	// HubDownload.
	TopicHubDownload = "hub.download"
	// TopicHubDownloadFinished is the topic of the event that the download
	// manager sends when a download has every file and each file passed its
	// check. Its data is the HubDownload. The model library lists the model
	// from then on.
	TopicHubDownloadFinished = "hub.download.finished"
)

// HubDownloadRequest is the body of POST /api/v1/hub/downloads. It names a
// choice only: the daemon reads the files, their sizes and their SHA-256
// from the Hub itself.
type HubDownloadRequest struct {
	// Repo is the repo ID: owner/name.
	Repo string `json:"repo"`
	// Revision is a branch, a tag or a commit. Empty means main. The
	// download keeps the commit that the revision names when it is added.
	Revision string `json:"revision" openapi:"optional"`
	// Choice is the ID of a choice of the repo at that revision.
	Choice string `json:"choice"`
}

// HubDownloadCancelRequest is the body of POST
// /api/v1/hub/downloads/{id}/cancel. The body can be left out.
type HubDownloadCancelRequest struct {
	// RemoveFiles removes the folder of the download with every file in it.
	// Without it the files that arrived stay, and Retry goes on from them.
	RemoveFiles bool `json:"remove_files" openapi:"optional"`
}

// HubDownloadState is how far a download is.
type HubDownloadState string

// The states of a download.
const (
	// HubDownloadQueued: the download waits for the one before it.
	HubDownloadQueued HubDownloadState = "queued"
	// HubDownloadRunning: the download runs. At most one does.
	HubDownloadRunning HubDownloadState = "running"
	// HubDownloadPaused: somebody paused the download. It waits for Resume.
	HubDownloadPaused HubDownloadState = "paused"
	// HubDownloadDone: every file is there and passed its check.
	HubDownloadDone HubDownloadState = "done"
	// HubDownloadFailed: the download stopped. Failure says why. The files
	// that arrived stay, and Retry goes on from them.
	HubDownloadFailed HubDownloadState = "failed"
	// HubDownloadCancelled: somebody cancelled the download.
	HubDownloadCancelled HubDownloadState = "cancelled"
)

// HubDownloadFileState is how far one file of a download is.
type HubDownloadFileState string

// The states of a file of a download.
const (
	// HubDownloadFileWaiting: the file is not complete yet.
	HubDownloadFileWaiting HubDownloadFileState = "waiting"
	// HubDownloadFileRunning: the file downloads now.
	HubDownloadFileRunning HubDownloadFileState = "running"
	// HubDownloadFileDone: the file is complete and passed its check.
	HubDownloadFileDone HubDownloadFileState = "done"
	// HubDownloadFileFailed: the file failed its check, and Spork deleted it.
	HubDownloadFileFailed HubDownloadFileState = "failed"
)

// HubDownloadCheck says how Spork checks a downloaded file.
type HubDownloadCheck string

// The checks of a file.
const (
	// HubCheckSHA256: the size and the SHA-256 that the Hub states.
	HubCheckSHA256 HubDownloadCheck = "sha256"
	// HubCheckSize: the size only. The Hub states no SHA-256 for a small
	// file outside its large-file storage.
	HubCheckSize HubDownloadCheck = "size"
)

// The codes of HubDownloadFailure.
const (
	// HubFailureHashMismatch: a file did not have the size or the SHA-256
	// that the Hub states. Spork deleted it and kept the other files.
	HubFailureHashMismatch = "hash_mismatch"
	// HubFailureNoSpace: the volume of the models folder has too little free
	// space.
	HubFailureNoSpace = "no_space"
	// HubFailureFolderRefused: the folder of the download is not the plain
	// folder that Spork made for it directly inside the models folder of
	// now. Spork wrote nothing.
	HubFailureFolderRefused = "folder_refused"
	// HubFailureHubFailed: the Hub or the network failed. The files that
	// arrived stay for a retry.
	HubFailureHubFailed = "hub_failed"
)

// HubDownload is one download: one choice of one repo at one commit, into
// one folder inside the models folder.
type HubDownload struct {
	// ID names the download, such as "d-1a2b3c4d".
	ID string `json:"id"`
	// Repo is the repo ID: owner/name.
	Repo string `json:"repo"`
	// Revision is the revision that the request named.
	Revision string `json:"revision"`
	// Commit is the commit that the files come from: 40 hexadecimal digits,
	// or the revision when the Hub named no commit.
	Commit string `json:"commit"`
	// Choice is the ID of the choice.
	Choice string `json:"choice"`
	// Kind is the kind of the choice.
	Kind HubChoiceKind `json:"kind"`
	// Label names the choice for people. Empty for a checkpoint.
	Label string `json:"label"`
	// Folder is the folder that Spork made for the download inside the
	// models folder.
	Folder string `json:"folder"`
	// State is how far the download is.
	State HubDownloadState `json:"state"`
	// TotalBytes is the sum of the sizes of the files.
	TotalBytes int64 `json:"total_bytes"`
	// DoneBytes is the bytes on the disk, as far as Spork knows.
	DoneBytes int64 `json:"done_bytes"`
	// BytesPerSecond is the speed of the last second while the download
	// runs, and 0 otherwise.
	BytesPerSecond float64 `json:"bytes_per_second"`
	// Files are the files of the choice, in the order of the download.
	Files []HubDownloadFile `json:"files"`
	// Failure says why the download failed. It is null otherwise.
	Failure *HubDownloadFailure `json:"failure" tstype:"HubDownloadFailure | null,required"`
	// CreatedAt is when the download was added.
	CreatedAt time.Time `json:"created_at"`
	// EndedAt is when the download finished, failed or was cancelled. It is
	// null before.
	EndedAt *time.Time `json:"ended_at" tstype:"string /* RFC 3339 */ | null,required"`
}

// HubDownloadFile is one file of a download.
type HubDownloadFile struct {
	// Path is the path in the repo, and below the folder of the download.
	Path string `json:"path"`
	// SizeBytes is the size that the Hub states.
	SizeBytes int64 `json:"size_bytes"`
	// SHA256 is the SHA-256 that the Hub states, or empty for a small file.
	SHA256 string `json:"sha256"`
	// Check says how Spork checks the file.
	Check HubDownloadCheck `json:"check"`
	// State is how far the file is.
	State HubDownloadFileState `json:"state"`
	// DoneBytes is the bytes of the file on the disk, as far as Spork knows.
	DoneBytes int64 `json:"done_bytes"`
}

// HubDownloadFailure says why a download failed.
type HubDownloadFailure struct {
	// Code is one of the HubFailure codes.
	Code string `json:"code"`
	// Message is for people. It never holds the token.
	Message string `json:"message"`
}

// HubDownloadList is the answer of GET /api/v1/hub/downloads.
type HubDownloadList struct {
	// Downloads are the downloads in the order they were added: the ones
	// that wait, run, are paused or failed, and the last finished and
	// cancelled ones.
	Downloads []HubDownload `json:"downloads"`
}

// The codes of the download routes.
const (
	// CodeHubDownloadNotFound: no download has this ID. The status is 404.
	CodeHubDownloadNotFound = "hub_download_not_found"
	// CodeHubDownloadState: the download is not in a state for this action.
	// The status is 409.
	CodeHubDownloadState = "hub_download_state"
	// CodeHubChoiceNotFound: the repo has no choice with this ID at this
	// revision. The status is 404.
	CodeHubChoiceNotFound = "hub_choice_not_found"
	// CodeHubChoiceIncomplete: the choice misses a part, or the Hub gives no
	// size for a file of it. The status is 409.
	CodeHubChoiceIncomplete = "hub_choice_incomplete"
	// CodeHubDownloadExists: the same choice of the same repo at the same
	// commit is in the list and has not finished. The status is 409.
	CodeHubDownloadExists = "hub_download_exists"
	// CodeHubQueueFull: the list holds as many unfinished downloads as it
	// takes. The status is 409.
	CodeHubQueueFull = "hub_queue_full"
	// CodeHubNoModelsFolder: the user has chosen no models folder. The
	// status is 409.
	CodeHubNoModelsFolder = "hub_no_models_folder"
	// CodeHubFolderRefused: the folder of the download exists already, the
	// models folder is not a folder, or Spork did not make the folder. The
	// status is 409.
	CodeHubFolderRefused = "hub_folder_refused"
	// CodeHubNoSpace: the volume of the models folder has too little free
	// space for the download and the margin. The status is 409.
	CodeHubNoSpace = "hub_no_space"
)
