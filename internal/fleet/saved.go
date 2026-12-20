package fleet

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/store"
)

const (
	// savedSettingsFile is the name of the file of the saved launch settings
	// in the state folder.
	savedSettingsFile = "model-settings.json"
	// savedSettingsVersion is the version of the form of that file. A file
	// with another version is not read.
	savedSettingsVersion = 1
	// savedSettingsMax is the most models whose settings the file keeps.
	// The model whose settings changed longest ago leaves first.
	savedSettingsMax = 512
	// savedSettingsMaxBytes limits the file when it is read and when it is
	// written.
	savedSettingsMaxBytes = 1 << 20
)

// savedEntry is the saved launch settings of one model.
type savedEntry struct {
	// Options are the values by option name, as they were saved.
	Options engine.Options `json:"options"`
	// Changed is when they were saved, in UTC.
	Changed time.Time `json:"changed"`
	// IgnoreProposal says that the owner ignores the launch settings that
	// Spork proposes for the model. An entry can hold it with no options.
	IgnoreProposal bool `json:"ignore_proposal,omitempty"`
}

// savedFile is the content of the file.
type savedFile struct {
	Version int                   `json:"version"`
	Models  map[string]savedEntry `json:"models"`
}

// savedSettings keeps the launch settings that were saved for each model,
// in a file of the state folder that only the owner can read. A start that
// names no settings uses them: see launchOptions.
//
// An edited file can cause nothing that a start with settings could not
// cause: a start sends a saved value only when the schema of the engine
// takes its key and its value, and it checks the plan as every start does.
// It is safe for use by several goroutines.
type savedSettings struct {
	path string
	now  func() time.Time
	log  *slog.Logger
	// write writes the file. It is store.WriteFileAtomic, and a test replaces
	// it to hold a write.
	write func(path string, data []byte, perm os.FileMode) error

	// writeMu serializes the changes. A change holds it for all of its steps,
	// the write of the file included, so two changes never interleave. No
	// reader takes it.
	writeMu sync.Mutex
	// mu guards models. It is held only for a copy or a swap of the map, and
	// never while the file is written: a start and the model list read the
	// saved settings, so a slow disk must not make them wait.
	mu     sync.RWMutex
	models map[string]savedEntry
}

// openSavedSettings reads the file at path. A missing file gives no saved
// settings. A file that cannot be read, is larger than 1 MiB, is not JSON
// or has another version is logged, Spork starts with no saved settings,
// and the next save replaces the file. An entry with no model ID, with
// neither options nor an ignored proposal, or with options over the limits
// of a start is dropped, and so is
// every entry beyond savedSettingsMax, the oldest first; the log gives the
// number. An entry whose key or value the engine does not take is kept: a
// start leaves that value out, and the settings route reports it.
func openSavedSettings(path string, now func() time.Time, log *slog.Logger) *savedSettings {
	s := &savedSettings{path: path, now: now, log: log, write: store.WriteFileAtomic, models: make(map[string]savedEntry)}
	var f savedFile
	if err := readSavedFile(path, &f); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Warn("the saved launch settings cannot be read, so Spork starts with none; the next save replaces the file",
				"file", path, "error", err.Error())
		}
		return s
	}
	dropped := 0
	for id, entry := range f.Models {
		if id == "" || (len(entry.Options) == 0 && !entry.IgnoreProposal) || checkLimits(entry.Options) != nil {
			dropped++
			continue
		}
		s.models[id] = entry
	}
	for len(s.models) > savedSettingsMax {
		delete(s.models, oldestSaved(s.models, ""))
		dropped++
	}
	if dropped > 0 {
		log.Warn("the saved launch settings hold entries that Spork does not use", "file", path, "dropped", dropped)
	}
	return s
}

// get returns a copy of the saved settings of the model, or nil when none
// are saved.
func (s *savedSettings) get(modelID string) engine.Options {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.models[modelID]
	if !ok {
		return nil
	}
	return entry.Options.Clone()
}

// set replaces the saved settings of the model and writes the file. No
// options remove the entry of the model, with the choice about the
// proposal. Options keep that choice. The caller has checked the options
// with checkLimits. See change for the limits of the file and the write.
func (s *savedSettings) set(modelID string, options engine.Options) error {
	return s.change(modelID, func(entry savedEntry) (savedEntry, bool) {
		if len(options) == 0 {
			return savedEntry{}, false
		}
		entry.Options = options.Clone()
		return entry, true
	})
}

