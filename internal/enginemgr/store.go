// Package enginemgr keeps the record of the engine copies that Spork knows:
// what the last probe of each copy found, the default copy of each engine,
// and the facts of each copy that Spork installed itself. It also runs the
// install jobs of the engines that have a release channel.
//
// The record is a cache and a preference, not a source of programs. Spork
// never runs a path that the record names: a start probes a folder of
// engines.dirs again and runs what the adapter finds there, and the daemon
// drops the record of a folder that is not in engines.dirs. An install adds
// the folder of its copy to engines.dirs. So the record file, which the
// owner can edit as the config file, can change what the engine list shows
// and which configured folder a start tries first. The removal of a managed
// copy deletes its folder only when the folder is a version folder inside
// Spork's own engines folder, after links are resolved.
package enginemgr

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/store"
)

const (
	// FileName is the name of the record file in the state folder.
	FileName = "engines.json"
	// MaxRecords is the most copies that the record keeps. Open drops the
	// records beyond it, and Note refuses a new copy beyond it.
	MaxRecords = 256
	// maxProblems is the most problems of one record.
	maxProblems = 32
	// maxFileBytes limits the record file that Open reads.
	maxFileBytes = 1 << 20
)

// ErrFull is the error of Note for a new copy when the record holds
// MaxRecords copies.
var ErrFull = errors.New("the record of the engine copies is full")

// Error is a refusal with a stable code for the routes of the engine
// copies.
type Error struct {
	// Code is one of the codes that package apitypes defines for the
	// routes of the engine copies.
	Code string
	// Message is for people.
	Message string
	// Detail, when set, goes to the detail of the error answer.
	Detail map[string]any
}

// Error returns the message for people.
func (e *Error) Error() string { return e.Message }

// Record is what Spork knows of one copy of one engine.
type Record struct {
	// ID is RecordID of Engine and Dir.
	ID     string    `json:"id"`
	Engine engine.ID `json:"engine"`
	// Dir is the entry of engines.dirs that holds the copy, cleaned.
	Dir string `json:"dir"`
	// Root and Executable are what the last probe reported. They are for
	// people to read: Spork never runs them.
	Root       string `json:"root"`
	Executable string `json:"executable"`
	// Version is the version as the copy reported it at the last probe.
	Version string `json:"version"`
	// Adopted is true for a copy that the user pointed Spork at. Spork
	// never changes or deletes an adopted copy. A copy that Spork installed
	// has Adopted false and Managed set.
	Adopted bool `json:"adopted"`
	// Managed holds the facts of the install of a copy that Spork
	// installed, and is nil for an adopted copy.
	Managed  *Managed         `json:"managed,omitempty"`
	Health   engine.Health    `json:"health"`
	Problems []engine.Problem `json:"problems,omitempty"`
	// Added is when Spork first recorded the copy, and Checked is when it
	// last probed it, both in UTC. Zero means not known.
	Added   time.Time `json:"added"`
	Checked time.Time `json:"checked"`
}

// Managed holds the facts of a copy that Spork installed.
type Managed struct {
	// Channel names the source, such as "upstream".
	Channel string `json:"channel"`
	// Repo is the repository that the copy came from, in its canonical form.
	// A record that Spork wrote before it kept the repository has none: such
	// a copy came from the default repository of its engine.
	Repo string `json:"repo,omitempty"`
	// Tag and Commit are the release as its manifest names it.
	Tag    string `json:"tag"`
	Commit string `json:"commit"`
	// Archive is the file name of the archive, and ArchiveSHA256 its hash.
	Archive       string `json:"archive"`
	ArchiveSHA256 string `json:"archive_sha256"`
	// Checksum says where the checksums of the release came from, as one of
	// the apitypes.EngineChecksum values.
	Checksum string `json:"checksum,omitempty"`
	// Extras are the extra archives that the install unpacked beside the
	// program, each with the hash it was checked against.
	Extras []LibraryCopy `json:"extras,omitempty"`
	// Libraries are the files that the install put beside the program.
	// LibrariesFrom is the folder that they were copied from, or the address
	// of the archive that they were downloaded from.
	Libraries     []LibraryCopy `json:"libraries,omitempty"`
	LibrariesFrom string        `json:"libraries_from,omitempty"`
	// LibrariesPackage names the pinned package of a download, such as
	// "libcublas 13.10.0.20", and LibrariesArchiveSHA256 is the SHA-256 of
	// its archive. Both are empty when a copy lent the libraries.
	LibrariesPackage       string `json:"libraries_package,omitempty"`
	LibrariesArchiveSHA256 string `json:"libraries_archive_sha256,omitempty"`
	// UVVersion is the version of uv that made the Python environment.
	UVVersion string `json:"uv_version,omitempty"`
	// Wheel is the file name of the wheel that the install installed, and
	// WheelSHA256 is the SHA-256 that the release names for it and that the
	// install checked inside the archive. Empty for an engine without a wheel.
	Wheel       string `json:"wheel,omitempty"`
	WheelSHA256 string `json:"wheel_sha256,omitempty"`
	// Indexes are the package indexes that the install of the environment
	// used, in the order of the install.
	Indexes []string `json:"indexes,omitempty"`
	// Check is the result of the check of the copy at its install: "passed",
	// or "not_run" when the install skipped it, such as while an instance
	// ran. Empty is a record that predates the field. CheckAt is when the
	// result was decided, in UTC.
	Check   string    `json:"check,omitempty"`
	CheckAt time.Time `json:"check_at"`
	// InstalledAt is when the install ended, in UTC.
	InstalledAt time.Time `json:"installed_at"`
}

