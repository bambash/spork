package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/enginemgr"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/store"
	"github.com/bambash/spork/internal/version"
)

// closedTestOptions are the names that the fake adapter refuses when it
// restores saved options. The real list is in the vLLM package.
var closedTestOptions = []string{"enable-lora", "trust-remote-cod"}

// optionsEngine is a vLLM-like adapter: a probeEngine that names the files of
// its options and restores saved options. during, when set, runs inside each
// read of the options, so a test can change a file while the read goes on.
type optionsEngine struct {
	*probeEngine
	files  []string
	during func()
}

func (o *optionsEngine) CapabilityFiles(engine.Installation) []string { return o.files }

func (o *optionsEngine) Capabilities(ctx context.Context, inst engine.Installation) (engine.Capabilities, error) {
	if o.during != nil {
		o.during()
	}
	return o.probeEngine.Capabilities(ctx, inst)
}

// RestoreCapabilities is the check of the fake adapter: it refuses a closed
// name and takes no feature or API from the saved lists.
func (o *optionsEngine) RestoreCapabilities(saved engine.Capabilities) (engine.Capabilities, bool) {
	if len(saved.Options) == 0 {
		return engine.Capabilities{}, false
	}
	for _, name := range saved.Options {
		if slices.Contains(closedTestOptions, name) {
			return engine.Capabilities{}, false
		}
	}
	return engine.NewCapabilities(saved.Options, nil, nil), true
}

// savedSetup is one copy of a vLLM-like engine in a temporary folder, with
// its option files and its saved options file.
type savedSetup struct {
	dir   string
	files []string
	eng   *optionsEngine
	file  string
}

// savedCopyInstall is the copy in dir that the setup probes. The version is 1.0.0.
func savedCopyInstall(dir string) engine.Installation {
	return engine.Installation{
		Engine: engine.VLLM, Root: dir, Version: "1.0.0", Health: engine.HealthOK,
		Executable: filepath.Join(dir, ".venv", "Scripts", "vllm.exe"),
	}
}

func newSavedSetup(t *testing.T) savedSetup {
	t.Helper()
	dir := t.TempDir()
	files := []string{filepath.Join(dir, ".venv", "Scripts", "vllm.exe"), filepath.Join(dir, ".venv", "pyvenv.cfg")}
	for _, p := range files {
		putSavedFile(t, p, "first text")
	}
	p := &probeEngine{id: engine.VLLM, copies: map[string]engine.Installation{dir: savedCopyInstall(dir)}}
	return savedSetup{
		dir: dir, files: files, file: filepath.Join(t.TempDir(), savedOptionsName),
		eng: &optionsEngine{probeEngine: p, files: files},
	}
}

// finder returns a finder of the setup that reads and writes the saved
// options file as the program.
func (s savedSetup) finder(program string) *foundInstalls {
	f := newFoundInstallsWith([]engine.Engine{s.eng}, []string{s.dir}, noEnv, testLogger(&syncBuffer{}), "")
	f.optionsFile = s.file
	f.program = program
	return f
}

// editSavedFile changes the saved options file of the setup.
func editSavedFile(t *testing.T, s savedSetup, edit func(file *savedOptions)) {
	t.Helper()
	var file savedOptions
	if err := store.ReadJSON(s.file, &file); err != nil {
		t.Fatal(err)
	}
	edit(&file)
	if err := store.WriteJSON(s.file, file, 0o600); err != nil {
		t.Fatal(err)
	}
}

// putSavedFile writes a file of a test, and fails the test when it cannot.
func putSavedFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// sameCaps reports whether two capabilities hold the same lists.
func sameCaps(a, b engine.Capabilities) bool {
	return slices.Equal(a.Options, b.Options) && slices.Equal(a.Features, b.Features) && slices.Equal(a.APIs, b.APIs)
}

func TestASecondStartDoesNotReadTheOptionsAgain(t *testing.T) {
	ctx := t.Context()
	s := newSavedSetup(t)

	_, caps, err := s.finder("spork:1").Installation(ctx, engine.VLLM)
	if err != nil {
		t.Fatal(err)
	}
	if !caps.HasOption("port") {
		t.Fatalf("capabilities = %+v, want the port option", caps)
	}
	if _, err := os.Stat(s.file); err != nil {
		t.Fatalf("the options were not saved: %v", err)
	}

	_, again, err := s.finder("spork:1").Installation(ctx, engine.VLLM)
	if err != nil {
		t.Fatal(err)
	}
	if s.eng.capsCalls != 1 {
		t.Errorf("the options were read %d times, want 1", s.eng.capsCalls)
	}
	if len(s.eng.probes()) != 2 {
		t.Errorf("the copy was probed %d times, want once in each search", len(s.eng.probes()))
	}
	if !sameCaps(caps, again) {
		t.Errorf("second capabilities = %+v, want %+v", again, caps)
	}
}

