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
	// never while the file is written: the gateway reads the facts at every
	// request of its model list, so a slow disk must not make it wait.
	mu     sync.RWMutex
	models map[string]factsEntry
}

// openSavedFacts reads the file at path. A missing file gives no facts. A
// file that cannot be read, is larger than factsMaxBytes, is not JSON or has
// another version is logged, Spork starts with no facts, and the next save
// replaces the file. An entry with no model ID, with no fact, or with a fact
// that checkOwnerFacts refuses is dropped, and so is every entry beyond
// factsMax, the oldest first; the log gives the number.
func openSavedFacts(path string, now func() time.Time, log *slog.Logger) *savedFacts {
	s := &savedFacts{path: path, now: now, log: log, write: store.WriteFileAtomic, models: make(map[string]factsEntry)}
	var f factsFileBody
	if err := readFactsFile(path, &f); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Warn("the facts of the models cannot be read, so Spork starts with none; the next save replaces the file",
				"file", path, "error", err.Error())
		}
		return s
	}
	dropped := 0
	for id, entry := range f.Models {
		checked, err := checkOwnerFacts(entry.Facts, 0)
		if id == "" || err != nil || checked.isEmpty() {
			dropped++
			continue
		}
		entry.Facts = checked
		s.models[id] = entry
	}
	for len(s.models) > factsMax {
		delete(s.models, oldestFacts(s.models, ""))
		dropped++
	}
	if dropped > 0 {
		log.Warn("the facts of the models hold entries that Spork does not use", "file", path, "dropped", dropped)
	}
	return s
}

// get returns a copy of the facts that the owner set for the model. Nothing
// is set when none are saved.
func (s *savedFacts) get(modelID string) OwnerFacts {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.models[modelID].Facts.clone()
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
	if err := s.write(s.path, data, 0o600); err != nil {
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

// readFactsFile reads the file into f. A file larger than factsMaxBytes or
// with another version is an error. A missing file gives an error that
// satisfies errors.Is(err, fs.ErrNotExist).
func readFactsFile(path string, f *factsFileBody) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, factsMaxBytes+1))
	if err != nil {
		return fmt.Errorf("read the facts of the models: %w", err)
	}
	if len(data) > factsMaxBytes {
		return fmt.Errorf("read the facts of the models: the file is larger than %d bytes", factsMaxBytes)
	}
	if err := json.Unmarshal(data, f); err != nil {
		return fmt.Errorf("read the facts of the models: %w", err)
	}
	if f.Version != factsVersion {
		return fmt.Errorf("read the facts of the models: the file has the version %d, and this Spork reads the version %d",
			f.Version, factsVersion)
	}
	return nil
}
