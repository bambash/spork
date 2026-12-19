package checkpoint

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
// print the name of a folder that it failed on.
const realNamesEnv = "SPORK_TEST_MODEL_NAMES"

// realNames reports whether the developer lets the test print names: the
// variable is 1.
func realNames() bool {
	return os.Getenv(realNamesEnv) == "1"
}

// Limits of the walk over real folders.
const (
	realMaxDepth   = 8      // folders below a root
	realMaxEntries = 100000 // folder entries looked at
	realMaxReads   = 5000   // folders given to Read
	realReadTime   = 30 * time.Second
)

// errPanic stands for a panic of the reader.
var errPanic = errors.New("panic")

// realReport is what a walk over real folders found. It holds counts and,
// for a failure, the number of the read and the kind of the error. It holds
// the name of a folder only when names is set, and never a full path.
type realReport struct {
	// names lets a failure hold the name of the folder.
	names      bool
	entries    int
	read       int
	complete   int
	incomplete int
	foreign    int
	facts      map[string]int
	failures   []string
}

// TestReadRealModels reads the checkpoint folders of real folders through
// Read. It runs only when the environment variable SPORK_TEST_MODEL_DIRS
// names the folders. CI does not set it.
//
// The test reads headers only: Read takes the JSON files of a folder and the
// header of each weight file, and never the tensor data. It prints counts,
// and for a failure the number of the read and the kind of the error. It
// prints the name of that folder only when SPORK_TEST_MODEL_NAMES is also
// set to 1, so that a developer can find the folder on their own machine. It
// never prints a full path.
func TestReadRealModels(t *testing.T) {
	roots := filepath.SplitList(os.Getenv(realDirsEnv))
	if len(roots) == 0 {
		t.Skipf("%s is not set", realDirsEnv)
	}
	report := readRealModels(t.Context(), roots, realNames())
	t.Logf("folders with a config.json: %d read, %d complete, %d not complete, %d not checkpoints, %d failed (%d folder entries)",
		report.read, report.complete, report.incomplete, report.foreign, len(report.failures), report.entries)
	for _, fact := range slices.Sorted(maps.Keys(report.facts)) {
		t.Logf("%s: %d", fact, report.facts[fact])
	}
	for _, failure := range report.failures {
		t.Error(failure)
	}
}

// readRealModels walks the folders, to a fixed depth and a fixed number of
// entries, and reads every folder that holds a config.json. It does not walk
// into a link. With names set, the report holds the name of a folder that a
// read failed on.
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
		hasConfig := false
		for _, entry := range entries {
			if report.entries++; report.entries > realMaxEntries {
				break
			}
			switch {
			case entry.IsDir():
				if dir.depth < realMaxDepth {
					todo = append(todo, folder{path: filepath.Join(dir.path, entry.Name()), depth: dir.depth + 1})
				}
			case entry.Name() == configName:
				hasConfig = true
			}
		}
		if hasConfig {
			report.readOne(ctx, dir.path)
		}
	}
	if len(todo) > 0 {
		report.facts["walks cut at the limit"]++
	}
	return report
}

// readOne reads one folder with a time limit and adds the result to the
// report.
func (r *realReport) readOne(ctx context.Context, dir string) {
	ctx, cancel := context.WithTimeout(ctx, realReadTime)
	defer cancel()
	r.read++
	info, err := guarded(func() (*Info, error) { return Read(ctx, dir) })
	switch {
	case err == nil:
	case errors.Is(err, ErrNotCheckpoint):
		r.foreign++
		return
	case errors.Is(err, ErrNotSafetensors):
		// A weight file of another kind, such as the text that stands for a
		// file that was not downloaded.
		r.foreign++
		r.facts["folders with a weight file that is not safetensors"]++
		return
	default:
		r.failures = append(r.failures, r.failure(dir, err))
		return
	}
	if info.Complete() {
		r.complete++
	} else {
		r.incomplete++
	}
	fact := func(name string, is bool) {
		if is {
			r.facts[name]++
		}
	}
	missing, truncated := false, false
	for _, shard := range info.Shards {
		missing = missing || !shard.Present
		truncated = truncated || shard.Truncated
	}
	fact("index", info.HasIndex)
	fact("a shard is missing", missing)
	fact("a shard is truncated", truncated)
	fact("other weight files", len(info.OtherWeights) > 0)
	fact("stated size differs from the size on disk", info.Complete() && info.StatedBytes != info.DiskBytes)
	fact("custom code required", info.CustomCode.Required)
	fact("Python files without an auto_map", !info.CustomCode.Required && len(info.CustomCode.PythonFiles) > 0)
	fact("context length stated", info.ContextLength > 0)
	fact("chat template", info.HasChatTemplate)
	fact("config values cut", info.ConfigCut > 0)
	r.facts["vision part: "+string(info.VisionOrigin)]++
	r.facts["quantisation: "+string(info.QuantOrigin)]++
	r.facts["dtype: "+string(info.DTypeOrigin)]++
	for _, key := range fitModelKeys() {
		fact("config states "+key, statesKey(info.Config, key))
	}
}

// failure returns the line of the report for the folder dir, which the read
// with the number r.read failed on. The line holds the number and the kind
// of the error. It holds the name of the folder only when the report may
// hold names.
func (r *realReport) failure(dir string, err error) string {
	if r.names {
		return fmt.Sprintf("folder %d (%s): %s", r.read, folderLabel(dir), errorKind(err))
	}
	return fmt.Sprintf("folder %d: %s", r.read, errorKind(err))
}

// fitModelKeys names the values of config.json that a model of the memory of
// a checkpoint needs.
func fitModelKeys() [7]string {
	return [7]string{"num_hidden_layers", "num_attention_heads", "num_key_value_heads", "hidden_size", "head_dim", "sliding_window", "layer_types"}
}

