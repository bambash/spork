package llamacpp

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// TestArchitectureTable checks the files that hold the architecture names of
// a copy: the library, the server library and the executable, all in the
// folder of the executable.
func TestArchitectureTable(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, ExecutableName)
	table := New(Deps{}).ArchitectureTable(testInstallation(exe))
	want := []string{filepath.Join(dir, "llama.dll"), filepath.Join(dir, serverLibrary), exe}
	if !slices.Equal(table.Files, want) {
		t.Errorf("files = %v, want %v", table.Files, want)
	}
	wantAnchors := []string{"gemma2", "qwen2moe", "mamba", "starcoder2", "nomic-bert", "gptneox"}
	if !slices.Equal(table.Anchors, wantAnchors) {
		t.Errorf("anchors = %v, want %v", table.Anchors, wantAnchors)
	}
	// Names that the tokenizer or a chat template also uses, or that a linker
	// stores as the end of a longer text, are no anchors.
	for _, a := range []string{"llama", "qwen2", "phi3", "bert", "gpt2", "falcon"} {
		if slices.Contains(table.Anchors, a) {
			t.Errorf("anchors %v hold %q, which is no anchor", table.Anchors, a)
		}
	}
}

func capsOf(t *testing.T, a *Adapter, dir string) Survey {
	t.Helper()
	s, err := a.Survey(context.Background(), testInstallation(filepath.Join(root(t), ExecutableName)))
	if err != nil {
		t.Fatalf("Survey(%s): %v", dir, err)
	}
	return s
}

func TestCapabilitiesOfRecordedBuilds(t *testing.T) {
	want := map[string]struct {
		offered  int
		features []string
		options  map[Class]int
	}{
		upstreamDir: {161, []string{"expert-cache", "expert-cache-relative", "prompt-progress", "switch-no-ui", "switch-no-webui", "switch-offline", "vision"},
			map[Class]int{ClassSchema: 26, ClassFree: 115, ClassManaged: 12, ClassRefused: 69, ClassClosed: 53}},
		unslothDir: {159, []string{"expert-cache", "expert-cache-relative", "prompt-progress", "switch-no-ui", "switch-no-webui", "switch-offline", "vision"},
			map[Class]int{ClassSchema: 26, ClassFree: 114, ClassManaged: 12, ClassRefused: 65, ClassClosed: 54}},
	}
	for _, dir := range recordedBuilds() {
		t.Run(dir, func(t *testing.T) {
			runner := serving(t, dir)
			a := New(Deps{Runner: runner})
			s := capsOf(t, a, dir)
			w := want[dir]
			if got := len(s.Capabilities.Options); got != w.offered {
				t.Errorf("offered options = %d, want %d", got, w.offered)
			}
			if !slices.Equal(s.Capabilities.Features, w.features) {
				t.Errorf("features = %v, want %v", s.Capabilities.Features, w.features)
			}
			for c, n := range w.options {
				if s.Options[c] != n {
					t.Errorf("options of the class %s = %d, want %d", c, s.Options[c], n)
				}
			}
			if s.UnsortedOptions != 0 || len(s.Unsorted) != 0 || s.Skipped != 0 {
				t.Errorf("unsorted = %d %v, skipped = %d, want none", s.UnsortedOptions, s.Unsorted, s.Skipped)
			}
			if got := runner.commands(); len(got) != 1 || !slices.Equal(got[0].Args, []string{"--help"}) {
				t.Errorf("commands = %+v, want one run with --help", got)
			}
			want := engine.NewCapabilities(s.Capabilities.Options, s.Capabilities.Features, s.Capabilities.APIs)
			if !slices.Equal(want.Options, s.Capabilities.Options) {
				t.Errorf("the options are not in the order that engine.NewCapabilities gives")
			}
		})
	}
}

// Only a spelling that the table sorted as a setting or as free reaches the
// options of a recipe, whatever the build prints.
func TestOnlyOfferedClassesReachTheOptions(t *testing.T) {
	sorting := NewSorting()
	for _, dir := range recordedBuilds() {
		s := capsOf(t, New(Deps{Runner: serving(t, dir)}), dir)
		for _, name := range s.Capabilities.Options {
			if name == SettingExpertCacheReserve {
				continue
			}
			if c, ok := sorting.Of(name); !ok || !c.offered() {
				t.Errorf("%s: --%s is among the options and its class is %q (sorted: %v)", dir, name, c, ok)
			}
		}
		for _, name := range NewAdapterKeys() {
			if slices.Contains(s.Capabilities.Options, name) {
				t.Errorf("%s: the options hold --%s, which Spork sets or refuses", dir, name)
			}
		}
	}
}

