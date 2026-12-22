package doctor

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/store"
)

// storeStateNames are the files of the state folder that the stores of Spork
// read and write whole. The packages that own them are above this one in the
// dependency rules, so this package keeps a copy of each name. The comment on
// each name is the constant that holds it in its package. A test compares the
// names with the source of the packages.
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

// readsAtOnce is how many files the check reads at the same time. A usage
// history can hold thousands of day files, so the check runs a fixed number of
// readers and does not start one for each file.
const readsAtOnce = 8

// maxNamedFiles is how many files the evidence names. The rest are counted.
const maxNamedFiles = 20

// readBudget is how long the reads of one run wait, all together, for files
// that another program holds. One held file is tried again for about one
// second. Many held files would each take that long, and the run would end at
// its time limit with no file named. After the budget, each file gets one try.
const readBudget = 2 * time.Second

// readFunc reads a file as store.ReadFileContext does: at least one try, and
// further tries for a held file until ctx ends.
type readFunc func(ctx context.Context, path string) ([]byte, error)

// The usage history has one file for each day: usage-YYYY-MM-DD.jsonl in the
// history folder, as internal/usage names it.
const (
	usageDayPrefix = "usage-"
	usageDaySuffix = ".jsonl"
	usageDayLayout = "2006-01-02"
)

// storesAsidePrefix is the start of the name of a state file that a store moved
// aside. The file of the fleet has its own check, and its prefix is left out.
const storesAsidePrefix = ".unreadable-"

// storesReadable reports whether the files of the stores can be read. It does
// not change any file, and it never fails the run: a file that cannot be read
// is a warning, because a held file is a passing state. The waits for held
// files share one budget, so many held files cost about as much as one. The
// content of each file is dropped at once: no check decodes, logs or shows it.
func storesReadable(layout config.Layout) Check {
	return storesReadableWith(layout, os.ReadDir, store.ReadFileContext, readBudget)
}

