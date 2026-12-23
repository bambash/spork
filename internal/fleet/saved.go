package fleet

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/modelname"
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
	// Recipes are the named sets of launch settings of the model, by name.
	Recipes map[string]savedRecipe `json:"recipes,omitempty"`
}

// savedRecipe is one named set of launch settings of a model.
type savedRecipe struct {
	Options engine.Options `json:"options"`
}

// empty reports whether the entry holds nothing that a start can use. An
// empty entry is removed from the file.
func (e savedEntry) empty() bool {
	return len(e.Options) == 0 && !e.IgnoreProposal && len(e.Recipes) == 0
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
	// file is the file of the saved settings. It refuses a change while the
	// file was not read, and a start asks it first (known).
	file *store.File
	now  func() time.Time
	log  *slog.Logger
	// write writes the file. Nil means store.WriteFileAtomic. A test replaces
	// it to hold a write.
	write func(path string, data []byte, perm os.FileMode) error

	// writeMu serializes the changes. A change holds it for all of its steps,
	// the write of the file included, so two changes never interleave. No
	// reader takes it.
	writeMu sync.Mutex
	// mu guards models. It is held only for a copy or a swap of the map, and
	// never while the file is written: a start and the model list read the
	// saved settings, so a slow disk must not make them wait. Its order is
	// the lock of the file, then mu.
	mu     sync.RWMutex
	models map[string]savedEntry
	// ready is set once the file counts as read. A reader that sees it does
	// not take the lock of the file, so it never waits for a write.
	ready atomic.Bool
	// settledHook is called under the lock of the file, after the models are
	// in place. A test uses it to hold a request at that point. Nil in use.
	settledHook func()
}

// unreadErr reports whether err says that a file exists and was not read.
func unreadErr(err error) bool {
	var unread *store.NotReadError
	return errors.As(err, &unread)
}

// savedSubject names the saved settings in the log.
const savedSubject = "the saved launch settings"

// openSavedSettings reads the file at path. See openSavedSettingsWith.
func openSavedSettings(path string, now func() time.Time, log *slog.Logger) *savedSettings {
	file := store.NewFile(path, store.FileOptions{Damaged: store.MoveDamagedAside, MaxBytes: savedSettingsMaxBytes, Now: now})
	return openSavedSettingsWith(file, now, log)
}

// openSavedSettingsWith reads the file once. A missing file gives no saved
// settings. A damaged file is moved aside, and Spork starts with no saved
// settings. A file that cannot be read keeps the settings unknown: a change
// is refused, and a start is refused, until a read settles the file (known).
// An entry with no model ID, with nothing that a start can use, or with
// options over the limits of a start is dropped, and so is every entry
// beyond savedSettingsMax, the oldest first. A recipe with a bad name, with
// no options, or with options over the limits is dropped alone. An entry
// whose key or value the engine does not take is kept: a start leaves that
// value out, and the settings route reports it.
func openSavedSettingsWith(file *store.File, now func() time.Time, log *slog.Logger) *savedSettings {
	s := &savedSettings{file: file, now: now, log: log, models: make(map[string]savedEntry)}
	err := file.Read(s.adopt)
	s.markRead(err)
	logRead(log, savedSubject, file, err, false)
	return s
}

// adopt makes the saved settings of the file the models of the store. It runs
// under the lock of the file, so the models are in place before the file
// counts as read. A file that does not decode returns its error, and the
// models stay empty.
func (s *savedSettings) adopt(data []byte) error {
	f, err := decodeSaved(data)
	if err != nil {
		return err
	}
	models, dropped := loadSaved(f)
	s.mu.Lock()
	s.models = models
	s.mu.Unlock()
	s.logDropped(dropped)
	if s.settledHook != nil {
		s.settledHook()
	}
	return nil
}

// markRead sets the ready flag once the file counts as read. It is set after
// adopt has run, so a reader that sees the flag sees the models.
func (s *savedSettings) markRead(err error) {
	if !unreadErr(err) {
		s.ready.Store(true)
	}
}

