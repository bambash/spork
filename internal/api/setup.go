package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/store"
)

const (
	// setupFileName is the name of the setup state file in the state folder.
	setupFileName = "setup.json"
	// setupFileMode lets only the owner read and write the file.
	setupFileMode = 0o600
	// setupFileVersion is the version of the form of the setup state file.
	setupFileVersion = 1
	// maxSetupFile is more than a setup state file ever holds: six step
	// names and three flags, with the time of the save.
	maxSetupFile = 4 << 10
)

// setupOrder lists the steps of setup in the order that the workbench shows
// them. A list of skipped steps is kept in this order.
var setupOrder = []apitypes.SetupStep{
	apitypes.SetupStepEngine,
	apitypes.SetupStepFolder,
	apitypes.SetupStepModel,
	apitypes.SetupStepLoad,
	apitypes.SetupStepReply,
	apitypes.SetupStepConnect,
}

// setupFile is the form of the setup state file. The fields of the state
// sit beside the version, as the JSON of the file has them.
type setupFile struct {
	Version int `json:"version"`
	apitypes.SetupState
}

// setupStore keeps the choices of setup in the state folder. The mutex
// guards the file, so a read never sees a save that is half done. The
// store holds no state of its own: each read goes to the file.
type setupStore struct {
	path string
	now  func() time.Time
	log  *slog.Logger
	// readFile reads the file. Nil means the system. A test gives a function
	// that fails, to hold the file.
	readFile func(string) ([]byte, error)
	// beforeWrite is called before the write of the file. A test fails the
	// write here. Nil in use.
	beforeWrite func() error
	mu          sync.Mutex
}

// errSetupNotFile says that the path of the setup state is not a regular file.
// Spork does not read or replace such a path.
var errSetupNotFile = errors.New("the setup state path is not a file")

// file returns the setup state file as a store file. Each call makes its own,
// so each get and each save reads the file, as before. A damaged file is
// replaced by the next save.
func (st *setupStore) file() *store.File {
	return store.NewFile(st.path, store.FileOptions{Damaged: store.ReplaceDamaged, MaxBytes: maxSetupFile, Now: st.now, ReadFile: st.readFile})
}

// newSetupStore names the setup state file of a layout.
func newSetupStore(layout config.Layout, now func() time.Time, log *slog.Logger, seams storeSeams) *setupStore {
	return &setupStore{path: filepath.Join(layout.StateDir(), setupFileName), now: now, log: log, readFile: seams.read, beforeWrite: seams.beforeWrite}
}

// get returns the saved choices. A missing file is the empty state. A file
// that cannot be used also gives the empty state, and the log keeps one
// warning. A broken choice must not break the workbench, and the next save
// replaces the file.
func (st *setupStore) get() apitypes.SetupState {
	st.mu.Lock()
	defer st.mu.Unlock()
	state, err := st.read(st.file())
	switch {
	case err == nil:
		return state
	case errors.Is(err, fs.ErrNotExist):
		return emptySetupState()
	case isUnread(err):
		st.log.Warn("the setup state file cannot be read, so setup starts with no choice made; the next save does not change the file until it can be read",
			slog.String("error", err.Error()))
		return emptySetupState()
	case errors.Is(err, errSetupNotFile):
		st.log.Warn("the setup state path is not a regular file, so setup starts with no choice made; a save answers an error until the path is a file",
			slog.String("error", err.Error()))
		return emptySetupState()
	}
	st.log.Warn("the setup state file is not usable, so setup starts with no choice made; the next save replaces it",
		slog.String("error", err.Error()))
	return emptySetupState()
}

// save replaces the choices with the ones of the request. The steps must
// already be in step order and known. The answer is the state that a get
// gives after the save.
func (st *setupStore) save(in apitypes.SetupRequest, skipped []apitypes.SetupStep) (apitypes.SetupState, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	// A file that cannot be read is not replaced: the save is refused. A
	// missing file and a damaged one are replaced.
	file := st.file()
	_, err := st.read(file)
	switch {
	case isUnread(err):
		return apitypes.SetupState{}, err
	case errors.Is(err, errSetupNotFile):
		return apitypes.SetupState{}, fmt.Errorf("write the setup state file: %w", err)
	}
	updated := st.now().UTC().Format(time.RFC3339)
	state := apitypes.SetupState{
		Dismissed: in.Dismissed,
		Finished:  in.Finished,
		Replied:   in.Replied,
		Skipped:   skipped,
		UpdatedAt: &updated,
	}
	if err := file.Save(func(path string) error {
		if st.beforeWrite != nil {
			if err := st.beforeWrite(); err != nil {
				return err
			}
		}
		return store.WriteJSON(path, setupFile{Version: setupFileVersion, SetupState: state}, setupFileMode)
	}); err != nil {
		return apitypes.SetupState{}, fmt.Errorf("write the setup state file: %w", err)
	}
	return state, nil
}

