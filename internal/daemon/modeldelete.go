package daemon

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"

	"spork/internal/api"
	"spork/internal/api/apitypes"
	"spork/internal/config"
	"spork/internal/engine"
	"spork/internal/fleet"
	"spork/internal/models"
)

// deleteKeyBytes is the size of the key that signs the delete tokens.
const deleteKeyBytes = 32

// modelUsers is what the delete asks of the fleet. *fleet.Manager has these
// methods.
type modelUsers interface {
	// List returns the instances, also the ones that ended.
	List() []apitypes.Instance
	// InUse names every instance whose end the fleet has not confirmed.
	InUse() []fleet.Use
}

// modelDeleteDeps is what newModelDeleter needs.
type modelDeleteDeps struct {
	// Layout gives the config file, which names the managed models folder.
	Layout config.Layout
	// Library resolves a model ID to the model and its files.
	Library *modelLibrary
	// Fleet tells which models are in use.
	Fleet modelUsers
	// Downloading returns the folders of the downloads that have not ended:
	// queued, running, paused or failed, since a failed download keeps its
	// files for a retry. Nil means that this daemon runs no download. Spork
	// has no conversion yet, so there is no such check for a conversion.
	Downloading func(ctx context.Context) ([]string, error)
	// Rand gives the key of the tokens.
	Rand io.Reader
	// Delete holds the calls of the delete. The zero value is the real
	// system.
	Delete models.DeleteOptions
	// Logger takes the log of each delete.
	Logger *slog.Logger
}

// modelDeleter previews and runs the delete of a model of the managed
// models folder. It satisfies api.ModelDelete.
//
// A token binds a delete to its preview. It is an HMAC of the model ID and
// of the digest of the planned paths, under a key that lives as long as the
// daemon. The delete plans the paths again and refuses when the token does
// not fit the new plan, so it removes the list that the preview showed, or
// nothing. No state is kept between the two calls.
type modelDeleter struct {
	deps modelDeleteDeps
	key  []byte
	// mu lets one delete run at a time.
	mu sync.Mutex
}

var _ api.ModelDelete = (*modelDeleter)(nil)

// newModelDeleter returns the delete service with a new key for its tokens.
func newModelDeleter(deps modelDeleteDeps) (*modelDeleter, error) {
	key := make([]byte, deleteKeyBytes)
	if _, err := io.ReadFull(deps.Rand, key); err != nil {
		return nil, fmt.Errorf("make the key of the delete tokens: %w", err)
	}
	return &modelDeleter{deps: deps, key: key}, nil
}

// PreviewDelete lists every path that the delete of a model removes, with
// the size and a token. It changes nothing.
func (d *modelDeleter) PreviewDelete(ctx context.Context, id string) (apitypes.ModelDeletePreview, error) {
	entry, plan, err := d.plan(ctx, id)
	if err != nil {
		return apitypes.ModelDeletePreview{}, err
	}
	paths := make([]apitypes.ModelDeletePath, 0, len(plan.Entries))
	for _, e := range plan.Entries {
		paths = append(paths, apitypes.ModelDeletePath{Path: e.Path, Folder: e.Folder, SizeBytes: e.Size})
	}
	return apitypes.ModelDeletePreview{
		Model: id, Name: entry.Title, Root: plan.Root, Paths: paths, TotalBytes: plan.TotalBytes,
		Token: d.token(id, plan),
	}, nil
}

// DeleteModel plans the delete again, checks that the token belongs to the
// same plan, and removes the paths.
func (d *modelDeleter) DeleteModel(ctx context.Context, id, token string) (apitypes.ModelDeleteResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, plan, err := d.plan(ctx, id)
	if err != nil {
		return apitypes.ModelDeleteResult{}, err
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(d.token(id, plan))) != 1 {
		return apitypes.ModelDeleteResult{}, &models.Error{Code: apitypes.CodeModelDeleteStale,
			Message: "The files of this model changed since the preview, or the token belongs to another preview. Spork deleted nothing. Preview the delete again."}
	}
	// A download or a load may have started since the preview. The check is
	// made again here, under the lock, right before the first remove.
	if d.inUse(id) {
		return apitypes.ModelDeleteResult{}, inUseError()
	}
	res, err := models.Delete(ctx, plan, d.deps.Delete)
	if err != nil {
		d.deps.Logger.WarnContext(ctx, "a model delete stopped part way",
			"model", id, "deleted", len(res.Deleted), "remaining", len(res.Remaining), "error", errors.Unwrap(err))
		return apitypes.ModelDeleteResult{}, err
	}
	d.deps.Logger.InfoContext(ctx, "a model was deleted", "model", id, "paths", len(res.Deleted), "bytes", res.FreedBytes)
	return apitypes.ModelDeleteResult{Model: id, Deleted: res.Deleted, FreedBytes: res.FreedBytes}, nil
}

