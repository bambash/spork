package prep

import (
	"context"
	"errors"
)

// ErrSourceNotFound means that the library holds no model with the ID.
var ErrSourceNotFound = errors.New("prep: no such model")

// Source is a model that a job can convert.
type Source struct {
	// ModelID is the ID of the model in the library.
	ModelID string
	// Title is the name that the workbench shows.
	Title string
	// Kind is the kind of the source.
	Kind SourceKind
	// Path is the first GGUF file, or the checkpoint folder. It is absolute.
	Path string
	// Files lists every file of the model, absolute. For a GGUF set it holds
	// the shards and the projector. For a checkpoint it holds the files of the
	// folder.
	Files []string
	// Projector is the absolute path of the vision projector, or empty.
	Projector string
	// Bytes is the total size of Files.
	Bytes int64
	// Architecture is general.architecture of a GGUF, or model_type of a
	// checkpoint.
	Architecture string
	// Stamp identifies the state of the files when the library read them.
	Stamp string
}

// Sources lists the models that a job can convert. The daemon fills it from the
// library.
type Sources interface {
	// List returns the GGUF models and the checkpoints of the library.
	List(ctx context.Context) ([]Source, error)
	// Get returns the model with the ID. It wraps ErrSourceNotFound when there
	// is none.
	Get(ctx context.Context, modelID string) (Source, error)
}
