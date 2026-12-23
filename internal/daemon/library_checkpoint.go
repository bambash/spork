package daemon

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/models/checkpoint"
)

const (
	// checkpointConfig is the file that marks a folder that may be a
	// checkpoint.
	checkpointConfig = "config.json"
	// maxCheckpointEntries is the most entries of a checkpoint folder that
	// folderStamp looks at. The checkpoint reader refuses a folder with more.
	maxCheckpointEntries = 4096
)

// isCheckpointCandidate reports whether dir may be a checkpoint: it holds a
// regular file config.json. The test costs one stat, so the scan gives only
// these folders to the checkpoint reader. The file may be a link, because the
// reader follows one too.
func isCheckpointCandidate(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, checkpointConfig))
	return err == nil && st.Mode().IsRegular()
}

// folderStamp returns the stamp of a checkpoint folder: the sizes of its JSON
// and safetensors files added up, the latest time of the folder, of those
// files and of its direct subfolders, and a digest of the name, size and
// time of each. The time of a folder changes when a file is added, removed
// or renamed, but not when a file grows in place, so the files count too. A
// subfolder counts by its own time, because the index can name shards in
// it. ok is false when the path is no folder now. A link to a folder is no
// folder.
func folderStamp(dir string) (stamp, bool) {
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return stamp{}, false
	}
	f, err := os.Open(dir)
	if err != nil {
		return stamp{}, false
	}
	defer f.Close()
	entries, err := f.ReadDir(maxCheckpointEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return stamp{}, false
	}
	// The digest must not depend on the order in which the system lists the
	// folder.
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	s := stamp{modTime: st.ModTime()}
	digest := fnv.New64a()
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		var info fs.FileInfo
		switch {
		case e.Type() == fs.ModeDir:
			if info, err = e.Info(); err != nil {
				continue
			}
		case strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".safetensors"):
			if info, err = os.Stat(filepath.Join(dir, e.Name())); err != nil || !info.Mode().IsRegular() {
				continue
			}
			s.size += info.Size()
		default:
			continue
		}
		if info.ModTime().After(s.modTime) {
			s.modTime = info.ModTime()
		}
		fmt.Fprintf(digest, "%s\x00%d\x00%d\n", e.Name(), info.Size(), info.ModTime().UnixNano())
	}
	s.digest = digest.Sum64()
	return s, true
}

// checkpointRecord reads a checkpoint folder. A folder with a config.json but
// no weights is no checkpoint, and is left out without a warning: many
// folders hold a config.json of another kind. A checkpoint with a weight file
// that is missing or cut short is left out with a warning.
func (l *modelLibrary) checkpointRecord(ctx context.Context, dir string) record {
	info, err := l.readCheckpoint(ctx, dir)
	switch {
	case ctx.Err() != nil:
		return record{}
	case errors.Is(err, checkpoint.ErrNotCheckpoint):
		l.log.DebugContext(ctx, "a folder with a config.json is not a safetensors checkpoint", "folder", dir, "reason", err.Error())
		return record{}
	case err != nil:
		return record{problem: "a checkpoint folder cannot be read, so it is left out", detail: err.Error(), reason: reasonUnreadable}
	case !info.Complete():
		return record{problem: "a weight file of a checkpoint is missing or cut short, so the checkpoint is left out", reason: reasonIncomplete}
	}
	return record{entry: checkpointEntry(dir, info), usable: true}
}

// checkpointEntry returns the model that a checkpoint folder gives. The
// served name and the title come from the name of the folder: config.json
// names the architecture, not the model.
func checkpointEntry(dir string, info *checkpoint.Info) fleet.ModelEntry {
	base := filepath.Base(dir)
	name := servedNameOr(base, "model")
	title := cleanTitle(base)
	if title == "" {
		title = name
	}
	return fleet.ModelEntry{
		Engine: engine.VLLM,
		Ref: engine.ModelRef{
			ID:            modelID(engine.FormatSafetensors, name, dir),
			Name:          name,
			Format:        engine.FormatSafetensors,
			Path:          dir,
			ContextLength: contextTokens(info.ContextLength),
			Vision:        info.HasVision,
		},
		Title:        title,
		SizeBytes:    info.DiskBytes,
		Fit:          checkpointFit(info),
		Kind:         checkpointKind(info),
		Architecture: checkpointArchitecture(info),
	}
}

// checkpointArchitecture returns the one architecture that config.json names,
// or empty when it names none, or more than one.
func checkpointArchitecture(info *checkpoint.Info) string {
	if len(info.Architectures) != 1 {
		return ""
	}
	return validArchitectureOf(info.Architectures[0])
}

// checkpointKind returns the kind of a checkpoint. A folder is a draft only
// when every architecture that config.json names is a draft class.
func checkpointKind(info *checkpoint.Info) fleet.ModelKind {
	if info.Draft {
		return fleet.KindDraft
	}
	return fleet.KindModel
}

// checkpointFit returns the fit facts of a checkpoint from the values of its
// config.json that the reader stored. The quantization stays empty: vLLM does
// not use it.
func checkpointFit(info *checkpoint.Info) fit.Model {
	ctx := int64(contextTokens(info.ContextLength))
	if positionScaled(info.Config) {
		// The engine can serve more tokens than the stated length when the
		// positions are scaled, so the stated length is no bound. Unknown is
		// the safe answer.
		ctx = 0
	}
	return fit.Model{
		Format:        string(engine.FormatSafetensors),
		SizeBytes:     info.DiskBytes,
		OnDisk:        true,
		ContextTokens: ctx,
		Geometry:      configGeometry(info.Config),
	}
}

// positionScaled reports whether config.json scales the positions of the
// model by a factor above 1, at the top level or in text_config, under
// either of the two keys that writers use for the position encoding. A
// factor that is absent, not a number, or 1 or less does not scale.
func positionScaled(cfg checkpoint.Values) bool {
	keys := []string{
		"rope_scaling.factor",
		"rope_parameters.factor",
		"text_config.rope_scaling.factor",
		"text_config.rope_parameters.factor",
	}
	for _, key := range keys {
		if f, ok := cfg.Float(key); ok && f > 1 {
			return true
		}
	}
	return false
}

// textConfigPrefix is the key prefix of the values of a multimodal model's
// text model, in config.json.
const textConfigPrefix = "text_config."

// configGeometry returns the cache shape of a checkpoint. A multimodal model
// keeps the shape in its text_config object, so when the top level gives no
// layer count, the keys of that object are read instead, with their prefix
// removed.
func configGeometry(cfg checkpoint.Values) fit.Geometry {
	g := fit.GeometryFromConfig(cfg)
	if g.Layers != 0 {
		return g
	}
	text := make(map[string]any)
	for k, v := range cfg {
		if rest, ok := strings.CutPrefix(k, textConfigPrefix); ok {
			text[rest] = v
		}
	}
	return fit.GeometryFromConfig(text)
}

// checkpointFolders returns the paths of the candidates that are checkpoint
// folders.
func checkpointFolders(cs []candidate) []string {
	var dirs []string
	for _, c := range cs {
		if c.format == engine.FormatSafetensors {
			dirs = append(dirs, c.path)
		}
	}
	return dirs
}

// insideAny reports whether path lies below one of the folders. The scan
// builds every path from its model folders with filepath.Join, so a test of
// the prefix is enough.
func insideAny(path string, dirs []string) bool {
	for _, dir := range dirs {
		if strings.HasPrefix(path, dir+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
