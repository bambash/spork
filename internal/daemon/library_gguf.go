package daemon

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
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
func (l *modelLibrary) ggufRecord(ctx context.Context, path string, setBudget *int) record {
	if *setBudget < 0 {
		// Earlier reads of this scan went past the allowance. This read would
		// stat more names, so the file waits for the next scan.
		return record{partial: true}
	}
	info, err := l.readGGUF(ctx, path)
	if err == nil {
		// The reader stats every other file of the set, whatever the kind of
		// this file. Each costs one unit, and the reads after a negative
		// allowance wait.
		*setBudget -= len(laterFiles(path, info))
	}
	switch {
	case ctx.Err() != nil:
		return record{}
	case err != nil:
		return record{problem: "a GGUF file cannot be read, so it is left out", detail: err.Error(), reason: reasonUnreadable}
	case info.SplitNo > 0:
		// A later file holds only the split keys, so this test comes before
		// the test of the kind.
		l.log.DebugContext(ctx, "a later file of a split GGUF set is not a model of its own", "file", path)
		return record{}
	case info.Kind != gguf.KindModel && info.Kind != gguf.KindOther:
		l.log.DebugContext(ctx, "a GGUF file that is no model, such as a projector or an adapter, is left out",
			"file", path, "kind", string(info.Kind))
		return record{}
	case !info.Complete():
		set, ok := ggufSet(path, info, *setBudget)
		if !ok {
			return record{partial: true}
		}
		rec := ggufIncomplete(info)
		rec.set = set
		return rec
	}
	set, ok := ggufSet(path, info, *setBudget)
	if !ok {
		return record{partial: true}
	}
	if info.Kind == gguf.KindOther {
		entry := ggufOtherEntry(path, info)
		// The scan keeps the record, so this line comes once for each change of the file.
		l.log.InfoContext(ctx, "Spork does not know the type of a GGUF file, so it lists the file and never loads it",
			"file", path, "general_type", entry.GeneralType)
		return record{entry: entry, usable: true, set: set}
	}
	return record{entry: ggufEntry(path, info), usable: true, set: set}
}

// ggufOtherEntry returns the library entry of a GGUF file whose general.type
// Spork does not know. Its title is the file name: general.name often repeats
// the name of the model that the file belongs to, and a person who deletes
// must not take one for the other. It names no engine and has no fit facts.
func ggufOtherEntry(path string, info *gguf.Info) fleet.ModelEntry {
	base := filepath.Base(path)
	name := servedNameOr(ggufStem(base, info.SplitCount), "file")
	title := cleanTitle(base)
	if title == "" {
		title = name
	}
	generalType, _ := info.Metadata.Text("general.type")
	return fleet.ModelEntry{
		Ref: engine.ModelRef{
			ID: modelID(engine.FormatGGUF, name, path), Name: name,
			Format: engine.FormatGGUF, Path: path, Extra: ggufExtra(path, info),
		},
		Title: title, SizeBytes: info.DiskBytes,
		Kind: fleet.KindOther, GeneralType: cleanTitle(generalType),
	}
}

// ggufExtra returns the later files of the split set of path.
func ggufExtra(path string, info *gguf.Info) []engine.ModelFile {
	var extra []engine.ModelFile
	for _, f := range info.Files {
		if f.Path != path {
			extra = append(extra, engine.ModelFile{Role: engine.RoleSplit, Path: f.Path})
		}
	}
	return extra
}

// ggufIncomplete returns the record of a GGUF model that is not complete. It
// names the cause of the first file of the set that has one. The problem
// text of a file can hold a path, so it goes to detail, which only the log
// shows.
func ggufIncomplete(info *gguf.Info) record {
	want := max(1, info.SplitCount)
	if len(info.Files) != want {
		return record{problem: ggufMissingProblem, attrs: []any{"files", want, "found", len(info.Files)}, reason: reasonIncomplete}
	}
	for n, f := range info.Files {
		at := []any{"file", n + 1, "files", want, "name", filepath.Base(f.Path)}
		switch {
		case !f.Present:
			return record{problem: ggufMissingProblem, attrs: at, reason: reasonIncomplete}
		case f.Problem != "":
			return record{problem: ggufUnreadableProblem, detail: f.Problem, attrs: at, reason: reasonUnreadable}
		case f.DiskBytes < f.StatedBytes:
			return record{problem: ggufCutProblem, attrs: append(at, "disk_bytes", f.DiskBytes, "stated_bytes", f.StatedBytes), reason: reasonIncomplete}
		}
	}
	return record{problem: ggufMissingProblem, attrs: []any{"files", want}, reason: reasonIncomplete}
}

// laterFiles returns the files of the split set of path other than path.
func laterFiles(path string, info *gguf.Info) []gguf.File {
	var names []gguf.File
	for _, f := range info.Files {
		if f.Path != path {
			names = append(names, f)
		}
	}
	return names
}

// ggufSet returns the other files of the split set of path, with the stamps
// that the read saw. ok is false when the scan's allowance is negative after
// the read charged its later files: the set is then not complete for this
// scan, and the caller leaves the model out.
func ggufSet(path string, info *gguf.Info, setBudget int) (set []setFile, ok bool) {
	if setBudget < 0 {
		return nil, false
	}
	names := laterFiles(path, info)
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
	return fleet.ModelEntry{
		Engine: engine.LlamaCpp,
		Ref: engine.ModelRef{
			ID:            modelID(engine.FormatGGUF, name, path),
			Name:          name,
			Format:        engine.FormatGGUF,
			Path:          path,
			Extra:         ggufExtra(path, info),
			ContextLength: contextTokens(info.ContextLength),
		},
		Title:        title,
		SizeBytes:    info.DiskBytes,
		Fit:          ggufFit(info),
		Kind:         ggufKind(info),
		Architecture: validArchitectureOf(info.Architecture),
	}
}

// ggufKind returns the kind of a GGUF model. A file is a draft when its
// architecture is a draft head, and only then.
func ggufKind(info *gguf.Info) fleet.ModelKind {
	if info.Draft {
		return fleet.KindDraft
	}
	return fleet.KindModel
}

// ggufFit returns the fit facts of a GGUF model from the key-value pairs that
// the reader stored. A key that the reader skipped gives 0, which is unknown.
func ggufFit(info *gguf.Info) fit.Model {
	return fit.Model{
		Format:        string(engine.FormatGGUF),
		SizeBytes:     info.DiskBytes,
		OnDisk:        true,
		Quant:         info.Quant,
		ContextTokens: int64(contextTokens(info.ContextLength)),
		Geometry:      fit.GeometryFromGGUF(info.Architecture, info.Metadata),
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