// TestTheSavedOptionsAreReadAgain: each case changes one condition of a
// saved copy. wantReads is how many times the options are read in all.
func TestTheSavedOptionsAreReadAgain(t *testing.T) {
	cases := []struct {
		name      string
		program   string // the program of the second start; spork:1 when empty
		change    func(t *testing.T, s savedSetup)
		wantReads int
	}{
		{name: "a file changed", wantReads: 2, change: func(t *testing.T, s savedSetup) {
			putSavedFile(t, s.files[1], "a second text that is longer")
		}},
		{name: "a file changed its change time only", wantReads: 2, change: func(t *testing.T, s savedSetup) {
			old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
			if err := os.Chtimes(s.files[1], old, old); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a file is gone", wantReads: 2, change: func(t *testing.T, s savedSetup) {
			if err := os.Remove(s.files[1]); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "the version changed", wantReads: 2, change: func(t *testing.T, s savedSetup) {
			inst := savedCopyInstall(s.dir)
			inst.Version = "1.0.1"
			s.eng.copies[s.dir] = inst
		}},
		{name: "the executable changed", wantReads: 2, change: func(t *testing.T, s savedSetup) {
			inst := savedCopyInstall(s.dir)
			inst.Executable = filepath.Join(s.dir, ".venv", "Scripts", "other.exe")
			s.eng.copies[s.dir] = inst
		}},
		{name: "the program changed", program: "spork:2", wantReads: 2, change: func(t *testing.T, s savedSetup) {}},
		{name: "the entry is of another engine", wantReads: 2, change: func(t *testing.T, s savedSetup) {
			editSavedFile(t, s, func(file *savedOptions) {
				for i := range file.Copies {
					file.Copies[i].Engine = engine.Basalt
				}
			})
		}},
		{name: "the entry is of another folder", wantReads: 2, change: func(t *testing.T, s savedSetup) {
			editSavedFile(t, s, func(file *savedOptions) {
				for i := range file.Copies {
					file.Copies[i].Root = t.TempDir()
				}
			})
		}},
		{name: "an option name is closed", wantReads: 2, change: func(t *testing.T, s savedSetup) {
			editSavedFile(t, s, func(file *savedOptions) {
				for i := range file.Copies {
					file.Copies[i].Capabilities.Options = append(file.Copies[i].Capabilities.Options, "enable-lora")
				}
			})
		}},
		{name: "an option name is a shortened refused name", wantReads: 2, change: func(t *testing.T, s savedSetup) {
			editSavedFile(t, s, func(file *savedOptions) {
				for i := range file.Copies {
					file.Copies[i].Capabilities.Options = append(file.Copies[i].Capabilities.Options, "trust-remote-cod")
				}
			})
		}},
		{name: "the saved APIs are edited and the adapter ignores them", wantReads: 1, change: func(t *testing.T, s savedSetup) {
			editSavedFile(t, s, func(file *savedOptions) {
				for i := range file.Copies {
					file.Copies[i].Capabilities.APIs = []engine.API{engine.APIOpenAIChat}
				}
			})
		}},
		{name: "the options file is damaged", wantReads: 2, change: func(t *testing.T, s savedSetup) {
			putSavedFile(t, s.file, "{not json")
		}},
		{name: "the options file is of another version", wantReads: 2, change: func(t *testing.T, s savedSetup) {
			putSavedFile(t, s.file, `{"version": 0, "program": "spork:1", "copies": []}`)
		}},
		{name: "an entry holds no options", wantReads: 2, change: func(t *testing.T, s savedSetup) {
			editSavedFile(t, s, func(file *savedOptions) {
				for i := range file.Copies {
					file.Copies[i].Capabilities.Options = nil
				}
			})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s := newSavedSetup(t)
			first, _, err := s.finder("spork:1").Installation(ctx, engine.VLLM)
			if err != nil {
				t.Fatal(err)
			}
			tc.change(t, s)
			program := tc.program
			if program == "" {
				program = "spork:1"
			}
			if _, _, err := s.finder(program).Installation(ctx, engine.VLLM); err != nil {
				t.Fatal(err)
			}
			if s.eng.capsCalls != tc.wantReads {
				t.Errorf("the options were read %d times, want %d (copy %s)", s.eng.capsCalls, tc.wantReads, first.Root)
			}
		})
	}
}

func TestAClosedNameIsReadFreshAndTheReadIsUsed(t *testing.T) {
	ctx := t.Context()
	s := newSavedSetup(t)
	if _, _, err := s.finder("spork:1").Installation(ctx, engine.VLLM); err != nil {
		t.Fatal(err)
	}
	editSavedFile(t, s, func(file *savedOptions) {
		file.Copies[0].Capabilities.Options = append(file.Copies[0].Capabilities.Options, "enable-lora")
	})
	_, caps, err := s.finder("spork:1").Installation(ctx, engine.VLLM)
	if err != nil {
		t.Fatal(err)
	}
	if s.eng.capsCalls != 2 {
		t.Errorf("the options were read %d times, want 2", s.eng.capsCalls)
	}
	if fresh := engine.NewCapabilities([]string{"port"}, nil, nil); !sameCaps(caps, fresh) {
		t.Errorf("capabilities = %+v, want the options of the read %+v", caps, fresh)
	}
}

// TestAnUnreadableFileNamedByTheAdapterSavesNothing: a file that the adapter
// names and that does not exist keeps the options out of the file.
func TestAnUnreadableFileNamedByTheAdapterSavesNothing(t *testing.T) {
	ctx := t.Context()
	s := newSavedSetup(t)
	s.eng.files = append(slices.Clone(s.files), filepath.Join(s.dir, ".venv", "missing.txt"))
	if _, _, err := s.finder("spork:1").Installation(ctx, engine.VLLM); err != nil {
		t.Fatal(err)
	}
	if s.eng.capsCalls != 1 {
		t.Errorf("the options were read %d times, want 1", s.eng.capsCalls)
	}
	if _, err := os.Stat(s.file); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the options were saved with a file missing: %v", err)
	}
}

