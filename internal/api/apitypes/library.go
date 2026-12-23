package apitypes

import "time"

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

// LibraryStorage is the answer of GET /api/v1/library/storage: the space
// that the models of each model folder take on the disk. The route reads
// sizes only and changes nothing.
type LibraryStorage struct {
	// Folders are the model folders: the main models folder first, then the
	// other folders in the order of the settings.
	Folders []StorageFolder `json:"folders"`
	// Duplicates are the groups of models that Spork downloaded from the
	// same repo into two or more folders of the main models folder, such as
	// two quantisations of one model. Spork compares only its own downloads,
	// and it reads no model file to find a copy.
	Duplicates []StorageDuplicate `json:"duplicates"`
	// Partial says that the measure stopped at its limit of 200,000 files or
	// 3 seconds, so some sizes are lower bounds. Each such model has Partial
	// set.
	Partial bool `json:"partial"`
	// MeasuredAt is when Spork measured the folders. The daemon answers with
	// the same measure for 30 seconds, while the folders and the list of
	// models stay the same. The last use is read at each call.
	MeasuredAt time.Time `json:"measured_at"`
}

// StorageFolder is one model folder in the storage view.
type StorageFolder struct {
	// Path is the folder as the settings name it, cleaned.
	Path string `json:"path"`
	// Managed says that the folder is the main models folder, where Spork
	// downloads and deletes. Spork only reads the other folders.
	Managed bool `json:"managed"`
	// ModelBytes is the space on disk of the models of the folder.
	ModelBytes int64 `json:"model_bytes"`
	// FreeBytes is the free space of the disk of the folder for this user.
	// It is null when the system does not say.
	FreeBytes *int64 `json:"free_bytes" tstype:"number | null,required"`
	// TotalBytes is the size of that disk for this user. It is null when the
	// system does not say.
	TotalBytes *int64 `json:"total_bytes" tstype:"number | null,required"`
	// Models are the models of the folder, the largest first.
	Models []StorageModel `json:"models"`
}

// StorageModel is one model in the storage view.
type StorageModel struct {
	// ID is the ID of the model.
	ID string `json:"id"`
	// Name is the name of the model that people read.
	Name string `json:"name"`
	// Format is the file format of the model, such as "gguf".
	Format string `json:"format"`
	// Engine is the ID of the engine that serves the model.
	Engine string `json:"engine"`
	// Path is the model file, the first file of a set, or the folder of a
	// checkpoint.
	Path string `json:"path"`
	// SizeBytes is the space on disk of the files of the model, as Windows
	// counts it for a compressed or a sparse file. For a Basalt pack it is
	// the size that the header of the pack gives, so the route opens no
	// model file.
	SizeBytes int64 `json:"size_bytes"`
	// Partial says that the measure stopped at its limit before it counted
	// every file of the model, so SizeBytes is a lower bound.
	Partial bool `json:"partial"`
	// Deletable says that the model lies in the main models folder, so the
	// delete routes take it. They can still refuse it, for example while it
	// is loaded.
	Deletable bool `json:"deletable"`
	// LastUsedAt is the last use of the model: when an instance of it became
	// ready, its last request, or its end. It is null when Spork has no
	// record of a use.
	LastUsedAt *time.Time `json:"last_used_at" tstype:"string /* RFC 3339 */ | null,required"`
}

// StorageDuplicate is a group of models that Spork downloaded from one repo
// into two or more folders.
type StorageDuplicate struct {
	// Repo is the repo ID that the download records name: owner/name.
	Repo string `json:"repo"`
	// Models are the IDs of the models of the group, sorted.
	Models []string `json:"models"`
	// TotalBytes is the space on disk of the models of the group.
	TotalBytes int64 `json:"total_bytes"`
}

// LibraryNotes is the answer of GET /api/v1/library/notes: what a person
// should know of the files of the model folders that the model list does not
// show. The route scans the model folders as a list of the models does, and
// changes nothing.
type LibraryNotes struct {
	// Unlisted are the items of the model folders that the list leaves out,
	// at most MaxUnlisted. Never null.
	Unlisted []UnlistedEntry `json:"unlisted"`
	// UnlistedCount is the number of all of them.
	UnlistedCount int `json:"unlisted_count"`
	// Counts is the number of all of them for each reason, so a reason that
	// occurs only after the cut of Unlisted is counted too. Never null.
	Counts map[UnlistedReason]int `json:"counts"`
	// SlowFolders are the model folders that are on a Windows drive under
	// WSL2, as the settings name them. A load from such a folder is slow.
	// Never null.
	SlowFolders []string `json:"slow_folders"`
	// SlowUnknown is true when Spork cannot tell whether a model folder is on a
	// Windows drive, because it cannot read the mount table under WSL2. It is
	// read in the process only: it is not on the wire, so the answer of the
	// route is the same as before.
	SlowUnknown bool `json:"-"`
}

// MaxUnlisted is the most items that LibraryNotes names.
const MaxUnlisted = 50

// UnlistedEntry is one item of a model folder that the model list leaves out.
type UnlistedEntry struct {
	// Folder is the model folder that holds the item, as the settings name
	// it, cleaned.
	Folder string `json:"folder"`
	// Name is the path of the item inside Folder, with "/" between the names
	// of the folders. It is at most 200 characters. It is for people, not for
	// a program.
	Name string `json:"name"`
	// Reason says why the list leaves the item out.
	Reason UnlistedReason `json:"reason"`
}

// UnlistedReason says why the model list leaves out an item of a model
// folder. It is a closed list: a client that gets a value it does not know
// must show the item with a general text, and must not fail.
type UnlistedReason string

const (
	// UnlistedLink is a symbolic link. Spork does not follow it (D1575).
	UnlistedLink UnlistedReason = "link"
	// UnlistedRedirect is a junction, or an item that a cloud drive manages.
	UnlistedRedirect UnlistedReason = "redirect"
	// UnlistedChanging is a file that a program still writes, or a file with
	// a problem that changed a moment ago.
	UnlistedChanging UnlistedReason = "changing"
	// UnlistedIncomplete is a model whose part is missing or cut short.
	UnlistedIncomplete UnlistedReason = "incomplete"
	// UnlistedUnreadable is a model that Spork cannot read, such as a damaged
	// file or a file of a version that Spork does not know.
	UnlistedUnreadable UnlistedReason = "unreadable"
)
