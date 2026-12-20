package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fetch"
)

// packTag is the tag of the Hub that marks a repo of Basalt packs.
const packTag = "basalt"

// maxLicenseBytes is the longest licence name that an answer passes on.
const maxLicenseBytes = 128

// SearchQuery is what a search asks for. The zero value asks for the repos
// with the most downloads.
type SearchQuery struct {
	// Text is the search text. The Hub matches it against the repo IDs.
	Text string
	// Format keeps the repos of one format. Empty keeps every repo.
	Format apitypes.HubFormat
	// Task keeps the repos of one task, such as "text-generation". Empty
	// keeps every repo.
	Task string
	// Sort is the order of the results. Empty means HubSortDownloads.
	Sort apitypes.HubSort
}

// formatTag returns the tag of the Hub for a format, and false for a value
// that is no format.
func formatTag(format apitypes.HubFormat) (string, bool) {
	switch format {
	case apitypes.HubFormatAny:
		return "", true
	case apitypes.HubFormatPack:
		return packTag, true
	case apitypes.HubFormatGGUF:
		return "gguf", true
	case apitypes.HubFormatSafetensors:
		return "safetensors", true
	}
	return "", false
}

// sortField returns the sort field of the Hub for an order, and false for a
// value that is no order.
func sortField(sort apitypes.HubSort) (string, bool) {
	switch sort {
	case "", apitypes.HubSortDownloads:
		return "downloads", true
	case apitypes.HubSortLikes:
		return "likes", true
	case apitypes.HubSortUpdated:
		return "lastModified", true
	case apitypes.HubSortTrending:
		return "trendingScore", true
	}
	return "", false
}

// check validates the query before anything is sent.
func (q SearchQuery) check() error {
	if !validQueryText(q.Text) {
		return invalid(apitypes.HubQueryParameter,
			"The search text is too long or holds a control character. It has at most 200 bytes.")
	}
	if _, ok := formatTag(q.Format); !ok {
		return invalid(apitypes.HubFormatParameter, "The format is not one of pack, gguf and safetensors.")
	}
	if q.Task != "" && !validTask(q.Task) {
		return invalid(apitypes.HubTaskParameter,
			"The task is not valid. It has lower-case letters, digits and '-', such as text-generation.")
	}
	if _, ok := sortField(q.Sort); !ok {
		return invalid(apitypes.HubSortParameter, "The order is not one of downloads, likes, updated and trending.")
	}
	return nil
}

// hubModel is the part of a model entry of the Hub that the client reads.
// A search answer is a list of them without siblings. A repo answer is one
// of them with siblings.
type hubModel struct {
	ID          string          `json:"id"`
	SHA         string          `json:"sha"`
	PipelineTag string          `json:"pipeline_tag"`
	Downloads   int64           `json:"downloads"`
	Likes       int64           `json:"likes"`
	Tags        []string        `json:"tags"`
	Gated       json.RawMessage `json:"gated"`
	CardData    struct {
		License json.RawMessage `json:"license"`
	} `json:"cardData"`
	Siblings []hubSibling `json:"siblings"`
}

// hubSibling is one file of a repo answer.
type hubSibling struct {
	Path string `json:"rfilename"`
	Size *int64 `json:"size"`
	LFS  *struct {
		SHA256 string `json:"sha256"`
		Size   *int64 `json:"size"`
	} `json:"lfs"`
}

// Search returns the repos that fit the query: at most 30. It sends the
// search text and the filters to the Hub, and no token.
func (c *Client) Search(ctx context.Context, query SearchQuery) (apitypes.HubSearchResponse, error) {
	if err := query.check(); err != nil {
		return apitypes.HubSearchResponse{}, err
	}
	values := url.Values{}
	if query.Text != "" {
		values.Set("search", query.Text)
	}
	if tag, _ := formatTag(query.Format); tag != "" {
		values.Set("filter", tag)
	}
	if query.Task != "" {
		values.Set("pipeline_tag", query.Task)
	}
	field, _ := sortField(query.Sort)
	values.Set("sort", field)
	values.Set("direction", "-1")
	values.Set("limit", strconv.Itoa(searchLimit))

	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	body, err := c.read(callCtx, "/api/models?"+values.Encode(), maxSearchBytes, "")
	if err != nil {
		return apitypes.HubSearchResponse{}, c.failure(ctx, "the search", err, nil)
	}
	var models []hubModel
	if err := json.Unmarshal(body, &models); err != nil {
		return apitypes.HubSearchResponse{}, badAnswer("the search", err)
	}
	results := make([]apitypes.HubRepoSummary, 0, min(len(models), searchLimit))
	for _, m := range models {
		if len(results) == searchLimit {
			break
		}
		// An ID that the client refuses could not be opened.
		if !ValidRepoID(m.ID) {
			continue
		}
		results = append(results, apitypes.HubRepoSummary{
			ID: m.ID, Formats: formatsOf(m.Tags), Task: taskOf(m.PipelineTag),
			Downloads: max(m.Downloads, 0), Likes: max(m.Likes, 0),
		})
	}
	return apitypes.HubSearchResponse{TokenPresent: c.tokenNow() != "", Results: results}, nil
}