func TestAFileThatChangesDuringTheReadIsNotSaved(t *testing.T) {
	ctx := t.Context()
	s := newSavedSetup(t)
	s.eng.during = func() {
		if err := os.WriteFile(s.files[1], []byte("a text that changes the size during the read"), 0o600); err != nil {
			t.Error(err)
		}
	}
	if _, _, err := s.finder("spork:1").Installation(ctx, engine.VLLM); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.file); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the options of a read that a file changed in were saved: %v", err)
	}
	s.eng.during = nil
	if _, _, err := s.finder("spork:1").Installation(ctx, engine.VLLM); err != nil {
		t.Fatal(err)
	}
	if s.eng.capsCalls != 2 {
		t.Errorf("the options were read %d times, want 2", s.eng.capsCalls)
	}
}

func TestAnOversizedSavedFileIsReadAgain(t *testing.T) {
	ctx := t.Context()
	s := newSavedSetup(t)
	if _, _, err := s.finder("spork:1").Installation(ctx, engine.VLLM); err != nil {
		t.Fatal(err)
	}
	// Spaces after the JSON make the file larger than the limit, and the file
	// stays valid JSON.
	f, err := os.OpenFile(s.file, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(strings.Repeat(" ", maxSavedOptionsBytes)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.finder("spork:1").Installation(ctx, engine.VLLM); err != nil {
		t.Fatal(err)
	}
	if s.eng.capsCalls != 2 {
		t.Errorf("the options were read %d times, want 2: an oversized file was used", s.eng.capsCalls)
	}
}

func TestACheckDropsTheSavedOptions(t *testing.T) {
	ctx := t.Context()
	s := newSavedSetup(t)
	f := s.finder("spork:1")
	if _, err := f.listCopies(ctx, s.eng); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.Installation(ctx, engine.VLLM); err != nil {
		t.Fatal(err)
	}
	id := enginemgr.RecordID(engine.VLLM, s.dir)
	if _, _, err := f.check(ctx, engine.VLLM, id); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.finder("spork:1").Installation(ctx, engine.VLLM); err != nil {
		t.Fatal(err)
	}
	if s.eng.capsCalls != 2 {
		t.Errorf("the options were read %d times, want 2: the check kept them", s.eng.capsCalls)
	}
}

func TestACheckOfTheKeptCopyReadsTheOptionsAgain(t *testing.T) {
	ctx := t.Context()
	s := newSavedSetup(t)
	f := s.finder("spork:1")
	if _, err := f.listCopies(ctx, s.eng); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.Installation(ctx, engine.VLLM); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Kept(engine.VLLM); !ok {
		t.Fatal("the copy is not kept after its start")
	}
	if _, _, err := f.check(ctx, engine.VLLM, enginemgr.RecordID(engine.VLLM, s.dir)); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Kept(engine.VLLM); ok {
		t.Fatal("the check kept the copy")
	}
	if _, _, err := f.Installation(ctx, engine.VLLM); err != nil {
		t.Fatal(err)
	}
	if s.eng.capsCalls != 2 {
		t.Errorf("the options were read %d times, want 2 (one more after the check)", s.eng.capsCalls)
	}
	if _, err := os.Stat(s.file); err != nil {
		t.Errorf("the options were not saved again: %v", err)
	}
}

func TestACheckOfAnotherCopyKeepsTheKeptCopy(t *testing.T) {
	ctx := t.Context()
	s := newSavedSetup(t)
	other := t.TempDir()
	s.eng.copies[other] = savedCopyInstall(other)
	f := newFoundInstallsWith([]engine.Engine{s.eng}, []string{s.dir, other}, noEnv, testLogger(&syncBuffer{}), "")
	f.optionsFile = s.file
	f.program = "spork:1"
	if _, err := f.listCopies(ctx, s.eng); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.Installation(ctx, engine.VLLM); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.check(ctx, engine.VLLM, enginemgr.RecordID(engine.VLLM, other)); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Kept(engine.VLLM); !ok {
		t.Fatal("a check of another copy forgot the kept copy")
	}
	if _, _, err := f.Installation(ctx, engine.VLLM); err != nil {
		t.Fatal(err)
	}
	if s.eng.capsCalls != 1 {
		t.Errorf("the options were read %d times, want 1", s.eng.capsCalls)
	}
}

func TestACopyThatCannotRunIsSkippedWithSavedOptions(t *testing.T) {
	ctx := t.Context()
	s := newSavedSetup(t)
	if _, _, err := s.finder("spork:1").Installation(ctx, engine.VLLM); err != nil {
		t.Fatal(err)
	}
	broken := savedCopyInstall(s.dir)
	broken.Health = engine.HealthBroken
	broken.Problems = []engine.Problem{{Code: "python_missing", Message: "the Python is gone"}}
	s.eng.copies[s.dir] = broken
	_, _, err := s.finder("spork:1").Installation(ctx, engine.VLLM)
	if !errors.Is(err, fleet.ErrNotInstalled) {
		t.Fatalf("Installation error = %v, want the copy skipped", err)
	}
	if s.eng.capsCalls != 1 {
		t.Errorf("the options were read %d times, want 1", s.eng.capsCalls)
	}
}

func TestAnEngineWithoutFilesIsNotSaved(t *testing.T) {
	ctx := t.Context()
	s := newSavedSetup(t)
	s.eng.files = nil
	for range 2 {
		if _, _, err := s.finder("spork:1").Installation(ctx, engine.VLLM); err != nil {
			t.Fatal(err)
		}
	}
	if s.eng.capsCalls != 2 {
		t.Errorf("the options were read %d times, want 2", s.eng.capsCalls)
	}
	if _, err := os.Stat(s.file); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("an engine without files saved its options: %v", err)
	}
}

func TestProgramIDNamesTheVersionAndTheFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "spork.exe")
	if got := programID(p); got != "" {
		t.Fatalf("programID of a missing file = %q, want empty", got)
	}
	putSavedFile(t, p, "one")
	first := programID(p)
	if !strings.HasPrefix(first, version.Version+":") {
		t.Fatalf("programID = %q, want the version first", first)
	}
	putSavedFile(t, p, "two two")
	if second := programID(p); second == first {
		t.Errorf("programID did not change with the size of the file: %q", second)
	}
}

func TestSavedCopiesAreAtMostSixteen(t *testing.T) {
	base := t.TempDir()
	f := newFoundInstallsWith(nil, nil, noEnv, testLogger(&syncBuffer{}), "")
	f.optionsFile = filepath.Join(t.TempDir(), savedOptionsName)
	f.program = "spork:1"
	caps := engine.NewCapabilities([]string{"port"}, nil, nil)
	for i := range maxSavedCopies + 1 {
		dir := filepath.Join(base, fmt.Sprint(i))
		f.keepOptions(engine.VLLM, savedCopyInstall(dir), []savedFile{{Path: dir, Size: 1}}, caps)
	}
	if len(f.saved) != maxSavedCopies {
		t.Fatalf("saved %d copies, want %d", len(f.saved), maxSavedCopies)
	}
	if want := filepath.Join(base, "1"); f.saved[0].Root != want {
		t.Errorf("the oldest copy is %q, want %q: the first one must go", f.saved[0].Root, want)
	}
}
