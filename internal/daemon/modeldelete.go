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
	"path/filepath"
	"slices"
	"sync"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fleet"
	hubclient "github.com/bambash/spork/internal/hub"
	"github.com/bambash/spork/internal/models"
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
	// ForgetDownload takes the ended downloads of a folder out of the
	// download list, after a delete removed the folder. Nil means that this
	// daemon runs no download. (*hub.Downloads).Forget is this call.
	ForgetDownload func(ctx context.Context, folder string) error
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

// planned is a delete plan with what the service found on the way.
type planned struct {
	entry fleet.ModelEntry
	plan  *models.Plan
	// record is the record of the download that the plan removes, or nil.
	record *hubclient.FolderRecord
	// others are the other models of the library that the plan removes:
	// the models of the same download.
	others []fleet.ModelEntry
	// ids are the IDs of every model that the plan removes, the model first.
	ids []string
}

// newModelDeleter returns the delete service with a new key for its tokens.
func newModelDeleter(deps modelDeleteDeps) (*modelDeleter, error) {
	key := make([]byte, deleteKeyBytes)
	if _, err := io.ReadFull(deps.Rand, key); err != nil {
		return nil, fmt.Errorf("make the key of the delete tokens: %w", err)
	}
	return &modelDeleter{deps: deps, key: key}, nil
}

// PreviewDelete lists every path that the delete of a model removes, with
// the size and a token. It says when the delete removes a download, and
// names the other models that go with it. It changes nothing.
func (d *modelDeleter) PreviewDelete(ctx context.Context, id string) (apitypes.ModelDeletePreview, error) {
	p, err := d.plan(ctx, id)
	if err != nil {
		return apitypes.ModelDeletePreview{}, err
	}
	paths := make([]apitypes.ModelDeletePath, 0, len(p.plan.Entries))
	for _, e := range p.plan.Entries {
		paths = append(paths, apitypes.ModelDeletePath{Path: e.Path, Folder: e.Folder, SizeBytes: e.Size})
	}
	others := make([]apitypes.ModelDeleteModel, 0, len(p.others))
	for _, o := range p.others {
		others = append(others, apitypes.ModelDeleteModel{ID: o.Ref.ID, Name: o.Title})
	}
	var download *apitypes.ModelDeleteDownload
	if p.record != nil {
		download = &apitypes.ModelDeleteDownload{
			Folder: p.plan.Download, Repo: p.record.Repo, Label: p.record.Label,
			Stays: append([]string{}, p.plan.Stays...), StaysCount: p.plan.StayCount,
		}
	}
	return apitypes.ModelDeletePreview{
		Model: id, Name: p.entry.Title, Root: p.plan.Root, Paths: paths, TotalBytes: p.plan.TotalBytes,
		Download: download, OtherModels: others, Token: d.token(id, p.plan),
	}, nil
}

// DeleteModel plans the delete again, checks that the token belongs to the
// same plan, and removes the paths. After a delete that removed the folder
// of a download, the download leaves the download list.
func (d *modelDeleter) DeleteModel(ctx context.Context, id, token string) (apitypes.ModelDeleteResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, err := d.plan(ctx, id)
	if err != nil {
		return apitypes.ModelDeleteResult{}, err
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(d.token(id, p.plan))) != 1 {
		return apitypes.ModelDeleteResult{}, &models.Error{Code: apitypes.CodeModelDeleteStale,
			Message: "The files of this model changed since the preview, or the token belongs to another preview. Spork deleted nothing. Preview the delete again."}
	}
	// A download or a load may have started since the preview. The check is
	// made again here, under the lock, right before the first remove.
	if d.anyInUse(p.ids) {
		return apitypes.ModelDeleteResult{}, inUseError()
	}
	res, err := models.Delete(ctx, p.plan, d.deps.Delete)
	if err != nil {
		d.deps.Logger.WarnContext(ctx, "a model delete stopped part way",
			"model", id, "deleted", len(res.Deleted), "remaining", len(res.Remaining), "error", errors.Unwrap(err))
		return apitypes.ModelDeleteResult{}, err
	}
	d.deps.Logger.InfoContext(ctx, "a model was deleted", "model", id, "paths", len(res.Deleted), "bytes", res.FreedBytes)
	if p.plan.Download != "" && p.plan.StayCount == 0 && d.deps.ForgetDownload != nil {
		if err := d.deps.ForgetDownload(ctx, p.plan.Download); err != nil {
			d.deps.Logger.WarnContext(ctx, "a deleted download stays in the download list", "model", id, "error", err)
		}
	}
	return apitypes.ModelDeleteResult{Model: id, Deleted: res.Deleted, FreedBytes: res.FreedBytes}, nil
}

