package gguf

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// realDirsEnv names the environment variable that turns on
// TestReadRealModels. It holds folders, separated like a path list.
const realDirsEnv = "SPORK_TEST_MODEL_DIRS"

// realNamesEnv names the environment variable that lets TestReadRealModels
// print the base name of a file that it failed on.
const realNamesEnv = "SPORK_TEST_MODEL_NAMES"

// realNames reports whether the developer lets the test print base names:
// the variable is 1.
func realNames() bool {
	return os.Getenv(realNamesEnv) == "1"
}

// Limits of the walk over real folders.
const (
	realMaxDepth   = 8      // folders below a root
	realMaxEntries = 100000 // folder entries looked at
	realMaxReads   = 5000   // files given to Read
	realReadTime   = 30 * time.Second
)

// errPanic stands for a panic of the reader.
var errPanic = errors.New("panic")

// realReport is what a walk over real folders found. It holds counts and,
// for a failure, the number of the read and the kind of the error. It holds
// the base name of a file only when names is set, and never a full path.
type realReport struct {
	// names lets a failure hold the base name of the file.
	names      bool
	entries    int
	read       int
	complete   int
	incomplete int
	foreign    int
	facts      map[string]int
	failures   []string
}

// TestReadRealModels reads the GGUF files of real folders through Read. It
// runs only when the environment variable SPORK_TEST_MODEL_DIRS names the
// folders. CI does not set it.
//
// The test reads headers only: Read takes the header, the key-value block and
// the tensor table of a file and never the tensor data. It prints counts, and
// for a failure the number of the read and the kind of the error. It prints
// the base name
// of that file only when SPORK_TEST_MODEL_NAMES is also set to 1, so that a
// developer can find the file on their own machine. It never prints a full
// path.
func TestReadRealModels(t *testing.T) {
	roots := filepath.SplitList(os.Getenv(realDirsEnv))
	if len(roots) == 0 {
		t.Skipf("%s is not set", realDirsEnv)
	}
	report := readRealModels(t.Context(), roots, realNames())
	t.Logf("GGUF files: %d read, %d complete, %d not complete, %d not GGUF, %d failed (%d folder entries)",
		report.read, report.complete, report.incomplete, report.foreign, len(report.failures), report.entries)
	for _, fact := range slices.Sorted(maps.Keys(report.facts)) {
		t.Logf("%s: %d", fact, report.facts[fact])
	}
	for _, failure := range report.failures {
		t.Error(failure)
	}
}

// readRealModels walks the folders, to a fixed depth and a fixed number of
// entries, and reads every GGUF file that it finds. With names set, the
// report holds the base name of a file that a read failed on.
func readRealModels(ctx context.Context, roots []string, names bool) realReport {
	report := realReport{names: names, facts: make(map[string]int)}
	type folder struct {
		path  string
		depth int
	}
	var todo []folder
	for _, root := range roots {
		todo = append(todo, folder{path: root})
	}
	for len(todo) > 0 && report.entries < realMaxEntries && report.read < realMaxReads {
		dir := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		entries, err := os.ReadDir(dir.path)
		if err != nil {
			report.facts["folders that cannot be listed"]++
			continue
		}
		for _, entry := range entries {
			if report.entries++; report.entries > realMaxEntries || report.read >= realMaxReads {
				report.facts["walks cut at the limit"]++
				break
			}
			path := filepath.Join(dir.path, entry.Name())
			if entry.IsDir() {
				if dir.depth < realMaxDepth {
					todo = append(todo, folder{path: path, depth: dir.depth + 1})
				}
				continue
			}
			if strings.EqualFold(filepath.Ext(entry.Name()), ggufExt) {
				report.readOne(ctx, path)
			}
		}
	}
	return report
}

// readOne reads one file with a time limit and adds the result to the
// report.
func (r *realReport) readOne(ctx context.Context, path string) {
	ctx, cancel := context.WithTimeout(ctx, realReadTime)
	defer cancel()
	r.read++
	info, err := guarded(func() (*Info, error) { return Read(ctx, path) })
	switch {
	case err == nil:
	case errors.Is(err, ErrNotGGUF):
		r.foreign++
		return
	default:
		r.failures = append(r.failures, r.failure(path, err))
		return
	}
	if info.Complete() {
		r.complete++
	} else {
		r.incomplete++
	}
	r.facts["kind "+string(info.Kind)]++
	r.facts["quantisation from "+string(info.QuantOrigin)]++
	if info.Quant != "" && info.NameQuant != "" && info.Quant != info.NameQuant {
		r.facts["quantisation of the header differs from the file name"]++
	}
	if info.SplitCount > 1 {
		r.facts["files of a split set"]++
	}
	if info.Architecture != "" {
		r.facts["architecture stated"]++
	}
	if info.ContextLength > 0 {
		r.facts["context length stated"]++
	}
	if info.HasChatTemplate {
		r.facts["chat template"]++
	}
	this := info.Files[0]
	if len(info.Files) > 1 {
		this = info.Files[info.SplitNo]
	}
	if !this.StatedExact {
		r.facts["size is a lower limit"]++
	}
}