// statesKey reports whether the values hold key, at the top level or in a
// config.
func statesKey(values Values, key string) bool {
	for name := range values {
		if name == key || strings.HasSuffix(name, "."+key) {
			return true
		}
	}
	return false
}

// folderLabel names a checkpoint folder in the report with one name of its
// path. That is the name of the folder. A model cache keeps a checkpoint in
// a folder that is named after a revision, under "snapshots" in the folder
// of the model: there the name of the model folder says which model it is.
func folderLabel(dir string) string {
	if parent := filepath.Dir(dir); filepath.Base(parent) == "snapshots" {
		return filepath.Base(filepath.Dir(parent))
	}
	return filepath.Base(dir)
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
	case errors.Is(err, ErrTruncated):
		return "truncated"
	case errors.Is(err, ErrCorrupt):
		return "corrupt"
	}
	return "other error"
}

// The walk is tested on a folder that the test builds, so CI runs its code.
func TestRealModelsWalk(t *testing.T) {
	root := t.TempDir()
	whole := weightFile(nil, ternShardOne()...)
	folders := map[string]map[string][]byte{
		"tern": ternFolder(),
		// A checkpoint as a model cache keeps it, with a damaged weight file.
		filepath.Join("hub", "models--acme--heron", "snapshots", "0123abcd"): {
			"config.json":       []byte(`{"model_type": "heron"}`),
			"model.safetensors": rawWeightFile(`{"a":7}`, 0),
		},
		filepath.Join("a", "b", "osprey"): {"config.json": []byte(`{"model_type": "osprey"}`)},
		// A config with a value that the reader does not hold.
		filepath.Join("a", "b", "kite"): {
			"config.json":       []byte(`{"text_config": {"num_hidden_layers": 2, "layer_types": ["full_attention", "sliding_attention"]}, "vision_config": {}, "initializer_range": 1e999}`),
			"model.safetensors": whole[:len(whole)-8],
			"modeling_kite.py":  []byte("# invented\n"),
		},
		filepath.Join("a", "b", "pointer"): {
			"config.json":       []byte(`{}`),
			"model.safetensors": []byte("version https://example.invalid/spec/v1\nsize 123\n"),
		},
		filepath.Join("a", "b", "notes"): {"readme.txt": []byte("text"), "model.safetensors": whole},
	}
	for folder, files := range folders {
		dir := filepath.Join(root, folder)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for name, data := range files {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	roots := []string{root, filepath.Join(root, "none")}
	report := readRealModels(t.Context(), roots, false)
	if report.read != 5 || report.complete != 1 || report.incomplete != 1 || report.foreign != 2 {
		t.Errorf("report = %+v, want 5 read, 1 complete, 1 not complete, 2 not checkpoints", report)
	}
	// The walk takes the last folder of a folder first, in the order of the
	// names: the folder tern, then the folder of the model cache.
	if want := []string{"folder 2: corrupt"}; !slices.Equal(report.failures, want) {
		t.Errorf("failures = %q, want %q", report.failures, want)
	}
	wantFacts := map[string]int{
		"folders that cannot be listed":                      1,
		"folders with a weight file that is not safetensors": 1,
		"index":                            1,
		"a shard is truncated":             1,
		"Python files without an auto_map": 1,
		"vision part: metadata":            1,
		"vision part: unknown":             1,
		"quantisation: unknown":            2,
		"dtype: metadata":                  1,
		"dtype: unknown":                   1,
		"config states hidden_size":        1,
		"config states num_hidden_layers":  1,
		"config states layer_types":        1,
		"config values cut":                1,
	}
	for fact, want := range wantFacts {
		if report.facts[fact] != want {
			t.Errorf("facts[%q] = %d, want %d", fact, report.facts[fact], want)
		}
	}
	// Without the word of the developer, a failure holds no name of a
	// folder, and no line of the report holds a path.
	for _, line := range report.failures {
		for folder := range folders {
			if strings.Contains(line, filepath.Base(folder)) || strings.Contains(line, folderLabel(folder)) {
				t.Errorf("a failure holds the name of a folder: %q", line)
			}
		}
	}
	for _, line := range append(slices.Collect(maps.Keys(report.facts)), report.failures...) {
		if strings.Contains(line, root) || strings.ContainsAny(line, `/\`) {
			t.Errorf("the report holds a path: %q", line)
		}
	}

	// With names, a failure also holds the name of the folder, and still no
	// path.
	named := readRealModels(t.Context(), roots, true)
	if want := []string{"folder 2 (models--acme--heron): corrupt"}; !slices.Equal(named.failures, want) {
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

func TestFolderLabel(t *testing.T) {
	tests := map[string]string{
		filepath.Join("models", "tern-9b"):                                           "tern-9b",
		filepath.Join("hub", "models--acme--heron", "snapshots", "0123abcd"):         "models--acme--heron",
		filepath.Join("hub", "models--acme--heron", "snapshots", "0123abcd", "unet"): "unet",
		"tern-9b": "tern-9b",
	}
	for dir, want := range tests {
		if got := folderLabel(dir); got != want {
			t.Errorf("folderLabel(%q) = %q, want %q", dir, got, want)
		}
	}
}

func TestStatesKey(t *testing.T) {
	values := Values{"hidden_size": int64(16), "text_config.head_dim": int64(8), "thinker_config.text_config.sliding_window": int64(4096), "my_hidden_size": int64(1)}
	for key, want := range map[string]bool{"hidden_size": true, "head_dim": true, "sliding_window": true, "num_hidden_layers": false, "size": false} {
		if got := statesKey(values, key); got != want {
			t.Errorf("statesKey(%q) = %v, want %v", key, got, want)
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
