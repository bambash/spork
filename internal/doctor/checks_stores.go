package doctor

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/store"
)

// storeStateNames are the files of the state folder that the stores of Spork
// read and write whole. The packages that own them are above this one in the
// dependency rules, so this package cannot import them. A test in internal/daemon
// fails when a package moves its file to another name.
var storeStateNames = []string{
	"prep.json",                 // internal/prep
	"engines.json",              // internal/enginemgr, FileName
	"model-settings.json",       // internal/fleet, savedSettingsFile
	"model-facts.json",          // internal/fleet, factsFile
	"setup.json",                // internal/api, setupFileName
	"notifications.json",        // internal/notify, FileName
	"downloads.json",            // internal/daemon, the download state
	"keys.json",                 // internal/gateway, keysFileName
	"keys-used.json",            // internal/gateway, usedFileName
	"model-use.json",            // internal/daemon, modelUseFile
	"integrations-journal.json", // internal/integrations, journalName
	journalName,                 // this package: the doctor journal
}

// storesAsidePrefix is the start of the name of a state file that a store moved
// aside. The file of the fleet has its own check, and its prefix is left out.
const storesAsidePrefix = ".unreadable-"

// storesReadable reports whether the files of the stores can be read. It does
// not change any file, and it never fails the run: a file that cannot be read
// is a warning, because a held file is a passing state. The reads run side by
// side, so a held file costs about one wait in all. The content of each file is
// dropped at once: no check decodes, logs or shows it.
func storesReadable(layout config.Layout) Check {
	return Check{
		ID: "stores-readable", Title: "The files of Spork are readable", Group: GroupSpork,
		Run: func(context.Context) Result {
			paths := make([]string, 0, len(storeStateNames)+1)
			for _, name := range storeStateNames {
				paths = append(paths, filepath.Join(layout.StateDir(), name))
			}
			paths = append(paths, layout.SessionsFile())
			unread := readAll(paths)

			var evidence []apitypes.DoctorEvidence
			for _, u := range unread {
				evidence = append(evidence,
					apitypes.DoctorEvidence{Label: "file", Value: homeName(layout, u.path)},
					apitypes.DoctorEvidence{Label: "error", Value: unreadCause(u.err).Error()})
			}
			if len(unread) > 0 {
				return Result{Status: apitypes.DoctorWarn,
					Summary:     "Spork cannot read " + strconv.Itoa(len(unread)) + " of its files.",
					Explanation: "Spork does not change these files until it can read them. Close the program that holds them, or check their access rights. Do not delete them.",
					Evidence:    evidence}
			}

			aside := asideNames(layout)
			if len(aside) > 0 {
				var named []apitypes.DoctorEvidence
				for _, name := range aside {
					named = append(named, apitypes.DoctorEvidence{Label: "file", Value: filepath.Join("state", name)})
				}
				return Result{Status: apitypes.DoctorWarn,
					Summary:     "Spork moved a damaged file aside.",
					Explanation: "Spork started that list again from empty. Delete the file that is named here when you do not need it.",
					Evidence:    named}
			}
			return Result{Status: apitypes.DoctorOK, Summary: "Spork can read its files."}
		},
	}
}

// unreadFile is a file that a read could not read, with the cause.
type unreadFile struct {
	path string
	err  error
}

// readAll reads each path at the same time, drops the content, and returns the
// files that exist and were not read. A missing file counts as readable.
func readAll(paths []string) []unreadFile {
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		out []unreadFile
	)
	for _, p := range paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.ReadFile(p)
			if err == nil || errors.Is(err, fs.ErrNotExist) {
				return
			}
			mu.Lock()
			out = append(out, unreadFile{path: p, err: err})
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// asideNames returns the names of the files that a store moved aside, in the
// state folder. A folder that does not exist has none. The fleet's files are
// left out: the fleet-state check names them.
func asideNames(layout config.Layout) []string {
	entries, err := os.ReadDir(layout.StateDir())
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.Contains(name, storesAsidePrefix) || strings.HasPrefix(name, fleetAsidePrefix) {
			continue
		}
		names = append(names, name)
	}
	return names
}

// homeName returns the name of a file inside the home folder, such as
// state\prep.json. It never holds the folder of the home.
func homeName(layout config.Layout, path string) string {
	rel, err := filepath.Rel(layout.Home, path)
	if err != nil {
		return filepath.Base(path)
	}
	return rel
}