// plan finds the model, plans its delete in the managed folder that the
// config file names now, and refuses a model in use or under a download.
func (d *modelDeleter) plan(ctx context.Context, id string) (fleet.ModelEntry, *models.Plan, error) {
	entry, err := d.deps.Library.Resolve(ctx, id)
	if errors.Is(err, fleet.ErrModelNotFound) {
		return fleet.ModelEntry{}, nil, &models.Error{Code: apitypes.CodeModelNotFound,
			Message: fmt.Sprintf("Spork knows no model with the ID %q. Read the list of models again.", id)}
	}
	if err != nil {
		return fleet.ModelEntry{}, nil, fmt.Errorf("find the model %s: %w", id, err)
	}
	cfg, err := config.Load(d.deps.Layout.ConfigFile())
	if err != nil {
		return fleet.ModelEntry{}, nil, fmt.Errorf("read the config file: %w", err)
	}
	unit, err := d.unitOf(ctx, entry)
	if err != nil {
		return fleet.ModelEntry{}, nil, err
	}
	plan, err := models.PlanDelete(cfg.Models.Dir, unit)
	if err != nil {
		return fleet.ModelEntry{}, nil, err
	}
	list, err := d.deps.Library.List(ctx)
	if err != nil {
		return fleet.ModelEntry{}, nil, fmt.Errorf("list the models: %w", err)
	}
	if err := d.holdsAnother(ctx, id, plan, list); err != nil {
		return fleet.ModelEntry{}, nil, err
	}
	if d.inUse(id) {
		return fleet.ModelEntry{}, nil, inUseError()
	}
	if d.deps.Downloading != nil {
		folders, err := d.deps.Downloading(ctx)
		if err != nil {
			return fleet.ModelEntry{}, nil, fmt.Errorf("list the downloads: %w", err)
		}
		for _, dir := range folders {
			if plan.Touches(dir) {
				return fleet.ModelEntry{}, nil, &models.Error{Code: apitypes.CodeModelDownloading,
					Message: "A download writes to a folder of this model. Wait for the download to end, or cancel it, then delete the model."}
			}
		}
	}
	return entry, plan, nil
}

// inUseError is the refusal for a model that is loaded or loading.
func inUseError() error {
	return &models.Error{Code: apitypes.CodeModelInUse,
		Message: "This model is loaded, or its engine has not ended yet. Unload it on the Serve page, then delete it."}
}

// downloadFolders returns the folders of the downloads that have not ended.
// A failed download is listed too: it keeps its files for a retry.
func downloadFolders(list []apitypes.HubDownload) []string {
	var out []string
	for _, d := range list {
		switch d.State {
		case apitypes.HubDownloadQueued, apitypes.HubDownloadRunning,
			apitypes.HubDownloadPaused, apitypes.HubDownloadFailed:
			out = append(out, d.Folder)
		}
	}
	return out
}

// holdsAnother refuses a delete whose folder holds a file of another model
// of the library. Spork deletes one model at a time, so the other model
// must not go with it.
func (d *modelDeleter) holdsAnother(ctx context.Context, id string, plan *models.Plan, list []fleet.ModelEntry) error {
	for _, other := range list {
		if other.Ref.ID == id {
			continue
		}
		unit, err := d.unitOf(ctx, other)
		if err != nil {
			return fmt.Errorf("read the files of the model %s: %w", other.Ref.ID, err)
		}
		paths := unit.Files
		if unit.Dir != "" {
			paths = []string{unit.Dir}
		}
		for _, p := range paths {
			if plan.Holds(p) {
				return &models.Error{Code: apitypes.CodeModelHoldsAnother, Message: fmt.Sprintf(
					"This folder also holds another model: %s. Spork deletes one model at a time. Move the other model out of the folder, or delete it first.",
					other.Title)}
			}
		}
	}
	return nil
}

// inUse reports whether an instance of the model has not ended, or has an
// end that the fleet could not confirm.
func (d *modelDeleter) inUse(id string) bool {
	unended := map[string]bool{}
	for _, use := range d.deps.Fleet.InUse() {
		unended[use.InstanceID] = true
	}
	for _, in := range d.deps.Fleet.List() {
		if in.Model != id {
			continue
		}
		if unended[in.ID] || (in.State != apitypes.InstanceStopped && in.State != apitypes.InstanceFailed) {
			return true
		}
	}
	return false
}

// token returns the token of a plan of a model.
func (d *modelDeleter) token(id string, plan *models.Plan) string {
	mac := hmac.New(sha256.New, d.key)
	mac.Write([]byte(id))
	mac.Write([]byte{0})
	mac.Write([]byte(plan.Digest()))
	return hex.EncodeToString(mac.Sum(nil))
}

// unitOf returns the files of a model as the library ties them to it: the
// folder of a checkpoint, the files of a GGUF set, or the parts of a pack. A
// file that the library does not tie to the model, such as a projector
// beside a GGUF file, is not part of it.
func (d *modelDeleter) unitOf(ctx context.Context, e fleet.ModelEntry) (models.Unit, error) {
	switch e.Ref.Format {
	case engine.FormatSafetensors:
		return models.Unit{Dir: e.Ref.Path}, nil
	case engine.FormatGGUF:
		files := []string{e.Ref.Path}
		for _, f := range e.Ref.Extra {
			files = append(files, f.Path)
		}
		return models.Unit{Files: files}, nil
	case engine.FormatBasaltPack:
		info, err := d.deps.Library.readPack(ctx, e.Ref.Path)
		if err != nil {
			return models.Unit{}, fmt.Errorf("read the parts of the pack: %w", err)
		}
		files := []string{e.Ref.Path}
		for _, part := range info.Parts {
			if part.Present && part.Path != "" {
				files = append(files, part.Path)
			}
		}
		return models.Unit{Files: files}, nil
	}
	return models.Unit{}, fmt.Errorf("a model of the format %q has no files that Spork can delete", e.Ref.Format)
}