// NewAdapterKeys returns the managed and the refused keys.
func NewAdapterKeys() []string {
	a := New(Deps{})
	return append(a.ManagedKeys(), a.RefusedKeys()...)
}

// A build with an option that this release has never sorted: the option
// stays closed, and the build says how many there are.
func TestUnsortedOptionsStayClosed(t *testing.T) {
	dangerous := `
--run-hook COMMAND                      run a command when a request arrives
                                        (env: LLAMA_ARG_RUN_HOOK)
--threads, --serve-files DIR            an invented second name for a setting that serves a folder
                                        (env: LLAMA_ARG_THREADS)
--ctx-size, --ctx                       an invented harmless second name for a setting
--open-port N                           opens a listener
`
	help := recordedHelp(t, upstreamDir) + dangerous
	runner := &fakeRunner{answer: func(Command) (Output, error) { return Output{Stdout: []byte(help)}, nil }}
	s := capsOf(t, New(Deps{Runner: runner}), "invented")
	opts := s.Capabilities.Options
	for _, name := range []string{"run-hook", "serve-files", "open-port", "ctx"} {
		if slices.Contains(opts, name) {
			t.Errorf("the unsorted option --%s is offered", name)
		}
	}
	// A spelling that was added to an option cannot open it, and it does not
	// close the settings that it joined by accident: the whole option is
	// withheld, because an adapter cannot tell what the new spelling does.
	for _, name := range []string{"threads", "ctx-size"} {
		if slices.Contains(opts, name) {
			t.Errorf("--%s is offered, and a new spelling of it is unsorted", name)
		}
	}
	if s.UnsortedOptions != 4 {
		t.Errorf("unsorted options = %d, want 4", s.UnsortedOptions)
	}
	if want := []string{"ctx", "open-port", "run-hook", "serve-files"}; !slices.Equal(s.Unsorted, want) {
		t.Errorf("unsorted = %v, want %v", s.Unsorted, want)
	}
	// Schema follows the capabilities: the settings that were withheld are gone.
	schema := New(Deps{}).Schema(s.Capabilities)
	for _, key := range []string{"threads", "ctx-size"} {
		if _, ok := schema.Lookup(key); ok {
			t.Errorf("the schema offers %q", key)
		}
	}
	if _, ok := schema.Lookup("temp"); !ok {
		t.Errorf("the schema lost a setting that nothing touched")
	}
}

// A build that adds an option that Spork knows, and drops one.
func TestCapabilitiesFollowTheBuild(t *testing.T) {
	help := strings.Replace(recordedHelp(t, upstreamDir), "--moe-cache-mib N", "--moe-cache-gone N", 1)
	help = strings.Replace(help, "--moe-cache-gone N", "--other-thing N", 1)
	runner := &fakeRunner{answer: func(Command) (Output, error) { return Output{Stdout: []byte(help)}, nil }}
	s := capsOf(t, New(Deps{Runner: runner}), "invented")
	caps := s.Capabilities
	if caps.HasOption("moe-cache-mib") || caps.HasOption(SettingExpertCacheReserve) || caps.HasFeature(FeatureExpertCache) || caps.HasFeature(FeatureExpertCacheRelative) {
		t.Errorf("a build without moe-cache-mib offers the expert cache: %v %v", caps.Options, caps.Features)
	}
	schema := New(Deps{}).Schema(caps)
	for _, key := range []string{"moe-cache-mib", SettingExpertCacheReserve} {
		if _, ok := schema.Lookup(key); ok {
			t.Errorf("the schema of a build without moe-cache-mib holds %q", key)
		}
	}
	if s.UnsortedOptions != 1 || !slices.Equal(s.Unsorted, []string{"other-thing"}) {
		t.Errorf("unsorted = %d %v, want other-thing", s.UnsortedOptions, s.Unsorted)
	}
}

func TestFeaturesComeFromOptions(t *testing.T) {
	// Neither the version nor the channel is read: the same help text gives
	// the same features whatever the program says about itself.
	help := recordedHelp(t, upstreamDir)
	for _, version := range []string{"version: 1.1.1-dev (build 13171, commit aaaaaaa)\nbuilt with Clang (Compiled by the Unsloth team)\n", "nonsense"} {
		runner := &fakeRunner{answer: func(c Command) (Output, error) {
			if c.Args[0] == "--version" {
				return Output{Stderr: []byte(version)}, nil
			}
			return Output{Stdout: []byte(help)}, nil
		}}
		s := capsOf(t, New(Deps{Runner: runner}), "x")
		if !s.Capabilities.HasFeature(FeatureExpertCache) || !s.Capabilities.HasFeature(FeatureVision) {
			t.Errorf("features = %v", s.Capabilities.Features)
		}
	}
	// A build that prints neither spelling of the chat app switch has no tail switch for it.
	trimmed := strings.ReplaceAll(help, "--ui,  --webui, --no-ui, --no-webui", "--ui,  --webui")
	runner := &fakeRunner{answer: func(Command) (Output, error) { return Output{Stdout: []byte(trimmed)}, nil }}
	caps := capsOf(t, New(Deps{Runner: runner}), "x").Capabilities
	if caps.HasFeature(FeatureSwitchNoUI) || caps.HasFeature(FeatureSwitchNoWebUI) {
		t.Errorf("features = %v", caps.Features)
	}
}

