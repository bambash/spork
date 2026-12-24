package api

import (
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// libraryOperations describes the routes of the model library: the delete of
// the files of a model, the space that the models take, and the items that the
// model list leaves out.
var libraryOperations = map[string]operation{
	"POST /api/v1/library/{id}/delete/preview": {
		id: "modelDeletePreview", summary: "List the files that deleting a model removes.",
		note: "The preview changes no file. It lists every path that the delete would remove, with its size, " +
			"and a token for the delete. When the delete removes a whole download, the preview says so and names " +
			"the other models that the delete goes with.",
		needs:   []string{modelDeleteFeature},
		answers: map[int]any{http.StatusOK: apitypes.ModelDeletePreview{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeModelNotFound},
			http.StatusConflict: {
				apitypes.CodeModelNotManaged, apitypes.CodeModelInUse, apitypes.CodeModelDownloading,
				apitypes.CodeModelPathLink, apitypes.CodeModelPathOutside, apitypes.CodeModelDeleteTooLarge,
				apitypes.CodeModelHoldsAnother,
			},
		},
	},
	"POST /api/v1/library/{id}/delete": {
		id: "modelDelete", summary: "Delete the files of a model.",
		note: "The delete removes the files of the model from the models folder for good. Spork keeps no copy. " +
			"When the preview names a download, the delete removes the whole download, with the models in " +
			"other_models of the preview. " +
			"The token comes from a preview of the model with the same files. Spork makes the tokens again at " +
			"each start, so a token from before a restart gets 409 model_delete_stale. When the files differ " +
			"from the preview, the answer is 409 model_delete_stale, and nothing is removed. A model that is " +
			"loaded, or whose engine has not ended yet, gets 409 model_in_use. A model that a download writes " +
			"to gets 409 model_downloading. In both cases nothing is removed. " +
			"When a delete stops part way, the answer is 500 model_delete_incomplete, and the field remaining " +
			"in its detail lists the paths that are still on the disk.",
		needs:   []string{modelDeleteFeature},
		body:    apitypes.ModelDeleteRequest{},
		answers: map[int]any{http.StatusOK: apitypes.ModelDeleteResult{}},
		errors: map[int][]string{
			http.StatusNotFound: {apitypes.CodeModelNotFound},
			http.StatusConflict: {
				apitypes.CodeModelNotManaged, apitypes.CodeModelInUse, apitypes.CodeModelDownloading,
				apitypes.CodeModelPathLink, apitypes.CodeModelPathOutside, apitypes.CodeModelDeleteTooLarge,
				apitypes.CodeModelHoldsAnother, apitypes.CodeModelDeleteStale,
			},
			http.StatusInternalServerError: {apitypes.CodeModelDeleteIncomplete},
		},
	},
	"GET /api/v1/library/storage": {
		id: "libraryStorage", summary: "Read the space that the models of each folder take.",
		note:    "The read changes nothing.",
		needs:   []string{modelStorageFeature},
		answers: map[int]any{http.StatusOK: apitypes.LibraryStorage{}},
	},
	"GET /api/v1/library/notes": {
		id: "libraryNotes", summary: "List the items of the model folders that the model list leaves out.",
		note:    "The read changes nothing. Each item has the reason that the model list leaves it out.",
		needs:   []string{modelNotesFeature},
		answers: map[int]any{http.StatusOK: apitypes.LibraryNotes{}},
	},
}