// setIgnored records whether the owner ignores the proposed launch settings
// of the model, and writes the file. The saved options stay.
func (s *savedSettings) setIgnored(modelID string, ignored bool) error {
	return s.change(modelID, func(entry savedEntry) (savedEntry, bool) {
		entry.IgnoreProposal = ignored
		return entry, len(entry.Options) > 0 || ignored
	})
}

// proposalIgnored reports whether the owner ignores the proposed launch
// settings of the model.
func (s *savedSettings) proposalIgnored(modelID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.models[modelID].IgnoreProposal
}

// change gives edit the entry of the model, or the zero entry when there is
// none. It keeps the entry that edit returns, or removes the entry when
// edit returns false, and writes the file. When the file would hold more
// than savedSettingsMax models, or more than savedSettingsMaxBytes, the
// entries of the other models that changed longest ago leave first. When
// the write fails, nothing changes and the error comes back. The new map is
// built first and swapped in only after the write has succeeded, so a
// reader sees the old entries or the new ones.
func (s *savedSettings) change(modelID string, edit func(savedEntry) (savedEntry, bool)) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.RLock()
	next := maps.Clone(s.models)
	s.mu.RUnlock()
	if entry, keep := edit(next[modelID]); keep {
		entry.Changed = s.now().UTC()
		next[modelID] = entry
	} else {
		delete(next, modelID)
	}
	for len(next) > savedSettingsMax {
		delete(next, oldestSaved(next, modelID))
	}
	data, err := encodeSaved(next)
	for err == nil && len(data) > savedSettingsMaxBytes && len(next) > 1 {
		delete(next, oldestSaved(next, modelID))
		data, err = encodeSaved(next)
	}
	if err != nil {
		return fmt.Errorf("encode the saved launch settings: %w", err)
	}
	if len(data) > savedSettingsMaxBytes {
		return fmt.Errorf("save the launch settings: the settings of one model are larger than %d bytes", savedSettingsMaxBytes)
	}
	if err := s.write(s.path, data, 0o600); err != nil {
		return fmt.Errorf("write the saved launch settings: %w", err)
	}
	s.mu.Lock()
	s.models = next
	s.mu.Unlock()
	return nil
}

// encodeSaved returns the file for the models, as store.WriteJSON writes a
// file: indented, with a final newline, and with no HTML escapes.
func encodeSaved(models map[string]savedEntry) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(savedFile{Version: savedSettingsVersion, Models: models}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// oldestSaved returns the ID of the model whose settings changed longest
// ago, other than keep. Two changes at the same time go by ID, so the
// choice does not depend on the order of a map. It returns an empty text
// when no other model is there.
func oldestSaved(models map[string]savedEntry, keep string) string {
	oldest := ""
	for id, entry := range models {
		if id == keep {
			continue
		}
		if oldest == "" {
			oldest = id
			continue
		}
		at := models[oldest].Changed
		if entry.Changed.Before(at) || (entry.Changed.Equal(at) && id < oldest) {
			oldest = id
		}
	}
	return oldest
}

// checkLimits reports why options break the limits of a start, or nil: too
// many options, a key that is not a plain name, a value that is not set,
// or a text that is too long.
func checkLimits(options engine.Options) error {
	if len(options) > apitypes.StartOptionsMax {
		return fmt.Errorf("the settings hold %d values, and a start takes %d at most", len(options), apitypes.StartOptionsMax)
	}
	for _, key := range options.Keys() {
		if err := engine.CheckKey(key); err != nil {
			return err
		}
		value := options[key]
		if value.IsZero() {
			return fmt.Errorf("the setting %q has no value", key)
		}
		if text, ok := value.AsString(); ok && len(text) > apitypes.StartOptionTextMaxBytes {
			return fmt.Errorf("the setting %q holds a text that is longer than %d bytes", key, apitypes.StartOptionTextMaxBytes)
		}
	}
	return nil
}

// readSavedFile reads the file into f. A file larger than
// savedSettingsMaxBytes or with another version is an error. A missing
// file gives an error that satisfies errors.Is(err, fs.ErrNotExist).
func readSavedFile(path string, f *savedFile) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, savedSettingsMaxBytes+1))
	if err != nil {
		return fmt.Errorf("read the saved launch settings: %w", err)
	}
	if len(data) > savedSettingsMaxBytes {
		return fmt.Errorf("read the saved launch settings: the file is larger than %d bytes", savedSettingsMaxBytes)
	}
	if err := json.Unmarshal(data, f); err != nil {
		return fmt.Errorf("read the saved launch settings: %w", err)
	}
	if f.Version != savedSettingsVersion {
		return fmt.Errorf("read the saved launch settings: the file has the version %d, and this Spork reads the version %d",
			f.Version, savedSettingsVersion)
	}
	return nil
}