func TestCapabilitiesErrors(t *testing.T) {
	exe := filepath.Join(root(t), ExecutableName)
	tests := []struct {
		name   string
		answer func(Command) (Output, error)
		code   engine.Code
		ctx    bool
	}{
		{"no table", func(Command) (Output, error) { return Output{Stdout: []byte("usage: nothing here\n")}, nil }, CodeHelpUnreadable, false},
		{"empty", func(Command) (Output, error) { return Output{}, nil }, CodeHelpUnreadable, false},
		{"did not run", func(Command) (Output, error) { return Output{}, errors.New("access denied") }, CodeHelpUnreadable, false},
		{"timed out", func(Command) (Output, error) { return Output{}, ErrTimedOut }, CodeHelpUnreadable, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := New(Deps{Runner: &fakeRunner{answer: tt.answer}})
			_, err := a.Capabilities(context.Background(), testInstallation(exe))
			if !engine.HasCode(err, tt.code) {
				t.Fatalf("error = %v, want the code %q", err, tt.code)
			}
			if strings.Contains(err.Error(), exe) {
				t.Errorf("the error holds the path of the program: %v", err)
			}
		})
	}
	t.Run("another engine", func(t *testing.T) {
		inst := testInstallation(exe)
		inst.Engine = engine.Basalt
		if _, err := New(Deps{Runner: serving(t, upstreamDir)}).Capabilities(context.Background(), inst); !engine.HasCode(err, engine.CodeRequestInvalid) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("a relative path", func(t *testing.T) {
		inst := testInstallation(exe)
		inst.Executable = ExecutableName
		if _, err := New(Deps{Runner: serving(t, upstreamDir)}).Capabilities(context.Background(), inst); !engine.HasCode(err, engine.CodeRequestInvalid) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("caller gave up", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		a := New(Deps{Runner: &fakeRunner{answer: func(Command) (Output, error) { return Output{}, context.Canceled }}})
		if _, err := a.Capabilities(ctx, testInstallation(exe)); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v, want the context error", err)
		}
	})
}

// The questions to the program get the system variables and nothing else of
// the Spork process.
func TestQuestionsGetASystemEnvironment(t *testing.T) {
	runner := serving(t, upstreamDir)
	a := New(Deps{Runner: runner, Environ: func() []string {
		return []string{"PATH=/bin", "SystemRoot=/sys", "LLAMA_API_KEY=leak-1", "LLAMA_ARG_HOST=leak-2", "HF_TOKEN=leak-3", "LD_PRELOAD=leak-4"}
	}})
	capsOf(t, a, "x")
	for _, c := range runner.commands() {
		joined := strings.Join(c.Env, "\n")
		if strings.Contains(joined, "leak") || !strings.Contains(joined, "PATH=/bin") {
			t.Errorf("environment of the question: %q", c.Env)
		}
		if c.Limit <= 0 {
			t.Errorf("the question has no time limit")
		}
	}
}

func TestPromptProgressComesFromCacheRam(t *testing.T) {
	// cache-ram is newer than the request field, so the build that prints it
	// takes return_progress. A build that does not print it does not.
	help := recordedHelp(t, upstreamDir)
	runner := &fakeRunner{answer: func(Command) (Output, error) { return Output{Stdout: []byte(help)}, nil }}
	if caps := capsOf(t, New(Deps{Runner: runner}), "x").Capabilities; !caps.HasFeature(engine.FeaturePromptProgress) {
		t.Errorf("features = %v, want %q", caps.Features, engine.FeaturePromptProgress)
	}
	var kept []string
	for _, line := range strings.Split(help, "\n") {
		if !strings.Contains(line, "--cache-ram") {
			kept = append(kept, line)
		}
	}
	runner = &fakeRunner{answer: func(Command) (Output, error) { return Output{Stdout: []byte(strings.Join(kept, "\n"))}, nil }}
	if caps := capsOf(t, New(Deps{Runner: runner}), "x").Capabilities; caps.HasFeature(engine.FeaturePromptProgress) {
		t.Errorf("features = %v, want no %q without --cache-ram", caps.Features, engine.FeaturePromptProgress)
	}
}
