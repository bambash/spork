package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/store"
	"github.com/bambash/spork/internal/version"
)

// The saved options of the copies. The file is a cache: a person can delete
// it, and a damaged file costs one read of the options at the next start.
const (
	// savedOptionsName is the file in the cache folder.
	savedOptionsName = "engine-options.json"
	// savedOptionsVersion is the version of the file.
	savedOptionsVersion = 1
	// maxSavedCopies bounds the file. The oldest copy goes first.
	maxSavedCopies = 16
	// maxSavedOptionsBytes bounds the size of the file. A larger file is
	// ignored without being read, as a damaged file is.
	maxSavedOptionsBytes = 1 << 20
)

// capabilityFiler is an adapter that names the files which decide what its
// Capabilities read. Only vLLM has the method: its read takes half a minute,
// so its options are kept. Basalt and llama.cpp read their help at each
// start.
type capabilityFiler interface {
	CapabilityFiles(inst engine.Installation) []string
}

// capabilityRestorer is an adapter that checks saved capabilities before they
// are used. It gives what a fresh read gives for the saved option names, or
// false when a read is needed. The daemon never trusts the saved lists itself.
type capabilityRestorer interface {
	RestoreCapabilities(saved engine.Capabilities) (engine.Capabilities, bool)
}

// savedOptions is the content of the saved options file.
type savedOptions struct {
	Version int `json:"version"`
	// Program names the Spork program that read the options. See programID.
	Program string      `json:"program"`
	Copies  []savedCopy `json:"copies"`
}

// savedCopy is the options of one copy and the state of its files when they
// were read.
type savedCopy struct {
	Engine       engine.ID           `json:"engine"`
	Root         string              `json:"root"`
	Executable   string              `json:"executable"`
	Version      string              `json:"version"`
	Files        []savedFile         `json:"files"`
	Capabilities engine.Capabilities `json:"capabilities"`
}

// savedFile is the size and the change time of one file of a copy. The
// change time is in Unix nanoseconds.
type savedFile struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
}

// programID names the Spork program that reads the options: its version,
// and the size and the change time of its file, joined by ":". A development
// build shares its version with others, so the file tells them apart. It
// returns an empty text when the file cannot be read, and then no options are
// loaded or saved.
func programID(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s:%d:%d", version.Version, info.Size(), info.ModTime().UnixNano())
}

// statFiles returns the size and the change time of each path. It returns
// false when a path is not a regular file.
func statFiles(paths []string) ([]savedFile, bool) {
	out := make([]savedFile, 0, len(paths))
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			return nil, false
		}
		out = append(out, savedFile{Path: p, Size: info.Size(), ModTime: info.ModTime().UnixNano()})
	}
	return out, true
}

// capabilities returns what the copy can do. For an adapter that names its
// option files, it returns the saved options when no file changed since they
// were read. Otherwise it reads them, and it keeps them only when no file
// changed during the read. The bool reports whether the options were saved.
// Probe runs before this call in every search, so a copy that cannot run never
// reaches it. The caller holds mu: the saved state is read and written only
// under mu, so it needs no lock of its own.
func (f *foundInstalls) capabilities(ctx context.Context, adapter engine.Engine, inst engine.Installation) (engine.Capabilities, bool, error) {
	cf, ok := adapter.(capabilityFiler)
	if !ok || f.optionsFile == "" || f.program == "" {
		caps, err := adapter.Capabilities(ctx, inst)
		return caps, false, err
	}
	paths := cf.CapabilityFiles(inst)
	if len(paths) == 0 {
		caps, err := adapter.Capabilities(ctx, inst)
		return caps, false, err
	}
	before, ok := statFiles(paths)
	if ok {
		f.loadOptions()
		if caps, ok := f.savedCapabilities(adapter, inst, before); ok {
			return caps, true, nil
		}
	}
	caps, err := adapter.Capabilities(ctx, inst)
	if err != nil {
		return engine.Capabilities{}, false, err
	}
	// The files are looked at again after the read. A file that changed in the
	// read, or a record folder that appeared, means the options may be stale.
	again := cf.CapabilityFiles(inst)
	after, ok := statFiles(again)
	if ok && len(caps.Options) > 0 && slices.Equal(again, paths) && slices.Equal(before, after) {
		f.keepOptions(adapter.ID(), inst, after, caps)
	}
	return caps, false, nil
}