// Repo returns a repo at a revision, with its files grouped into choices.
// An empty revision means main. It sends the token when there is one.
func (c *Client) Repo(ctx context.Context, repo, revision string) (apitypes.HubRepo, error) {
	rev, err := checkRepo(repo, revision)
	if err != nil {
		return apitypes.HubRepo{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	what := "the repo " + repo
	token := c.tokenNow()
	body, err := c.read(callCtx, "/api/models/"+repo+"/revision/"+url.PathEscape(rev)+"?blobs=true", maxRepoBytes, token)
	if err != nil {
		// The Hub answers 401 for a repo that does not exist, so that an
		// answer does not tell whether a private repo exists.
		return apitypes.HubRepo{}, c.failure(ctx, what, err, statusCodes{
			http.StatusUnauthorized: apitypes.CodeHubNotFound,
			http.StatusForbidden:    apitypes.CodeHubGated,
			http.StatusNotFound:     apitypes.CodeHubNotFound,
		})
	}
	var model hubModel
	if err := json.Unmarshal(body, &model); err != nil {
		return apitypes.HubRepo{}, badAnswer(what, err)
	}
	files, skipped := filesOf(model.Siblings)
	if skipped > 0 {
		c.log.Warn("hub: file paths refused", "repo", repo, "count", skipped)
	}
	out := apitypes.HubRepo{
		ID:           repo,
		Revision:     rev,
		License:      licenseOf(model.CardData.License),
		Gated:        gatedOf(model.Gated),
		TokenPresent: token != "",
		Task:         taskOf(model.PipelineTag),
		Downloads:    max(model.Downloads, 0),
		Likes:        max(model.Likes, 0),
		FileCount:    len(files),
		SkippedFiles: skipped,
		Choices:      groupFiles(files),
	}
	if commitPattern.MatchString(model.SHA) {
		out.Commit = model.SHA
	}
	// The Hub gives the ID in the case of the repo.
	if ValidRepoID(model.ID) {
		out.ID = model.ID
	}
	return out, nil
}

// Card returns the model card of a repo at a revision: README.md without
// its metadata block. A repo without README.md gives a card that is not
// present. It sends the token when there is one.
func (c *Client) Card(ctx context.Context, repo, revision string) (apitypes.HubCard, error) {
	rev, err := checkRepo(repo, revision)
	if err != nil {
		return apitypes.HubCard{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	body, err := c.read(callCtx, "/"+repo+"/resolve/"+url.PathEscape(rev)+"/README.md", maxCardBytes, c.tokenNow())
	if err != nil {
		var status *fetch.HTTPError
		if ctx.Err() == nil && errors.As(err, &status) && status.StatusCode == http.StatusNotFound {
			return apitypes.HubCard{}, nil
		}
		return apitypes.HubCard{}, c.failure(ctx, "the model card of "+repo, err, statusCodes{
			http.StatusUnauthorized: apitypes.CodeHubGated,
			http.StatusForbidden:    apitypes.CodeHubGated,
		})
	}
	return apitypes.HubCard{Present: true, Text: cardText(body)}, nil
}

// formatsOf returns the formats that the tags of a repo name, in the order
// pack, gguf, safetensors. The result is never nil.
func formatsOf(tags []string) []apitypes.HubFormat {
	formats := []apitypes.HubFormat{}
	for _, format := range []apitypes.HubFormat{apitypes.HubFormatPack, apitypes.HubFormatGGUF, apitypes.HubFormatSafetensors} {
		if tag, _ := formatTag(format); slices.Contains(tags, tag) {
			formats = append(formats, format)
		}
	}
	return formats
}

// licenseOf returns the licence of the card metadata: a name, or a list of
// names joined by commas. It returns "" for any other value.
func licenseOf(raw json.RawMessage) string {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return clip(one, maxLicenseBytes)
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return clip(strings.Join(many, ", "), maxLicenseBytes)
	}
	return ""
}

// gatedOf reads the gated field of the Hub: false, or the kind of the gate
// ("auto" or "manual"). A value that is missing counts as not gated.
func gatedOf(raw json.RawMessage) bool {
	var flag bool
	if json.Unmarshal(raw, &flag) == nil {
		return flag
	}
	var mode string
	if json.Unmarshal(raw, &mode) == nil {
		return mode != ""
	}
	return false
}

// clip cuts s to at most limit bytes without splitting a character.
func clip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return strings.ToValidUTF8(s[:limit], "")
}

// cardText returns the text of a model card without its metadata block:
// the YAML between two lines of three hyphens at the start, which the repo
// answer already gives. Bytes that are not UTF-8 become U+FFFD, and line
// ends become "\n".
func cardText(body []byte) string {
	text := strings.ToValidUTF8(string(body), "\uFFFD")
	text = strings.TrimPrefix(text, "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	rest, found := strings.CutPrefix(text, "---\n")
	if !found {
		return text
	}
	if after, ok := strings.CutPrefix(rest, "---\n"); ok {
		return after
	}
	if end := strings.Index(rest, "\n---\n"); end >= 0 {
		return rest[end+len("\n---\n"):]
	}
	if strings.HasSuffix(rest, "\n---") {
		return ""
	}
	return text
}
