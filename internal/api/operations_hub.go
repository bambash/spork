package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// hubOperations describes the routes of the Hugging Face Hub: the search, the
// repos and their cards, and the downloads of the files of a choice.
var hubOperations = map[string]operation{
	"GET /api/v1/hub/search": {
		id: "hubSearch", summary: "Search the Hugging Face Hub for repos.",
		note: "The daemon asks the Hub for at most 30 repos. The search sends no token. " +
			"token_present says whether Spork found a Hub token, which it sends when it reads a repo or a card. " +
			"The token is never in the answer. " +
			"Without format, the answer holds every format. Without sort, the order is downloads.",
		needs: []string{hubFeature},
		query: []Parameter{
			{Name: "q", Description: "The search text.", Type: "string"},
			{Name: "format", Description: "One of pack, gguf or safetensors. Empty means every format.", Type: "string"},
			{Name: "task", Description: "The task of the models, such as text-generation.", Type: "string"},
			{Name: "sort", Description: "One of downloads, likes, updated or trending. Empty means downloads.", Type: "string"},
		},
		answers: map[int]any{http.StatusOK: apitypes.HubSearchResponse{}},
		errors: map[int][]string{
			http.StatusBadRequest:      {apitypes.CodeInvalidRequest},
			http.StatusTooManyRequests: {apitypes.CodeHubRateLimited},
			http.StatusBadGateway: {
				apitypes.CodeHubOffline, apitypes.CodeHubAnswerTooLarge, apitypes.CodeHubBadAnswer,
			},
		},
	},
	"GET /api/v1/hub/repo": {
		id: "hubRepo", summary: "Read a repo of the Hub and its files, grouped into choices.",
		note: "The Hub answers 401 for a repo that does not exist, and the same answer comes for a private " +
			"repo, so both get 404 hub_not_found. A gated repo gets 403 hub_gated. " +
			"Without revision, the answer is the branch main. The daemon sends the saved Hub token " +
			"when one is saved, and the answer says only whether it does.",
		needs: []string{hubFeature},
		query: []Parameter{
			{Name: "repo", Description: "The repo ID: owner/name.", Type: "string", Required: true},
			{Name: "revision", Description: "A branch, a tag or a commit. Empty means main.", Type: "string"},
		},
		answers: map[int]any{http.StatusOK: apitypes.HubRepo{}},
		errors: map[int][]string{
			http.StatusBadRequest:      {apitypes.CodeInvalidRequest},
			http.StatusForbidden:       {apitypes.CodeHubGated},
			http.StatusNotFound:        {apitypes.CodeHubNotFound},
			http.StatusTooManyRequests: {apitypes.CodeHubRateLimited},
			http.StatusBadGateway: {
				apitypes.CodeHubOffline, apitypes.CodeHubAnswerTooLarge, apitypes.CodeHubBadAnswer,
			},
		},
	},
	"GET /api/v1/hub/card": {
		id: "hubCard", summary: "Read the model card of a repo at a revision.",
		note: "The card is the README.md of the repo without its metadata block. " +
			"A repo with no README.md gets a card with present set to false, not an error. " +
			"The Hub answers 401 or 403 for a repo that the daemon may not read, such as a private one, " +
			"and the card gets 403 hub_gated for it, not 404 as the repo route does.",
		needs: []string{hubFeature},
		query: []Parameter{
			{Name: "repo", Description: "The repo ID: owner/name.", Type: "string", Required: true},
			{Name: "revision", Description: "A branch, a tag or a commit. Empty means main.", Type: "string"},
		},
		answers: map[int]any{http.StatusOK: apitypes.HubCard{}},
		errors: map[int][]string{
			http.StatusBadRequest:      {apitypes.CodeInvalidRequest},
			http.StatusForbidden:       {apitypes.CodeHubGated},
			http.StatusTooManyRequests: {apitypes.CodeHubRateLimited},
			http.StatusBadGateway: {
				apitypes.CodeHubOffline, apitypes.CodeHubAnswerTooLarge, apitypes.CodeHubBadAnswer,
			},
		},
	},
	"GET /api/v1/hub/downloads": {
		id: "hubDownloads", summary: "List the downloads, in the order they were added.",
		needs:   []string{downloadsFeature},
		answers: map[int]any{http.StatusOK: apitypes.HubDownloadList{}},
	},
	"POST /api/v1/hub/downloads": {
		id: "hubDownloadAdd", summary: "Add a download of a choice of a repo.",
		note: "The route reads the repo from the Hub at once, checks the choice and the free space, " +
			"and then queues the download. The answer has the state queued. The files arrive later: " +
			"the downloads run in the background, one at a time, into the models folder, and each " +
			"change arrives as an event. The download keeps the commit that the revision named. " +
			"An answer of the Hub that names no commit gets 502 hub_bad_answer. " +
			"Without revision, the choice is read at the branch main.",
		needs:   []string{downloadsFeature},
		body:    apitypes.HubDownloadRequest{},
		answers: map[int]any{http.StatusAccepted: apitypes.HubDownload{}},
		errors: map[int][]string{
			http.StatusBadRequest: {apitypes.CodeInvalidRequest},
			http.StatusForbidden:  {apitypes.CodeHubGated},
			http.StatusNotFound: {
				apitypes.CodeHubNotFound, apitypes.CodeHubChoiceNotFound,
			},
			http.StatusConflict: {
				apitypes.CodeHubChoiceIncomplete, apitypes.CodeHubDownloadExists, apitypes.CodeHubQueueFull,
				apitypes.CodeHubNoModelsFolder, apitypes.CodeHubFolderRefused, apitypes.CodeHubNoSpace,
			},
			http.StatusTooManyRequests: {apitypes.CodeHubRateLimited},
			http.StatusBadGateway: {
				apitypes.CodeHubOffline, apitypes.CodeHubAnswerTooLarge, apitypes.CodeHubBadAnswer,
			},
		},
	},
	"POST /api/v1/hub/downloads/{id}/pause": {
		id: "hubDownloadPause", summary: "Pause a download that runs or waits.",
		needs:   []string{downloadsFeature},
		answers: map[int]any{http.StatusOK: apitypes.HubDownload{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeHubDownloadNotFound},
			http.StatusConflict: {apitypes.CodeHubDownloadState},
		},
	},
	"POST /api/v1/hub/downloads/{id}/resume": {
		id: "hubDownloadResume", summary: "Put a paused download back in the queue.",
		needs:   []string{downloadsFeature},
		answers: map[int]any{http.StatusOK: apitypes.HubDownload{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeHubDownloadNotFound},
			http.StatusConflict: {apitypes.CodeHubDownloadState},
		},
	},
	"POST /api/v1/hub/downloads/{id}/retry": {
		id: "hubDownloadRetry", summary: "Put a failed or cancelled download back in the queue.",
		note:    "The download goes on from the files that arrived.",
		needs:   []string{downloadsFeature},
		answers: map[int]any{http.StatusOK: apitypes.HubDownload{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeHubDownloadNotFound},
			http.StatusConflict: {apitypes.CodeHubDownloadState},
		},
	},
	"POST /api/v1/hub/downloads/{id}/cancel": {
		id: "hubDownloadCancel", summary: "Cancel a download.",
		note: "Without remove_files, or with it set to false, the files that arrived stay, and retry goes on " +
			"from them. With remove_files set to true, the route removes the folder of the download with " +
			"every file in it. The download is cancelled before its folder is removed. A folder that Spork " +
			"does not own stays, and the answer is 409 hub_folder_refused.",
		needs:        []string{downloadsFeature},
		body:         apitypes.HubDownloadCancelRequest{},
		bodyOptional: true,
		answers:      map[int]any{http.StatusOK: apitypes.HubDownload{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeHubDownloadNotFound},
			http.StatusConflict: {apitypes.CodeHubDownloadState, apitypes.CodeHubFolderRefused},
		},
	},
}
