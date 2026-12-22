package fleet

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bambash/spork/internal/store"
)

const (
	// factsFile is the name of the file of the facts that the owner set, in
	// the state folder.
	factsFile = "model-facts.json"
	// factsVersion is the version of the form of that file. A file with
	// another version is not read.
	factsVersion = 1
	// factsMax is the most models whose facts the file keeps. The model
	// whose facts changed longest ago leaves first.
	factsMax = 512
	// factsMaxBytes limits the file when it is read and when it is written.
	// factsMax models with every fact set take less than half of it.
	factsMaxBytes = 256 << 10
)

// factsEntry is what the owner set for one model.
type factsEntry struct {
	// Facts are the facts, as checkOwnerFacts returns them.
	Facts OwnerFacts `json:"facts"`
	// Changed is when they were saved, in UTC.
	Changed time.Time `json:"changed"`
}

// factsFileBody is the content of the file.
type factsFileBody struct {
	Version int                   `json:"version"`
	Models  map[string]factsEntry `json:"models"`
}

// savedFacts keeps the facts that the owner set for each model, in a file of
// the state folder that only the owner can read. The gateway reads them for
// every request of its model list, so they live in memory, and a save
// writes the whole file at once. It is safe for use by several goroutines.
type savedFacts struct {
	// file is the file of the facts. It refuses a change while the file was
	// not read, and a read asks it first (known).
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
	// never while the file is written: the gateway reads the facts at every
	// request of its model list, so a slow disk must not make it wait. Its
	// order is the lock of the file, then mu.
	mu     sync.RWMutex
	models map[string]factsEntry
	// ready is set once the file counts as read, as in savedSettings.
	ready atomic.Bool
	// settledHook is called under the lock of the file, after the models are
	// in place. A test uses it to hold a request at that point. Nil in use.
	settledHook func()
}

// factsSubject names the facts in the log.
const factsSubject = "the facts of the models"

// openSavedFacts reads the file at path. See openSavedFactsWith.
func openSavedFacts(path string, now func() time.Time, log *slog.Logger) *savedFacts {
	file := store.NewFile(path, store.FileOptions{Damaged: store.MoveDamagedAside, MaxBytes: factsMaxBytes, Now: now})
	return openSavedFactsWith(file, now, log)
}

// openSavedFactsWith reads the file once. A missing file gives no facts. A
// damaged file is moved aside, and Spork starts with no facts. A file that
// cannot be read keeps the facts unknown: a change is refused until a read
// settles the file (known). An entry with no model ID, with no fact, or with
// a fact that checkOwnerFacts refuses is dropped, and so is every entry
// beyond factsMax, the oldest first.
func openSavedFactsWith(file *store.File, now func() time.Time, log *slog.Logger) *savedFacts {
	s := &savedFacts{file: file, now: now, log: log, models: make(map[string]factsEntry)}
	err := file.Read(s.adopt)
	s.markRead(err)
	logRead(log, factsSubject, file, err, false)
	return s
}