// savedCapabilities returns the saved options of the copy when the copy and
// every one of its files match the saved state, and the adapter restores them.
// The caller holds mu.
func (f *foundInstalls) savedCapabilities(adapter engine.Engine, inst engine.Installation, files []savedFile) (engine.Capabilities, bool) {
	r, ok := adapter.(capabilityRestorer)
	if !ok {
		return engine.Capabilities{}, false
	}
	for _, c := range f.saved {
		if c.Engine != adapter.ID() || !sameFolder(c.Root, inst.Root) {
			continue
		}
		if c.Executable != inst.Executable || c.Version != inst.Version || !slices.Equal(c.Files, files) {
			return engine.Capabilities{}, false
		}
		return r.RestoreCapabilities(c.Capabilities)
	}
	return engine.Capabilities{}, false
}

// loadOptions reads the saved options once. A missing file is normal. A file
// that is damaged, edited or from another program or version is ignored, and
// one debug line says why. The caller holds mu.
func (f *foundInstalls) loadOptions() {
	if f.optionsLoaded {
		return
	}
	f.optionsLoaded = true
	info, err := os.Stat(f.optionsFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return
	case err != nil:
		f.log.Debug("the saved options of the engine copies could not be read, so they are read again", "error", store.Cause(err))
		return
	case info.Size() > maxSavedOptionsBytes:
		f.log.Debug("the saved options of the engine copies are too large, so they are read again")
		return
	}
	var file savedOptions
	err = store.ReadJSON(f.optionsFile, &file)
	switch {
	case err != nil:
		f.log.Debug("the saved options of the engine copies could not be read, so they are read again", "error", store.Cause(err))
		return
	case file.Version != savedOptionsVersion || file.Program != f.program:
		f.log.Debug("the saved options of the engine copies belong to another program, so they are read again")
		return
	}
	var kept []savedCopy
	for _, c := range file.Copies {
		if validSavedCopy(c) {
			kept = append(kept, c)
		}
	}
	if len(kept) > maxSavedCopies {
		kept = kept[len(kept)-maxSavedCopies:]
	}
	f.saved = kept
}

// validSavedCopy reports whether a saved copy has the shape that a copy of
// the daemon has. The options are checked by the adapter when they are used
// (capabilityRestorer), not here.
func validSavedCopy(c savedCopy) bool {
	return c.Engine != "" && c.Root != "" && filepath.IsAbs(c.Root) && c.Executable != "" && len(c.Files) > 0
}

// keepOptions saves the options of a copy in place of any saved options of
// the same copy, and drops the oldest copy when there are more than
// maxSavedCopies. The caller holds mu.
func (f *foundInstalls) keepOptions(id engine.ID, inst engine.Installation, files []savedFile, caps engine.Capabilities) {
	next := slices.DeleteFunc(slices.Clone(f.saved), func(c savedCopy) bool {
		return c.Engine == id && sameFolder(c.Root, inst.Root)
	})
	next = append(next, savedCopy{
		Engine: id, Root: inst.Root, Executable: inst.Executable, Version: inst.Version,
		Files: files, Capabilities: caps,
	})
	if len(next) > maxSavedCopies {
		next = next[len(next)-maxSavedCopies:]
	}
	f.saved = next
	f.writeOptions()
}

// dropOptions removes the saved options of the copy in root, so the next
// search reads them again. A check of the copy calls it. The caller holds mu.
func (f *foundInstalls) dropOptions(id engine.ID, root string) {
	if f.optionsFile == "" || f.program == "" {
		return
	}
	f.loadOptions()
	next := slices.DeleteFunc(slices.Clone(f.saved), func(c savedCopy) bool {
		return c.Engine == id && sameFolder(c.Root, root)
	})
	if len(next) == len(f.saved) {
		return
	}
	f.saved = next
	f.writeOptions()
}

// writeOptions saves the options. A failed save is one warning: the options
// are read again at the next start. The caller holds mu.
func (f *foundInstalls) writeOptions() {
	err := store.WriteJSON(f.optionsFile, savedOptions{Version: savedOptionsVersion, Program: f.program, Copies: f.saved}, 0o600)
	if err != nil {
		f.log.Warn("the options of the engine copies could not be saved", "error", store.Cause(err))
	}
}
