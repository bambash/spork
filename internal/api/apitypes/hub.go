package apitypes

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