// decodeSaved decodes the file. A file that is not JSON, or has another
// version, is an error, and its content is not returned.
func decodeSaved(data []byte) (savedFile, error) {
	var f savedFile
	if err := json.Unmarshal(data, &f); err != nil {
		return savedFile{}, fmt.Errorf("read the saved launch settings: %w", err)
	}
	if f.Version != savedSettingsVersion {
		return savedFile{}, fmt.Errorf("read the saved launch settings: the file has the version %d, and this Spork reads the version %d",
			f.Version, savedSettingsVersion)
	}
	return f, nil
}

// loadSaved keeps the entries that a start can use. It returns the models and
// how many entries it dropped.
func loadSaved(f savedFile) (map[string]savedEntry, int) {
	models := make(map[string]savedEntry, len(f.Models))
	dropped := 0
	for id, entry := range f.Models {
		for name, recipe := range entry.Recipes {
			if modelname.CheckRecipe(name) != nil || len(recipe.Options) == 0 || checkLimits(recipe.Options) != nil {
				delete(entry.Recipes, name)
				dropped++
			}
		}
		if len(entry.Recipes) == 0 {
			entry.Recipes = nil
		}
		if id == "" || entry.empty() || checkLimits(entry.Options) != nil {
			dropped++
			continue
		}
		models[id] = entry
	}
	for len(models) > savedSettingsMax {
		delete(models, oldestSaved(models, ""))
		dropped++
	}
	return models, dropped
}

// logDropped warns about the entries that loadSaved dropped.
func (s *savedSettings) logDropped(dropped int) {
	if dropped > 0 {
		s.log.Warn("the saved launch settings hold entries that Spork does not use", "file", s.file.Name(), "dropped", dropped)
	}
}

// known returns nil when the saved settings are read. Otherwise it tries to
// read the file again, once, and returns the error of the last try. It does
// not wait: see store.File.Retry.
func (s *savedSettings) known() error {
	if s.ready.Load() {
		return nil
	}
	if !s.writeMu.TryLock() {
		return s.file.Unread()
	}
	defer s.writeMu.Unlock()
	return s.settleLocked()
}

// settleLocked tries to read the file again when it was not read. It returns
// nil when the saved settings are settled. The caller holds writeMu. A file
// that is not read has no save in flight, so the lock of the file is free.
func (s *savedSettings) settleLocked() error {
	if s.ready.Load() {
		return nil
	}
	settled, err := s.file.Retry(s.adopt)
	if settled {
		s.markRead(err)
		logRead(s.log, savedSubject, s.file, err, true)
	}
	return s.file.Unread()
}

// get returns a copy of the saved settings of the model, or nil when none
// are saved. It reads memory only: a read must not wait for the file. A start
// asks known first, so no start uses what is in memory while the file is
// unknown.
func (s *savedSettings) get(modelID string) engine.Options {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.models[modelID]
	if !ok || len(entry.Options) == 0 {
		return nil
	}
	return entry.Options.Clone()
}

// set replaces the saved settings of the model and writes the file. No
// options clear them, with the choice about the proposal; the recipes of the
// model stay. Options keep the choice about the proposal. The caller has
// checked the options with checkLimits. See change for the limits of the
// file and the write.
func (s *savedSettings) set(modelID string, options engine.Options) error {
	return s.change(modelID, func(entry savedEntry) (savedEntry, error) {
		if len(options) == 0 {
			entry.Options = nil
			entry.IgnoreProposal = false
			return entry, nil
		}
		entry.Options = options.Clone()
		return entry, nil
	})
}

// setIgnored records whether the owner ignores the proposed launch settings
// of the model, and writes the file. The saved options and the recipes stay.
func (s *savedSettings) setIgnored(modelID string, ignored bool) error {
	return s.change(modelID, func(entry savedEntry) (savedEntry, error) {
		entry.IgnoreProposal = ignored
		return entry, nil
	})
}

// setRecipe saves the named set of launch settings of the model, and writes
// the file. A recipe with the same name is replaced. The caller has checked
// the name and the options. A new recipe past the limit of a model fails with
// no change.
func (s *savedSettings) setRecipe(modelID, name string, options engine.Options) error {
	return s.change(modelID, func(entry savedEntry) (savedEntry, error) {
		if _, replaces := entry.Recipes[name]; !replaces && len(entry.Recipes) >= apitypes.RecipesMax {
			return savedEntry{}, errRecipesFull()
		}
		// The map of the entry is shared with the models that readers see, so a
		// change copies it first.
		recipes := maps.Clone(entry.Recipes)
		if recipes == nil {
			recipes = make(map[string]savedRecipe, 1)
		}
		recipes[name] = savedRecipe{Options: options.Clone()}
		entry.Recipes = recipes
		return entry, nil
	})
}