// storesReadableWith is storesReadable with the listing of a folder, the read
// of a file and the budget of the waits as arguments. A test gives a listing
// that fails, or a read that reports a held file.
func storesReadableWith(layout config.Layout, list func(dir string) ([]os.DirEntry, error), read readFunc, budget time.Duration) Check {
	return Check{
		ID: "stores-readable", Title: "The files of Spork are readable", Group: GroupSpork,
		Run: func(ctx context.Context) Result {
			stateEntries, stateErr := folderEntries(list, layout.StateDir())
			historyEntries, historyErr := folderEntries(list, layout.HistoryDir())

			paths := make([]string, 0, len(storeStateNames)+3+len(historyEntries))
			for _, name := range storeStateNames {
				paths = append(paths, filepath.Join(layout.StateDir(), name))
			}
			// The files of the run folder hold secrets. The check reads them and
			// keeps no content.
			paths = append(paths, layout.SessionsFile(), layout.AdminTokenFile(), layout.WorkbenchPasswordFile())
			for _, e := range historyEntries {
				// A folder with the name of a day file cannot be read, so it counts.
				if isUsageDay(e.Name()) {
					paths = append(paths, filepath.Join(layout.HistoryDir(), e.Name()))
				}
			}
			unread := readAll(ctx, paths, read, budget)
			if ctx.Err() != nil {
				// The run was told to stop, so some files had one try or none.
				// The result would name files that are only slow.
				return Result{Status: apitypes.DoctorWarn,
					Summary: "The check stopped before it had read every file, so Spork cannot tell."}
			}
			aside := asideNames(stateEntries)

			if len(unread) > 0 {
				evidence := append(unreadEvidence(layout, unread), namesEvidence(aside)...)
				return Result{Status: apitypes.DoctorWarn,
					Summary:     "Spork cannot read " + strconv.Itoa(len(unread)) + " of its files.",
					Explanation: "Spork does not change these files until it can read them. Close the program that holds them, or check their access rights. Do not delete them.",
					Evidence:    evidence}
			}
			if stateErr != nil || historyErr != nil {
				var evidence []apitypes.DoctorEvidence
				if stateErr != nil {
					evidence = append(evidence, apitypes.DoctorEvidence{Label: "folder", Value: "state"},
						apitypes.DoctorEvidence{Label: "error", Value: unreadCause(stateErr).Error()})
				}
				if historyErr != nil {
					evidence = append(evidence, apitypes.DoctorEvidence{Label: "folder", Value: "history"},
						apitypes.DoctorEvidence{Label: "error", Value: unreadCause(historyErr).Error()})
				}
				return Result{Status: apitypes.DoctorWarn,
					Summary:     "Spork cannot list a folder of its files.",
					Explanation: "Spork cannot look for the files that it moved aside, or for the usage history. Check that your account can read the home folder.",
					Evidence:    evidence}
			}
			if len(aside) > 0 {
				return Result{Status: apitypes.DoctorWarn,
					Summary:     "Spork moved a damaged file aside.",
					Explanation: "Spork started that list again from empty. Delete the file that is named here when you do not need it.",
					Evidence:    namesEvidence(aside)}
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

// readAll reads each path with a fixed number of readers, drops the content,
// and returns the files that exist and were not read. A missing file counts as
// readable.
//
// The waits for held files end when the budget ends, or when ctx ends. From
// then on a file gets one try, so every file is tried and a file that is still
// held is named. When ctx ends, the files that no reader has taken are left
// out, and the caller must not use the result.
func readAll(ctx context.Context, paths []string, read readFunc, budget time.Duration) []unreadFile {
	waits, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	jobs := make(chan string)
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		out []unreadFile
	)
	for range readsAtOnce {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				_, err := read(waits, p)
				if err == nil || errors.Is(err, fs.ErrNotExist) {
					continue
				}
				mu.Lock()
				out = append(out, unreadFile{path: p, err: err})
				mu.Unlock()
			}
		}()
	}
feed:
	for _, p := range paths {
		select {
		case jobs <- p:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	slices.SortFunc(out, func(a, b unreadFile) int { return strings.Compare(a.path, b.path) })
	return out
}

// unreadEvidence names the files that were not read, at most maxNamedFiles of
// them, and counts the rest. The cause of each file comes after its name.
func unreadEvidence(layout config.Layout, unread []unreadFile) []apitypes.DoctorEvidence {
	var out []apitypes.DoctorEvidence
	for i, u := range unread {
		if i == maxNamedFiles {
			break
		}
		out = append(out,
			apitypes.DoctorEvidence{Label: "file", Value: homeName(layout, u.path)},
			apitypes.DoctorEvidence{Label: "error", Value: unreadCause(u.err).Error()})
	}
	return append(out, moreEvidence(len(unread))...)
}

// namesEvidence names the files of the state folder that were moved aside, at
// most maxNamedFiles of them, and counts the rest.
func namesEvidence(names []string) []apitypes.DoctorEvidence {
	var out []apitypes.DoctorEvidence
	for i, name := range names {
		if i == maxNamedFiles {
			break
		}
		out = append(out, apitypes.DoctorEvidence{Label: "file", Value: filepath.Join("state", name)})
	}
	return append(out, moreEvidence(len(names))...)
}

// moreEvidence returns the line that counts the files after the named ones, or
// nothing when every file is named.
func moreEvidence(total int) []apitypes.DoctorEvidence {
	if rest := total - maxNamedFiles; rest > 0 {
		return []apitypes.DoctorEvidence{{Label: "more", Value: "and " + strconv.Itoa(rest) + " more"}}
	}
	return nil
}

// folderEntries lists a folder. A folder that does not exist has no entries; a
// folder that cannot be listed is an error, and it is not read as empty.
func folderEntries(list func(dir string) ([]os.DirEntry, error), dir string) ([]os.DirEntry, error) {
	entries, err := list(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}

// asideNames returns the names of the files that a store moved aside, from the
// entries of the state folder. The fleet's files are left out: the fleet-state
// check names them.
func asideNames(entries []os.DirEntry) []string {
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

// isUsageDay reports whether a name in the history folder is the file of one
// day of the usage history.
func isUsageDay(name string) bool {
	day, ok := strings.CutPrefix(name, usageDayPrefix)
	if !ok {
		return false
	}
	day, ok = strings.CutSuffix(day, usageDaySuffix)
	if !ok {
		return false
	}
	_, err := time.Parse(usageDayLayout, day)
	return err == nil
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
