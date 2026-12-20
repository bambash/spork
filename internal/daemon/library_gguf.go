package daemon

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/models/gguf"
)

// ggufRecord reads a GGUF file. A model in one file, or the first file of a
// complete split set, is a model that llama.cpp can serve. A later file of a
// set, a projector and an adapter are no models of their own, and are left
// out without a warning.
func (l *modelLibrary) ggufRecord(ctx context.Context, path string) record {
	info, err := l.readGGUF(ctx, path)
	switch {
	case ctx.Err() != nil:
		return record{}
	case err != nil:
		return record{problem: "a GGUF file cannot be read, so it is left out", detail: err.Error()}
	case info.SplitNo > 0:
		// A later file holds only the split keys, so this test comes before
		// the test of the kind.
		l.log.DebugContext(ctx, "a later file of a split GGUF set is not a model of its own", "file", path)
		return record{}
	case info.Kind != gguf.KindModel:
		l.log.DebugContext(ctx, "a GGUF file that is no model, such as a projector or an adapter, is left out",
			"file", path, "kind", string(info.Kind))
		return record{}
	case !info.Complete():
		return record{problem: "a file of a split GGUF set is missing, so the model is left out"}
	}
	return record{entry: ggufEntry(path, info), usable: true}
}

// ggufEntry returns the model that a GGUF file gives. The served name comes
// from the file name without the number of the split file. The later files
// of a set go to Ref.Extra.
func ggufEntry(path string, info *gguf.Info) fleet.ModelEntry {
	stem := ggufStem(filepath.Base(path), info.SplitCount)
	name := servedNameOr(stem, "model")
	title := cleanTitle(info.Name)
	if title == "" {
		title = cleanTitle(stem)
	}
	if title == "" {
		title = name
	}
	if info.Quant != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(info.Quant)) {
		title += " " + info.Quant
	}
	var extra []engine.ModelFile
	for _, f := range info.Files {
		if f.Path != path {
			extra = append(extra, engine.ModelFile{Role: engine.RoleSplit, Path: f.Path})
		}
	}
	return fleet.ModelEntry{
		Engine: engine.LlamaCpp,
		Ref: engine.ModelRef{
			ID:            modelID(engine.FormatGGUF, name, path),
			Name:          name,
			Format:        engine.FormatGGUF,
			Path:          path,
			Extra:         extra,
			ContextLength: contextTokens(info.ContextLength),
		},
		Title:     title,
		SizeBytes: info.DiskBytes,
	}
}

// ggufStem returns the file name without its extension. For the first file
// of a split set it also drops the "-00001-of-0000N" that llama.cpp names
// the files of a set with, so the name of the model has no file number.
func ggufStem(name string, splitCount int) string {
	stem := name[:len(name)-len(filepath.Ext(name))]
	if splitCount > 1 {
		stem = strings.TrimSuffix(stem, fmt.Sprintf("-%05d-of-%05d", 1, splitCount))
	}
	return stem
}