// deleteRecipe removes the named set of launch settings of the model, and
// writes the file. A name that the model has no recipe for fails with no
// change.
func (s *savedSettings) deleteRecipe(modelID, name string) error {
	return s.change(modelID, func(entry savedEntry) (savedEntry, error) {
		if _, ok := entry.Recipes[name]; !ok {
			return savedEntry{}, errRecipeNotFound(modelID, name)
		}
		recipes := maps.Clone(entry.Recipes)
		delete(recipes, name)
		if len(recipes) == 0 {
			recipes = nil
		}
		entry.Recipes = recipes
		return entry, nil
	})
}

// recipe returns a copy of the options of the named recipe of the model. It
// reads memory only, as get does.
func (s *savedSettings) recipe(modelID, name string) (engine.Options, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	recipe, ok := s.models[modelID].Recipes[name]
	if !ok {
		return nil, false
	}
	return recipe.Options.Clone(), true
}

// recipes returns copies of the recipes of the model, sorted by name. It is
// nil when the model has none.
func (s *savedSettings) recipes(modelID string) []SavedRecipe {
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry := s.models[modelID]
	if len(entry.Recipes) == 0 {
		return nil
	}
	out := make([]SavedRecipe, 0, len(entry.Recipes))
	for name, recipe := range entry.Recipes {
		out = append(out, SavedRecipe{Name: name, Options: recipe.Options.Clone()})
	}
	slices.SortFunc(out, func(a, b SavedRecipe) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// proposalIgnored reports whether the owner ignores the proposed launch
// settings of the model.
func (s *savedSettings) proposalIgnored(modelID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.models[modelID].IgnoreProposal
}

// change gives edit the entry of the model, or the zero entry when there is
// none. It keeps the entry that edit returns, or removes the entry when it
// is empty, and writes the file. When edit returns an error, nothing is
// written and that error comes back. When the file would hold more
// than savedSettingsMax models, or more than savedSettingsMaxBytes, the
// entries of the other models that changed longest ago leave first. When
// the write fails, nothing changes and the error comes back. The new map is
// built first and swapped in only after the write has succeeded, so a
// reader sees the old entries or the new ones.
func (s *savedSettings) change(modelID string, edit func(savedEntry) (savedEntry, error)) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	// A file that was not read is not changed: the change is refused first.
	if err := s.settleLocked(); err != nil {
		return err
	}
	s.mu.RLock()
	next := maps.Clone(s.models)
	s.mu.RUnlock()
	entry, err := edit(next[modelID])
	if err != nil {
		return err
	}
	if entry.empty() {
		delete(next, modelID)
	} else {
		entry.Changed = s.now().UTC()
		next[modelID] = entry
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
	err = s.file.Save(func(path string) error {
		if s.write != nil {
			return s.write(path, data, 0o600)
		}
		return store.WriteFileAtomic(path, data, 0o600)
	})
	if err != nil {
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

// logRead writes the log line of a read of a store file. A file that cannot
// be read gives a warning. A damaged file gives a warning too, and it was
// moved aside. A file that a later read settles gives one line at info when
// again is true. The lines name the file by its name in the home folder, and
// the cause, which holds no path.
func logRead(log *slog.Logger, subject string, file *store.File, err error, again bool) {
	var unread *store.NotReadError
	var damaged *store.DamagedError
	switch {
	case errors.As(err, &unread):
		log.Warn(subject+" cannot be read, so Spork changes nothing in the file until it can",
			"file", file.Name(), "error", unread.Err.Error())
	case errors.As(err, &damaged):
		log.Warn(subject+" is damaged, so it was moved aside and starts empty",
			"file", file.Name(), "moved_to", damaged.MovedTo, "error", damaged.Err.Error())
	case err == nil && again:
		log.Info(subject+" can be read now", "file", file.Name())
	}
}
