package basaltpack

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

// TestReadRealModels reads the packs of real folders through Read. It runs
// only when the environment variable SPORK_TEST_MODEL_DIRS names the
// folders. CI does not set it.
//
// The test reads headers only: Read takes the header region of the first
// part, the header of each later part and the meta section, and never the
// weights. It prints counts, and for a failure the number of the read and
// the kind of the error. It prints the base name of that file only when
// SPORK_TEST_MODEL_NAMES is also set to 1, so that a developer can find the
// file on their own machine. It never prints a full path.
func TestReadRealModels(t *testing.T) {
	roots := filepath.SplitList(os.Getenv(realDirsEnv))
	if len(roots) == 0 {
		t.Skipf("%s is not set", realDirsEnv)
	}
	report := readRealModels(t.Context(), roots, realNames())
	t.Logf("pack files: %d read, %d complete, %d not complete, %d later parts or not packs, %d failed (%d folder entries)",
		report.read, report.complete, report.incomplete, report.foreign, len(report.failures), report.entries)
	for _, fact := range slices.Sorted(maps.Keys(report.facts)) {
		t.Logf("%s: %d", fact, report.facts[fact])
	}
	for _, failure := range report.failures {
		t.Error(failure)
	}
}

// readRealModels walks the folders, to a fixed depth and a fixed number of
// entries, and reads every pack file that it finds. With names set, the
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
			if strings.EqualFold(filepath.Ext(entry.Name()), packExt) {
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
	case errors.Is(err, ErrNotPack), errors.Is(err, ErrNotFirstPart):
		// The walk also meets the later parts of each pack.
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
	r.facts[fmt.Sprintf("format version %d", info.Version)]++
	r.facts["quantisation from "+string(info.QuantOrigin)]++
	r.facts["chat template settled by "+string(info.ChatTemplateOrigin)]++
	if len(info.Parts) > 1 {
		r.facts["packs in more than one part"]++
	}
	for _, p := range info.Parts[1:] {
		switch {
		case p.Mismatch != MismatchNone:
			r.facts["later parts with another header: "+string(p.Mismatch)]++
		case !p.Present:
			r.facts["later parts that are missing"]++
		case p.DiskBytes != p.StatedBytes:
			r.facts["later parts with another size"]++
		default:
			r.facts["later parts that match"]++
		}
	}
	if info.HasVision {
		r.facts["vision"]++
	}
	if len(info.Drafters) > 0 {
		r.facts["drafter"]++
	}
	if info.HasChatTemplate {
		r.facts["chat template"]++
	}
	meta := info.Meta
	if meta == nil {
		r.facts["no meta section read"]++
		return
	}
	for fact, stated := range map[string]bool{
		"meta: name":             meta.Name != "",
		"meta: architecture":     meta.Architecture != "",
		"meta: context length":   meta.ContextLength > 0,
		"meta: licence":          meta.License != (License{}),
		"meta: sources":          len(meta.Sources) > 0,
		"meta: GGUF keys":        len(meta.KV) > 0,
		"meta: GGUF keys cut":    meta.KVCut > 0,
		"meta: sampling default": meta.Sampling != (Sampling{}),
	} {
		if stated {
			r.facts[fact]++
		}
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
	one := onePartPack(t).build()[0]
	three := threePartPack(t).build()
	root := t.TempDir()
	deep := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	// A pack whose GGUF keys have a value that the reader does not hold.
	cut := testPack{version: 3, sections: []testSection{{name: "meta", data: []byte(`{"gguf_kv":{"general.architecture":"wren","wren.block_count":1e999}}`)}}}.build()[0]
	files := map[string][]byte{
		filepath.Join(root, "Tern-9B-NVFP4.basalt"):   one,
		filepath.Join(root, "Wren-3B-NVFP4.basalt"):   cut,
		filepath.Join(deep, "Osprey-70B-01.BASALT"):   three[0],
		filepath.Join(deep, "Osprey-70B-02.BASALT"):   three[1],
		filepath.Join(deep, "Osprey-70B-03.BASALT"):   three[0],
		filepath.Join(deep, "notes.basalt"):           []byte("not a pack"),
		filepath.Join(deep, "Heron-12B-MXFP8.basalt"): one[:headerSize+10],
		filepath.Join(deep, "readme.txt"):             []byte("text"),
	}
	for path, data := range files {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	roots := []string{root, filepath.Join(root, "none")}
	report := readRealModels(t.Context(), roots, false)
	// The file with the name of part 3 is a copy of part 1: Read takes it
	// as the first part of a pack, and the pack is not complete.
	if report.read != 7 || report.complete != 2 || report.incomplete != 2 || report.foreign != 2 {
		t.Errorf("report = %+v, want 7 read, 2 complete, 2 not complete, 2 later parts or not packs", report)
	}
	// The walk reads the two packs of the root first, in the order of their
	// names. The failure is the third read.
	if want := []string{"file 3: truncated"}; !slices.Equal(report.failures, want) {
		t.Errorf("failures = %q, want %q", report.failures, want)
	}
	for fact, want := range map[string]int{
		"later parts that match":                       1,
		"later parts with another header: pack ID":     0,
		"later parts with another header: part number": 1,
		"later parts that are missing":                 2,
		"folders that cannot be listed":                1,
		"meta: GGUF keys":                              4,
		"meta: GGUF keys cut":                          1,
	} {
		if report.facts[fact] != want {
			t.Errorf("fact %q = %d, want %d (facts: %v)", fact, report.facts[fact], want, report.facts)
		}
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
	if want := []string{"file 3 (Heron-12B-MXFP8.basalt): truncated"}; !slices.Equal(named.failures, want) {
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
