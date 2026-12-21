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

// The problems of a GGUF model that is left out. They go to the daemon log
// only, and hold no path.
const (
	ggufMissingProblem    = "a file of a split GGUF set is missing, so the model is left out"
	ggufUnreadableProblem = "a file of a split GGUF set cannot be read, so the model is left out"
	ggufCutProblem        = "a GGUF file is cut short, so the model is left out"
)

// ggufRecord reads a GGUF file. A model in one file, or the first file of a
// complete split set, is a model that llama.cpp can serve. A later file of a
// set, a projector and an adapter are no models of their own, and are left
// out without a warning.
func (l *modelLibrary) ggufRecord(ctx context.Context, path string, budget *int) record {
	if *budget < 0 {
		// Earlier files of this scan spent the budget on later files of their
		// sets. The reader stats the later files of this set too, so the file
		// waits for the next scan.
		return record{partial: true}
	}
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
		set, ok := ggufSet(path, info, budget)
		if !ok {
			return record{partial: true}
		}
		rec := ggufIncomplete(info)
		rec.set = set
		return rec
	}
	set, ok := ggufSet(path, info, budget)
	if !ok {
		return record{partial: true}
	}
	return record{entry: ggufEntry(path, info), usable: true, set: set}
}

// ggufIncomplete returns the record of a GGUF model that is not complete. It
// names the cause of the first file of the set that has one. The problem
// text of a file can hold a path, so it goes to detail, which only the log
// shows.
func ggufIncomplete(info *gguf.Info) record {
	want := max(1, info.SplitCount)
	if len(info.Files) != want {
		return record{problem: ggufMissingProblem, attrs: []any{"files", want, "found", len(info.Files)}}
	}
	for n, f := range info.Files {
		at := []any{"file", n + 1, "files", want, "name", filepath.Base(f.Path)}
		switch {
		case !f.Present:
			return record{problem: ggufMissingProblem, attrs: at}
		case f.Problem != "":
			return record{problem: ggufUnreadableProblem, detail: f.Problem, attrs: at}
		case f.DiskBytes < f.StatedBytes:
			return record{problem: ggufCutProblem, attrs: append(at, "disk_bytes", f.DiskBytes, "stated_bytes", f.StatedBytes)}
		}
	}
	return record{problem: ggufMissingProblem, attrs: []any{"files", want}}
}

// ggufSet returns the other files of the split set of path, with the stamps
// that the read saw. Each later file, present or not, spends one unit of
// budget, so a file that states many names cannot make the scan check more
// files than its budget allows. ok is false when the budget ran out: the set
// is then not complete for this scan, and the caller leaves the model out.
// The budget may go below zero, which stops the reads of the rest of the scan.
func ggufSet(path string, info *gguf.Info, budget *int) (set []setFile, ok bool) {
	var names []gguf.File
	for _, f := range info.Files {
		if f.Path != path {
			names = append(names, f)
		}
	}
	*budget -= len(names)
	if *budget < 0 {
		return nil, false
	}
	set = make([]setFile, 0, len(names))
	for _, f := range names {
		sf := setFile{path: f.Path, present: f.Present}
		if f.Present {
			// The reader took this size and time from one stat, before it
			// opened the file.
			sf.stamp = stamp{size: f.DiskBytes, modTime: f.ModTime}
		}
		set = append(set, sf)
	}
	return set, true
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