// LibraryCopy is one file that an install put beside the program.
type LibraryCopy struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

// Installation returns the copy as its last probe described it.
func (r Record) Installation() engine.Installation {
	return engine.Installation{
		Engine: r.Engine, Version: r.Version, Root: r.Root, Executable: r.Executable,
		Health: r.Health, Problems: slices.Clone(r.Problems), Managed: r.Managed != nil,
	}
}

// RecordID returns the ID of the copy of the engine in the folder. It is a
// hash of both: the same copy keeps its ID across restarts, and an ID that
// does not fit its engine and folder shows an edit of the file.
func RecordID(id engine.ID, dir string) string {
	key := filepath.Clean(dir)
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	sum := sha256.Sum256([]byte(string(id) + "\x00" + key))
	return "c-" + hex.EncodeToString(sum[:8])
}

// recordFile is the record on disk.
type recordFile struct {
	Records  []Record             `json:"records"`
	Defaults map[engine.ID]string `json:"defaults"`
}

// Store holds the record in memory and writes each change to its file. It
// is safe for use by several goroutines.
type Store struct {
	path string
	now  func() time.Time
	log  *slog.Logger

	mu       sync.Mutex
	records  []Record
	defaults map[engine.ID]string
}

// Open reads the record file at path. An empty path keeps the record in
// memory only. A missing file gives an empty record. A file that cannot be
// read, is larger than 1 MiB or is not JSON is logged, the record starts
// empty, and the next change replaces the file. Open drops, and logs the
// number of, every record with a folder that is not a full path, an engine
// that known does not accept, a health that Spork does not know, more than
// 32 problems, an ID that is not RecordID of its engine and folder, an ID
// that came before, or a place beyond MaxRecords; and every default that
// does not name a kept record of its engine. A nil known accepts every
// engine, a nil now means time.Now, and a nil log means slog.Default.
func Open(path string, known func(engine.ID) bool, now func() time.Time, log *slog.Logger) *Store {
	if now == nil {
		now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	s := &Store{path: path, now: now, log: log, defaults: make(map[engine.ID]string)}
	if path == "" {
		return s
	}
	var f recordFile
	if err := readFile(path, &f); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Warn("the record of the engine copies cannot be read, so it starts empty", "error", err)
		}
		return s
	}
	dropped := 0
	for _, r := range f.Records {
		if len(s.records) >= MaxRecords || !valid(r, known) || s.index(r.ID) >= 0 {
			dropped++
			continue
		}
		r.Dir = filepath.Clean(r.Dir)
		s.records = append(s.records, r)
	}
	for id, copyID := range f.Defaults {
		if i := s.index(copyID); i >= 0 && s.records[i].Engine == id {
			s.defaults[id] = copyID
			continue
		}
		dropped++
	}
	if dropped > 0 {
		log.Warn("the record of the engine copies holds entries that Spork does not use", "dropped", dropped)
	}
	return s
}

// Get returns the record with the ID.
func (s *Store) Get(copyID string) (Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(copyID); i >= 0 {
		return s.records[i], true
	}
	return Record{}, false
}

// Records returns every record, in the order of the file.
func (s *Store) Records() []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.records)
}

// InFolder returns the records of the copies in the folder.
func (s *Store) InFolder(dir string) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir = filepath.Clean(dir)
	var out []Record
	for _, r := range s.records {
		if sameFolder(r.Dir, dir) {
			out = append(out, r)
		}
	}
	return out
}

// Default returns the ID of the default copy of the engine, or an empty
// text.
func (s *Store) Default(id engine.ID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.defaults[id]
}