// read reads the file through file. A path that is not a regular file is not
// read. A missing file gives an error that wraps fs.ErrNotExist. A file that
// does not decode, or that is too large, gives a *store.DamagedError, and a
// file that cannot be read gives a *store.NotReadError.
func (st *setupStore) read(file *store.File) (apitypes.SetupState, error) {
	// A link or another path that is not a regular file is not read. Any other
	// Lstat error goes on to the read, which says whether the file can be read.
	info, err := os.Lstat(st.path)
	if err == nil && !info.Mode().IsRegular() {
		return apitypes.SetupState{}, errSetupNotFile
	}
	var state apitypes.SetupState
	err = file.Read(func(data []byte) error {
		var err error
		state, err = parseSetup(data)
		return err
	})
	return state, err
}

// parseSetup decodes the setup state file. A file of another version, or one
// that names a step this Spork does not know, or a step twice, has no state.
func parseSetup(data []byte) (apitypes.SetupState, error) {
	var file setupFile
	if err := json.Unmarshal(data, &file); err != nil {
		return apitypes.SetupState{}, fmt.Errorf("read the setup state file: %w", err)
	}
	if file.Version != setupFileVersion {
		return apitypes.SetupState{}, fmt.Errorf("read the setup state file: it has the version %d, and this Spork reads the version %d", file.Version, setupFileVersion)
	}
	// A step name that this Spork does not know means the file was written
	// by another version. The whole file then counts as no choice.
	ordered, ok := orderSetupSteps(file.Skipped)
	if !ok {
		return apitypes.SetupState{}, errors.New("read the setup state file: it names a step that this Spork does not know, or a step twice")
	}
	state := file.SetupState
	state.Skipped = ordered
	return state, nil
}

// emptySetupState is the state of a person who made no choice.
func emptySetupState() apitypes.SetupState {
	return apitypes.SetupState{Skipped: []apitypes.SetupStep{}}
}

// orderSetupSteps returns the steps in the order of setupOrder. It returns
// false when a step is not known or is named twice. The steps are not
// changed.
func orderSetupSteps(steps []apitypes.SetupStep) ([]apitypes.SetupStep, bool) {
	seen := make(map[apitypes.SetupStep]bool, len(steps))
	for _, step := range steps {
		if !knownSetupStep(step) || seen[step] {
			return nil, false
		}
		seen[step] = true
	}
	ordered := make([]apitypes.SetupStep, 0, len(steps))
	for _, step := range setupOrder {
		if seen[step] {
			ordered = append(ordered, step)
		}
	}
	return ordered, true
}

// knownSetupStep reports whether a step is one of the steps of setup.
func knownSetupStep(step apitypes.SetupStep) bool {
	for _, known := range setupOrder {
		if step == known {
			return true
		}
	}
	return false
}

// handleSetup sends the choices that the person made in setup.
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, s.setup.get())
}

// handleSetupPut replaces the choices of setup. The body must name known
// steps, each at most once, and at most as many as there are steps.
func (s *Server) handleSetupPut(w http.ResponseWriter, r *http.Request) {
	var in apitypes.SetupRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	if len(in.Skipped) > len(setupOrder) {
		WriteError(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
			fmt.Sprintf("Setup has %d steps, so it names at most %d skipped steps.", len(setupOrder), len(setupOrder)))
		return
	}
	for _, step := range in.Skipped {
		if !knownSetupStep(step) {
			WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
				"A skipped step is not a step of setup.", map[string]any{"step": string(step)})
			return
		}
	}
	ordered, ok := orderSetupSteps(in.Skipped)
	if !ok {
		WriteError(w, http.StatusBadRequest, apitypes.CodeInvalidRequest, "A step is named more than once.")
		return
	}
	state, err := s.setup.save(in, ordered)
	if err != nil {
		writeFailure(w, err, "Spork could not save the setup state.")
		return
	}
	WriteJSON(w, http.StatusOK, state)
}