// adopt makes the facts of the file the models of the store. It runs under the
// lock of the file, so the models are in place before the file counts as
// read. A file that does not decode returns its error, and the models stay
// empty.
func (s *savedFacts) adopt(data []byte) error {
	f, err := decodeFacts(data)
	if err != nil {
		return err
	}
	models, dropped := loadFacts(f)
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
func (s *savedFacts) markRead(err error) {
	if !unreadErr(err) {
		s.ready.Store(true)
	}
}

// decodeFacts decodes the file. A file that is not JSON, or has another
// version, is an error, and its content is not returned.
func decodeFacts(data []byte) (factsFileBody, error) {
	var f factsFileBody
	if err := json.Unmarshal(data, &f); err != nil {
		return factsFileBody{}, fmt.Errorf("read the facts of the models: %w", err)
	}
	if f.Version != factsVersion {
		return factsFileBody{}, fmt.Errorf("read the facts of the models: the file has the version %d, and this Spork reads the version %d",
			f.Version, factsVersion)
	}
	return f, nil
}

// loadFacts keeps the entries that the facts rules accept. It returns the
// models and how many entries it dropped.
func loadFacts(f factsFileBody) (map[string]factsEntry, int) {
	models := make(map[string]factsEntry, len(f.Models))
	dropped := 0
	for id, entry := range f.Models {
		checked, err := checkOwnerFacts(entry.Facts, 0)
		if id == "" || err != nil || checked.isEmpty() {
			dropped++
			continue
		}
		entry.Facts = checked
		models[id] = entry
	}
	for len(models) > factsMax {
		delete(models, oldestFacts(models, ""))
		dropped++
	}
	return models, dropped
}

// logDropped warns about the entries that loadFacts dropped.
func (s *savedFacts) logDropped(dropped int) {
	if dropped > 0 {
		s.log.Warn("the facts of the models hold entries that Spork does not use", "file", s.file.Name(), "dropped", dropped)
	}
}

// known returns nil when the facts are read. Otherwise it tries to read the
// file again, once, and returns the error of the last try. It does not wait:
// see store.File.Retry.
func (s *savedFacts) known() error {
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
// nil when the facts are settled. The caller holds writeMu.
func (s *savedFacts) settleLocked() error {
	if s.ready.Load() {
		return nil
	}
	settled, err := s.file.Retry(s.adopt)
	if settled {
		s.markRead(err)
		logRead(s.log, factsSubject, s.file, err, true)
	}
	return s.file.Unread()
}

// get returns a copy of the facts that the owner set for the model. Nothing
// is set when none are saved. It reads memory only, as the model list of the
// gateway needs it without a wait for the file.
func (s *savedFacts) get(modelID string) OwnerFacts {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.models[modelID].Facts.clone()
}

// aliasOwners returns the IDs of every model whose facts hold the short name
// name, in order. The facts of a model that the model source no longer lists
// stay in the file, so the caller checks which of them are listed.
func (s *savedFacts) aliasOwners(name string) []string {
	if name == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var owners []string
	for id, entry := range s.models {
		if entry.Facts.Alias == name {
			owners = append(owners, id)
		}
	}
	slices.Sort(owners)
	return owners
}

// set replaces the facts of the model and writes the file. Facts with
// nothing set remove the entry. When the file would hold more than factsMax
// models, or more than factsMaxBytes, the facts of the other models that
// changed longest ago leave first. When the write fails, nothing changes and
// the error comes back. The caller has checked the facts with
// checkOwnerFacts. The new map is built first and swapped in only after the
// write has succeeded, so a reader sees the old facts or the new ones.
func (s *savedFacts) set(modelID string, facts OwnerFacts) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	// A file that was not read is not changed: the change is refused first.
	if err := s.settleLocked(); err != nil {
		return err
	}
	s.mu.RLock()
	next := maps.Clone(s.models)
	s.mu.RUnlock()
	if facts.isEmpty() {
		delete(next, modelID)
	} else {
		next[modelID] = factsEntry{Facts: facts.clone(), Changed: s.now().UTC()}
	}
	for len(next) > factsMax {
		delete(next, oldestFacts(next, modelID))
	}
	data, err := encodeFacts(next)
	for err == nil && len(data) > factsMaxBytes && len(next) > 1 {
		delete(next, oldestFacts(next, modelID))
		data, err = encodeFacts(next)
	}
	if err != nil {
		return fmt.Errorf("encode the facts of the models: %w", err)
	}
	if len(data) > factsMaxBytes {
		return fmt.Errorf("save the facts of the model: they are larger than %d bytes", factsMaxBytes)
	}
	err = s.file.Save(func(path string) error {
		if s.write != nil {
			return s.write(path, data, 0o600)
		}
		return store.WriteFileAtomic(path, data, 0o600)
	})
	if err != nil {
		return fmt.Errorf("write the facts of the models: %w", err)
	}
	s.mu.Lock()
	s.models = next
	s.mu.Unlock()
	return nil
}

// encodeFacts returns the file for the models, as store.WriteJSON writes a
// file: indented, with a final newline, and with no HTML escapes.
func encodeFacts(models map[string]factsEntry) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(factsFileBody{Version: factsVersion, Models: models}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// oldestFacts returns the ID of the model whose facts changed longest ago,
// other than keep. Two changes at the same time go by ID, so the choice does
// not depend on the order of a map. It returns an empty text when no other
// model is there.
func oldestFacts(models map[string]factsEntry, keep string) string {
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