// failure returns the line of the report for the file at path, which the
// read with the number r.read failed on. The line holds the number and the
// kind of the error. It holds the base name of the file only when the report
// may hold names.
func (r *realReport) failure(path string, err error) string {
	if r.names {
		return fmt.Sprintf("file %d (%s): %s", r.read, filepath.Base(path), errorKind(err))
	}
	return fmt.Sprintf("file %d: %s", r.read, errorKind(err))
}

// guarded runs read and turns a panic into an error.
func guarded(read func() (*Info, error)) (info *Info, err error) {
	defer func() {
		if recover() != nil {
			info, err = nil, errPanic
		}
	}()
	return read()
}

// errorKind names the kind of an error of Read. It does not return the text
// of the error, which can hold a path.
func errorKind(err error) string {
	switch {
	case errors.Is(err, errPanic):
		return "panic"
	case errors.Is(err, context.DeadlineExceeded):
		return "time limit"
	case errors.Is(err, ErrUnsupportedVersion):
		return "unsupported version"
	case errors.Is(err, ErrTruncated):
		return "truncated"
	case errors.Is(err, ErrCorrupt):
		return "corrupt"
	}
	return "other error"
}

// The walk is tested on a folder that the test builds, so CI runs its code.
func TestRealModelsWalk(t *testing.T) {
	model := modelFile(3).bytes()
	root := t.TempDir()
	deep := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		filepath.Join(root, "Tern-9B-Q4_K_M.gguf"):                   model,
		filepath.Join(deep, "Osprey-70B-Q4_K_M-00002-of-00003.GGUF"): shardFile(1, 3).bytes(),
		filepath.Join(deep, "notes.gguf"):                            []byte("not a model"),
		filepath.Join(deep, "Heron-12B-Q8_0.gguf"):                   model[:len(model)/2],
		filepath.Join(deep, "readme.txt"):                            []byte("text"),
	}
	for path, data := range files {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	roots := []string{root, filepath.Join(root, "none")}
	report := readRealModels(t.Context(), roots, false)
	if report.read != 4 || report.complete != 1 || report.incomplete != 1 || report.foreign != 1 {
		t.Errorf("report = %+v, want 4 read, 1 complete, 1 not complete, 1 not GGUF", report)
	}
	// The walk reads the file of the root first. The failure is the second
	// read: the first file of the deep folder in the order of the names.
	if want := []string{"file 2: truncated"}; !slices.Equal(report.failures, want) {
		t.Errorf("failures = %q, want %q", report.failures, want)
	}
	if report.facts["kind model"] != 2 || report.facts["folders that cannot be listed"] != 1 {
		t.Errorf("facts = %v", report.facts)
	}
	// Without the word of the developer, a failure holds no name of a file,
	// and no line of the report holds a path.
	for _, line := range report.failures {
		for path := range files {
			if name := filepath.Base(path); strings.Contains(line, strings.TrimSuffix(name, filepath.Ext(name))) {
				t.Errorf("a failure holds the name of a file: %q", line)
			}
		}
	}
	for _, line := range append(slices.Collect(maps.Keys(report.facts)), report.failures...) {
		if strings.Contains(line, root) || strings.ContainsAny(line, `/\`) {
			t.Errorf("the report holds a path: %q", line)
		}
	}

	// With names, a failure also holds the base name of the file, and still
	// no path.
	named := readRealModels(t.Context(), roots, true)
	if want := []string{"file 2 (Heron-12B-Q8_0.gguf): truncated"}; !slices.Equal(named.failures, want) {
		t.Errorf("failures with names = %q, want %q", named.failures, want)
	}
	if named.read != report.read || named.complete != report.complete || !maps.Equal(named.facts, report.facts) {
		t.Errorf("the report with names = %+v, want the counts of %+v", named, report)
	}
	for _, line := range named.failures {
		if strings.Contains(line, root) || strings.ContainsAny(line, `/\`) {
			t.Errorf("the report with names holds a path: %q", line)
		}
	}
}

// Only the value 1 lets the test print names.
func TestRealNames(t *testing.T) {
	for value, want := range map[string]bool{"": false, "0": false, "true": false, "yes": false, "01": false, "11": false, "1": true} {
		t.Setenv(realNamesEnv, value)
		if got := realNames(); got != want {
			t.Errorf("%s=%q: names = %v, want %v", realNamesEnv, value, got, want)
		}
	}
}

func TestErrorKind(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{errPanic, "panic"},
		{fmt.Errorf("read: %w", context.DeadlineExceeded), "time limit"},
		{fmt.Errorf("%w: version 9", ErrUnsupportedVersion), "unsupported version"},
		{fmt.Errorf("%w: cut", ErrTruncated), "truncated"},
		{fmt.Errorf("%w: bad", ErrCorrupt), "corrupt"},
		{os.ErrPermission, "other error"},
	}
	for _, tt := range tests {
		if got := errorKind(tt.err); got != tt.want {
			t.Errorf("errorKind(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

func TestGuardedTurnsAPanicIntoAnError(t *testing.T) {
	info, err := guarded(func() (*Info, error) { panic("the reader failed") })
	if info != nil || !errors.Is(err, errPanic) {
		t.Errorf("guarded = %v, %v, want the panic error", info, err)
	}
}
