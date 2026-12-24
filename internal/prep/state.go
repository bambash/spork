package prep

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/bambash/spork/internal/proc"
	"github.com/bambash/spork/internal/store"
)

// maxHistory is the number of ended jobs that the state file keeps.
const maxHistory = 50

// Record is the source record of one job. It is kept after the job ends.
type Record struct {
	JobID           string      `json:"job_id"`
	RecipeID        string      `json:"recipe_id"`
	EngineVersion   string      `json:"engine_version"`
	ConverterCommit string      `json:"converter_commit"`
	ModelID         string      `json:"model_id"`
	SourceTitle     string      `json:"source_title"`
	SourceFiles     []FileStamp `json:"source_files"`
	SourceBytes     int64       `json:"source_bytes"`
	OutputName      string      `json:"output_name"`
	OutputFiles     []string    `json:"output_files"`
	PackBytes       int64       `json:"pack_bytes"`
	Sections        int         `json:"sections"`
	State           string      `json:"state"`
	Code            string      `json:"code,omitempty"`
	// Message is the reason of a failure for people. It holds no path of a folder.
	// A record of an earlier version has none.
	Message   string    `json:"message,omitempty"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
	// Seconds is the time of the convert phase.
	Seconds float64 `json:"seconds"`
}

// FileStamp records the state of a source file when the job read it.
type FileStamp struct {
	Path    string    `json:"path"`
	Bytes   int64     `json:"bytes"`
	ModTime time.Time `json:"mod_time"`
}

// running is the state of the job that runs now. It is saved before the job
// makes a file, so that a restart can clean up.
type running struct {
	JobID string `json:"job_id"`
	// WorkDir is the work folder of the job.
	WorkDir string `json:"work_dir"`
	// Process is the converter process. It is zero before the start.
	Process proc.Identity `json:"process"`
	// Boot names the run of the system in which Process started. It is left
	// out on a system that needs none, and a record of an earlier version has
	// none.
	Boot string `json:"boot,omitempty"`
	// left holds the members of the converter's group that still ran after the last
	// stop. It is not saved: a later daemon cannot prove them.
	left []proc.Identity
	// Targets are the final paths. They are saved before the first link.
	Targets []string `json:"targets"`
	// Published is true when every link is made.
	Published bool `json:"published"`
	// Record is the source record of the job.
	Record Record `json:"record"`
}

// stateFile is the content of state\prep.json.
type stateFile struct {
	Running *running `json:"running"`
	// History lists the ended jobs, newest last, at most maxHistory.
	History []Record `json:"history"`
	// Pending lists the jobs whose work folder could not be removed when they
	// ended: the converter still ran, or the files were in use. Recover settles them.
	Pending []*running `json:"pending"`
}

// decodeState returns the decode function of the state file. It decodes into a
// new value and sets st only when the content is valid, so a failed decode
// never leaves a half-filled state.
func decodeState(st *stateFile) func([]byte) error {
	return func(data []byte) error {
		var v stateFile
		if err := json.Unmarshal(data, &v); err != nil {
			return err
		}
		*st = v
		return nil
	}
}

// decodeStateKeeping is decodeState that also keeps the bytes of a content that
// does not decode, so that lostConverters can read them.
func decodeStateKeeping(st *stateFile, raw *[]byte) func([]byte) error {
	decode := decodeState(st)
	return func(data []byte) error {
		err := decode(data)
		if err != nil {
			*raw = append([]byte(nil), data...)
		}
		return err
	}
}

// lostEntry is an entry of a damaged state, read by itself.
type lostEntry struct {
	JobID   string        `json:"job_id"`
	Process proc.Identity `json:"process"`
	Boot    string        `json:"boot"`
}

// lostConverters returns the converters that a damaged state names. It reads
// each entry by itself, so one entry with a wrong type does not hide another.
// It returns false when the content is not JSON. The result is for the log
// only: Spork never signals a process that a damaged file names.
func lostConverters(data []byte) (found []*running, readable bool) {
	var top struct {
		Running json.RawMessage   `json:"running"`
		Pending []json.RawMessage `json:"pending"`
	}
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, false
	}
	entries := append([]json.RawMessage{top.Running}, top.Pending...)
	for _, raw := range entries {
		var e lostEntry
		if json.Unmarshal(raw, &e) != nil || e.Process == (proc.Identity{}) {
			continue
		}
		found = append(found, &running{JobID: e.JobID, Process: e.Process, Boot: e.Boot})
	}
	return found, true
}

// saveState writes the state file with owner-only permissions. It refuses while
// the file is not read: see store.File.
func saveState(file *store.File, st stateFile) error {
	if err := os.MkdirAll(filepath.Dir(file.Path()), 0o700); err != nil {
		return fmt.Errorf("make the folder of %s: %w", file.Name(), store.Cause(err))
	}
	err := file.Save(func(path string) error { return store.WriteJSON(path, st, 0o600) })
	if err != nil {
		return fmt.Errorf("write the prep state: %w", err)
	}
	return nil
}
