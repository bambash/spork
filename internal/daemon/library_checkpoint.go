package daemon

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"spork/internal/engine"
	"spork/internal/fleet"
	"spork/internal/models/checkpoint"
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
// and safetensors files added up, and the latest time of the folder and of
// those files. The time of a folder changes when a file is added, removed or
// renamed, but not when a file grows in place, so the files count too. ok is
// false when the path is no folder now. A link to a folder is no folder.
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
	s := stamp{modTime: st.ModTime()}
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if !strings.HasSuffix(name, ".json") && !strings.HasSuffix(name, ".safetensors") {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, e.Name()))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		s.size += info.Size()
		if info.ModTime().After(s.modTime) {
			s.modTime = info.ModTime()
		}
	}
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
		return record{problem: "a checkpoint folder cannot be read, so it is left out", detail: err.Error()}
	case !info.Complete():
		return record{problem: "a weight file of a checkpoint is missing or cut short, so the checkpoint is left out"}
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
		Title:     title,
		SizeBytes: info.DiskBytes,
	}
}