// plan finds the model, plans its delete in the managed folder that the
// config file names now, and refuses a model in use or under a download.
// A model in a download folder whose record counts is planned with the
// whole download; see models.PlanDelete.
func (d *modelDeleter) plan(ctx context.Context, id string) (planned, error) {
	entry, err := d.deps.Library.ResolveAny(ctx, id)
	if errors.Is(err, fleet.ErrModelNotFound) {
		return planned{}, &models.Error{Code: apitypes.CodeModelNotFound,
			Message: fmt.Sprintf("Spork knows no model with the ID %q. Read the list of models again.", id)}
	}
	if err != nil {
		return planned{}, fmt.Errorf("find the model %s: %w", id, err)
	}
	cfg, err := config.Load(d.deps.Layout.ConfigFile())
	if err != nil {
		return planned{}, fmt.Errorf("read the config file: %w", err)
	}
	unit, err := d.unitOf(ctx, entry)
	if err != nil {
		return planned{}, err
	}
	record := attachDownload(cfg.Models.Dir, &unit)
	plan, err := models.PlanDelete(cfg.Models.Dir, unit)
	if err != nil {
		return planned{}, err
	}
	if plan.Download == "" {
		record = nil
	}
	list, err := d.deps.Library.ListAll(ctx)
	if err != nil {
		return planned{}, fmt.Errorf("list the models: %w", err)
	}
	others, err := d.holdsAnother(ctx, id, plan, list)
	if err != nil {
		return planned{}, err
	}
	ids := []string{id}
	for _, o := range others {
		ids = append(ids, o.Ref.ID)
	}
	if d.anyInUse(ids) {
		return planned{}, inUseError()
	}
	if d.deps.Downloading != nil {
		folders, err := d.deps.Downloading(ctx)
		if err != nil {
			return planned{}, fmt.Errorf("list the downloads: %w", err)
		}
		for _, dir := range folders {
			if plan.Touches(dir) {
				return planned{}, &models.Error{Code: apitypes.CodeModelDownloading,
					Message: "A download writes to a folder of this model. Wait for the download to end, or cancel it, then delete the model."}
			}
		}
	}
	return planned{entry: entry, plan: plan, record: record, others: others, ids: ids}, nil
}

// attachDownload ties the unit to the download folder that holds the
// model when the record of that folder counts; see hub.ReadFolderRecord.
// It returns the record. Otherwise it returns nil and leaves the unit as it
// is, and the delete removes the model's own files only.
func attachDownload(root string, unit *models.Unit) *hubclient.FolderRecord {
	dir := unit.Dir
	if dir == "" {
		if len(unit.Files) == 0 {
			return nil
		}
		dir = filepath.Dir(unit.Files[0])
	}
	rec, err := hubclient.ReadFolderRecord(root, dir)
	if err != nil {
		return nil
	}
	unit.Download = &models.Download{Dir: dir, Owned: rec.Owned}
	return &rec
}

// inUseError is the refusal for a model that is loaded or loading.
func inUseError() error {
	return &models.Error{Code: apitypes.CodeModelInUse,
		Message: "This model is loaded, or its engine has not ended yet. Unload it on the Models page, then delete it."}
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

// holdsAnother returns the other models of the library that the plan of a
// whole download removes: each one whose paths all lie in the plan. It
// refuses a plan that holds only some paths of another model, and any
// plan of a model's own files that holds a path of another model. Spork
// deletes one model at a time, except the models of one download.
func (d *modelDeleter) holdsAnother(ctx context.Context, id string, plan *models.Plan, list []fleet.ModelEntry) ([]fleet.ModelEntry, error) {
	var others []fleet.ModelEntry
	for _, other := range list {
		if other.Ref.ID == id {
			continue
		}
		unit, err := d.unitOf(ctx, other)
		if err != nil {
			return nil, fmt.Errorf("read the files of the model %s: %w", other.Ref.ID, err)
		}
		paths := unit.Files
		if unit.Dir != "" {
			paths = []string{unit.Dir}
		}
		held := 0
		for _, p := range paths {
			if plan.Holds(p) {
				held++
			}
		}
		switch {
		case held == 0:
		case plan.Owned && held == len(paths):
			others = append(others, other)
		default:
			return nil, &models.Error{Code: apitypes.CodeModelHoldsAnother, Message: fmt.Sprintf(
				"This folder also holds another model: %s. Spork deletes one model at a time. Move the other model out of the folder, or delete it first.",
				other.Title)}
		}
	}
	return others, nil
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

// anyInUse reports whether one of the models is in use.
func (d *modelDeleter) anyInUse(ids []string) bool {
	return slices.ContainsFunc(ids, d.inUse)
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
