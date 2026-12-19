package apitypes

// ModelDeletePath is one path that the delete of a model removes.
type ModelDeletePath struct {
	// Path is the full path on this machine.
	Path string `json:"path"`
	// Folder says that the path is a folder. Spork removes a folder after
	// everything in it.
	Folder bool `json:"folder"`
	// SizeBytes is the size of a file, and 0 for a folder.
	SizeBytes int64 `json:"size_bytes"`
}

// ModelDeletePreview is the answer of POST
// /api/v1/library/{id}/delete/preview. The preview changes nothing.
type ModelDeletePreview struct {
	// Model is the ID of the model.
	Model string `json:"model"`
	// Name is the name of the model that people read.
	Name string `json:"name"`
	// Root is the managed models folder: models.dir of the config file.
	Root string `json:"root"`
	// Paths are every file and folder that the delete removes, sorted by
	// path. Nothing else is removed, except a folder above the model that
	// the delete leaves empty.
	Paths []ModelDeletePath `json:"paths"`
	// TotalBytes is the size of the files.
	TotalBytes int64 `json:"total_bytes"`
	// Download is the download that the delete removes whole, or null when
	// the delete removes the model's own files only.
	Download *ModelDeleteDownload `json:"download" tstype:"ModelDeleteDownload | null,required"`
	// OtherModels are the other models of the library whose files the
	// delete removes too: the models of the same download. It is empty for
	// most deletes.
	OtherModels []ModelDeleteModel `json:"other_models"`
	// Token binds the delete to this list. POST /api/v1/library/{id}/delete
	// needs it, and refuses it when the list has changed.
	Token string `json:"token"`
}

// ModelDeleteDownload is a download that Spork made and that a delete
// removes: every file that its record names, the record, and the folder
// when it holds nothing else.
type ModelDeleteDownload struct {
	// Folder is the folder of the download, directly inside the managed
	// models folder.
	Folder string `json:"folder"`
	// Repo is the repo ID of the download: owner/name.
	Repo string `json:"repo"`
	// Label names the choice of the download, such as "Q4_K_M", or its kind
	// for a checkpoint.
	Label string `json:"label"`
	// Stays are paths in the folder that the download does not own, sorted,
	// at most 50. The delete leaves them, and so the folder stays. The token
	// does not cover this list: Spork never removes an entry that stays.
	Stays []string `json:"stays"`
	// StaysCount is the number of paths that stay, also beyond the ones that
	// Stays lists.
	StaysCount int `json:"stays_count"`
}

// ModelDeleteModel names a model that a delete removes.
type ModelDeleteModel struct {
	// ID is the ID of the model.
	ID string `json:"id"`
	// Name is the name of the model that people read.
	Name string `json:"name"`
}

// ModelDeleteRequest is the body of POST /api/v1/library/{id}/delete.
type ModelDeleteRequest struct {
	// Token is the token of the preview.
	Token string `json:"token"`
}

// ModelDeleteResult is the answer of a delete that removed every path.
type ModelDeleteResult struct {
	// Model is the ID of the model.
	Model string `json:"model"`
	// Deleted are the paths that are gone.
	Deleted []string `json:"deleted"`
	// FreedBytes is the size of the files that Spork removed.
	FreedBytes int64 `json:"freed_bytes"`
}

// The codes of the delete routes, beside CodeModelNotFound (404). A delete
// is final: Spork keeps no copy and has no undo.
const (
	// CodeModelNotManaged: the model is not in the managed models folder,
	// or no managed folder is set. Spork only reads the other folders. The
	// status is 409.
	CodeModelNotManaged = "model_not_managed"
	// CodeModelInUse: an instance of the model has not ended. The status is
	// 409.
	CodeModelInUse = "model_in_use"
	// CodeModelDownloading: a download writes to a folder of the model. The
	// status is 409.
	CodeModelDownloading = "model_downloading"
	// CodeModelPathLink: a path of the model, a path inside its folder, or a
	// folder between the managed folder and a path, is a link or another
	// reparse point. The status is 409.
	CodeModelPathLink = "model_path_link"
	// CodeModelPathOutside: a path of the model leads out of the managed
	// models folder, or is that folder itself. The status is 409.
	CodeModelPathOutside = "model_path_outside"
	// CodeModelDeleteStale: the paths of the model changed since the
	// preview, or the token belongs to no preview of this model. Nothing
	// was deleted. The status is 409.
	CodeModelDeleteStale = "model_delete_stale"
	// CodeModelDeleteTooLarge: the model has more files and folders than
	// one delete lists. The status is 409.
	CodeModelDeleteTooLarge = "model_delete_too_large"
	// CodeModelHoldsAnother: a folder of the model also holds a file of
	// another model of the library. Spork deletes one model at a time. The
	// status is 409.
	CodeModelHoldsAnother = "model_holds_another"
	// CodeModelDeleteIncomplete: the delete stopped part way. The paths that
	// it removed stay removed. The detail lists the paths that are still on
	// the disk under ModelDeleteDetailRemaining. The status is 500.
	CodeModelDeleteIncomplete = "model_delete_incomplete"
)

// ModelDeleteDetailRemaining is the key of the detail of
// CodeModelDeleteIncomplete: a list of full paths.
const ModelDeleteDetailRemaining = "remaining"