// Note records what a probe found in the folder dir for the engine id, and
// writes the file. A copy that the record knows keeps its added time and,
// when Spork installed it, its Managed facts. A health that Spork does not
// know is recorded as broken. The record keeps the first 32 problems. A new
// copy beyond MaxRecords gives ErrFull and is not recorded. When the write
// fails, the record in memory holds the change and the error comes back.
func (s *Store) Note(id engine.ID, dir string, inst engine.Installation) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.noteLocked(id, dir, inst, nil)
}

// NoteManaged is Note for a copy that Spork installed: the record keeps m
// and is not adopted.
func (s *Store) NoteManaged(id engine.ID, dir string, inst engine.Installation, m Managed) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.noteLocked(id, dir, inst, &m)
}

// noteLocked is Note. A nil managed keeps the Managed facts of a record
// that the store knows. The caller holds the mutex.
func (s *Store) noteLocked(id engine.ID, dir string, inst engine.Installation, managed *Managed) (Record, error) {
	dir = filepath.Clean(dir)
	now := s.now().UTC()
	health := inst.Health
	switch health {
	case engine.HealthOK, engine.HealthDegraded, engine.HealthBroken:
	default:
		health = engine.HealthBroken
	}
	problems := slices.Clone(inst.Problems)
	if len(problems) > maxProblems {
		problems = problems[:maxProblems]
	}
	r := Record{
		ID: RecordID(id, dir), Engine: id, Dir: dir, Root: inst.Root, Executable: inst.Executable,
		Version: inst.Version, Health: health, Problems: problems, Added: now, Checked: now,
	}
	i := s.index(r.ID)
	if managed == nil && i >= 0 {
		managed = s.records[i].Managed
	}
	r.Managed = managed
	r.Adopted = managed == nil
	if i >= 0 {
		r.Added = s.records[i].Added
		s.records[i] = r
	} else {
		if len(s.records) >= MaxRecords {
			return Record{}, ErrFull
		}
		s.records = append(s.records, r)
	}
	return r, s.writeLocked()
}

// SetDefault makes the copy with the ID the default copy of the engine, and
// writes the file. The copy must be a record of that engine.
func (s *Store) SetDefault(id engine.ID, copyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(copyID)
	if i < 0 || s.records[i].Engine != id {
		return fmt.Errorf("set the default copy of the engine %q: the record has no copy %q of it", id, copyID)
	}
	s.defaults[id] = copyID
	return s.writeLocked()
}

// Keep drops the records whose folder is not one of dirs, and every default
// that then names no record. It writes the file only when something was
// dropped.
func (s *Store) Keep(dirs []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := make([]Record, 0, len(s.records))
	for _, r := range s.records {
		if slices.ContainsFunc(dirs, func(d string) bool { return sameFolder(filepath.Clean(d), r.Dir) }) {
			kept = append(kept, r)
		}
	}
	changed := len(kept) != len(s.records)
	s.records = kept
	for id, copyID := range s.defaults {
		if s.index(copyID) < 0 {
			delete(s.defaults, id)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.writeLocked()
}

// index returns the place of the record with the ID, or -1. The caller
// holds the mutex, or owns the store alone.
func (s *Store) index(copyID string) int {
	return slices.IndexFunc(s.records, func(r Record) bool { return r.ID == copyID })
}

// writeLocked writes the file, owner only. The caller holds the mutex.
func (s *Store) writeLocked() error {
	if s.path == "" {
		return nil
	}
	records := s.records
	if records == nil {
		records = []Record{}
	}
	if err := store.WriteJSON(s.path, recordFile{Records: records, Defaults: s.defaults}, 0o600); err != nil {
		return fmt.Errorf("write the record of the engine copies: %w", err)
	}
	return nil
}

// valid reports whether a record of the file can be used.
func valid(r Record, known func(engine.ID) bool) bool {
	if r.Dir == "" || !filepath.IsAbs(r.Dir) || len(r.Problems) > maxProblems {
		return false
	}
	if known != nil && !known(r.Engine) {
		return false
	}
	switch r.Health {
	case engine.HealthOK, engine.HealthDegraded, engine.HealthBroken:
	default:
		return false
	}
	return r.ID == RecordID(r.Engine, r.Dir)
}

// readFile reads the record file into f. A file larger than maxFileBytes
// is an error. A missing file gives an error that satisfies
// errors.Is(err, fs.ErrNotExist).
func readFile(path string, f *recordFile) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil {
		return fmt.Errorf("read the record of the engine copies: %w", err)
	}
	if len(data) > maxFileBytes {
		return fmt.Errorf("read the record of the engine copies: the file is larger than %d bytes", maxFileBytes)
	}
	if err := json.Unmarshal(data, f); err != nil {
		return fmt.Errorf("read the record of the engine copies: %w", err)
	}
	return nil
}

// sameFolder reports whether two cleaned paths name the same folder.
// Windows does not tell upper and lower case apart in a path.
func sameFolder(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
