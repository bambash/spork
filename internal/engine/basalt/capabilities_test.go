package basalt

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// TestArchitectureTable checks that the names of a Basalt copy are read from
// its program, and that the anchors are there.
func TestArchitectureTable(t *testing.T) {
	a := New(Options{})
	exe := filepath.Join(t.TempDir(), "bin", ExecutableName)
	table := a.ArchitectureTable(engine.Installation{Engine: engine.Basalt, Executable: exe})
	if !slices.Equal(table.Files, []string{exe}) {
		t.Errorf("files = %v, want the program only", table.Files)
	}
	for _, name := range []string{"qwen4exp", "deepseek41", "gemma4"} {
		if !slices.Contains(table.Anchors, name) {
			t.Errorf("anchors %v lack %q", table.Anchors, name)
		}
	}
}

func TestCapabilitiesOfTheRecordedBuild(t *testing.T) {
	a, runner := buildAdapter(t, wholeCopy("/"))
	inst := installationOf(testRoot(t))
	b, err := a.Inspect(context.Background(), inst)
	if err != nil {
		t.Fatal(err)
	}
	if b.Printed != 190 || len(b.Unsorted) != 0 || b.Skipped != 0 {
		t.Errorf("printed %d, unsorted %v, skipped %d; want 190, none, 0", b.Printed, b.Unsorted, b.Skipped)
	}
	caps := b.Capabilities
	for _, name := range []string{"max-context", "kv", "grammar", "no-grammar", "host", "port", "api-key-file", "image-remote-only", "health-loading", "alias", "model"} {
		if !caps.HasOption(name) {
			t.Errorf("the capabilities lack %q", name)
		}
	}
	// Refused, left-out and Linux-only options never reach the list, whatever
	// the build prints.
	for _, name := range []string{"api-key", "config", "web-port", "web-host", "mock-engine", "script", "image-dir", "image-url-host",
		"allowed-host", "cors-origin", "open", "vision-exe", "totals-file", "idle-sleep", "model-cache-mib", "lazy", "debug", "gpu-plan", "help"} {
		if caps.HasOption(name) {
			t.Errorf("the capabilities hold %q", name)
		}
	}
	for _, f := range []string{FeatureVision, FeatureDrafter, FeatureReasoning, FeatureGrammar, FeatureKVStreaming, FeatureConversationCache, FeatureConfigCheck} {
		if !caps.HasFeature(f) {
			t.Errorf("the capabilities lack the feature %q", f)
		}
	}
	if caps.Speaks(engine.APIOpenAIEmbeddings) {
		t.Error("the build speaks embeddings: it has no such route (FN-43)")
	}
	for _, api := range []engine.API{engine.APIOpenAIChat, engine.APIOpenAICompletions, engine.APIOpenAIResponses, engine.APIAnthropicMessages, engine.APIAnthropicCountTokens} {
		if !caps.Speaks(api) {
			t.Errorf("the capabilities lack %q", api)
		}
	}
	// Only the two help texts were asked for, in the install root, with a
	// scrubbed environment that holds UTF-8 for Python.
	calls := runner.seen()
	if len(calls) != 2 {
		t.Fatalf("%d runs, want 2", len(calls))
	}
	for _, c := range calls {
		if c.Path != inst.Executable || c.Dir != inst.Root {
			t.Errorf("run of %q in %q", c.Path, c.Dir)
		}
		if !slices.Contains(c.Env, "PYTHONUTF8=1") {
			t.Error("the run gets no UTF-8 for Python")
		}
	}
	got, err := a.Capabilities(context.Background(), inst)
	if err != nil || !slices.Equal(got.Options, caps.Options) {
		t.Errorf("Capabilities differs from Inspect: %v", err)
	}
}

// A fork adds a flag that opens a listener and drops one that the official
// build has. The new flag is counted and closed. The flag that it lacks is
// gone from the list, and a start that needs it is refused.
func TestCapabilitiesOfAFork(t *testing.T) {
	serve := strings.Replace(serveHelp(t), "  --max-payload-mib MIB\n", "  --admin-listen ADDR   an invented option that opens a listener\n  --max-payload-mib MIB\n", 1)
	serve = strings.Replace(serve, "  --fit-max-tokens      clamp", "  --fit-max-tokens-NO   clamp", 1)
	mainText := mainHelp(t) + "  --pilora FILE        an invented option that reads a file\n"
	runner := buildRunner(t, "v0.8.0-fork", mainText, serve)
	a := New(Options{Runner: runner, Environ: func() []string { return nil }})
	b, err := a.Inspect(context.Background(), installationOf(testRoot(t)))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"admin-listen", "pilora"}; !slices.Equal(b.Unsorted, want) {
		t.Errorf("unsorted = %v, want %v", b.Unsorted, want)
	}
	for _, name := range append(b.Unsorted, "fit-max-tokens") {
		if b.Capabilities.HasOption(name) {
			t.Errorf("the capabilities hold %q", name)
		}
	}
	// The unsorted option cannot be set by a recipe, whatever its name.
	req := validRequest(t)
	req.Capabilities = b.Capabilities
	req.Options = engine.Options{"admin-listen": engine.String("0.0.0.0:9")}
	if _, err := a.Plan(context.Background(), req); !engine.HasCode(err, engine.CodeOptionUnknown) {
		t.Errorf("Plan with an unsorted option: %v, want %q", err, engine.CodeOptionUnknown)
	}
	// A fork with a flag that the official build refuses: only what the build
	// prints is offered (FN-42).
	if _, ok := a.Schema(b.Capabilities).Lookup("fit-max-tokens"); ok {
		t.Error("the schema offers an option that the build does not print")
	}
}

func TestCapabilitiesDependOnTheBuildNotTheVersion(t *testing.T) {
	// The same help texts under another version give the same options.
	// The system is fixed: the options that Linux adds do not follow the version either.
	other := New(Options{GOOS: "windows", Runner: buildRunner(t, "v9.9.9", mainHelp(t), serveHelp(t)), Environ: func() []string { return nil }})
	got, err := other.Capabilities(context.Background(), installationOf(testRoot(t)))
	if err != nil {
		t.Fatal(err)
	}
	if want := capsOf(t); !slices.Equal(got.Options, want.Options) || !slices.Equal(got.Features, want.Features) {
		t.Error("the capabilities follow the version")
	}
	// A build that prints no config check has no such feature.
	noCheck := strings.ReplaceAll(mainHelp(t), "basalt config check", "basalt config-validate")
	build := New(Options{Runner: buildRunner(t, "v0.8.0", noCheck, serveHelp(t)), Environ: func() []string { return nil }})
	caps, err := build.Capabilities(context.Background(), installationOf(testRoot(t)))
	if err != nil {
		t.Fatal(err)
	}
	if caps.HasFeature(FeatureConfigCheck) {
		t.Error("the build prints no command config check and has the feature")
	}
}

func TestCapabilitiesErrors(t *testing.T) {
	root := testRoot(t)
	inst := installationOf(root)
	cases := []struct {
		name string
		inst engine.Installation
		run  func(c Command) answer
		code engine.Code
	}{
		{"another engine", func() engine.Installation { i := inst; i.Engine = engine.LlamaCpp; return i }(), nil, engine.CodeRequestInvalid},
		{"a relative program", func() engine.Installation { i := inst; i.Executable = "basalt.exe"; return i }(), nil, engine.CodeRequestInvalid},
		{"no Python environment", func() engine.Installation {
			i := inst
			i.Problems = []engine.Problem{{Code: ProblemPythonMissing, Message: "x"}}
			return i
		}(), nil, engine.CodeRequestInvalid},
		{"a text with no option", inst, func(Command) answer { return stdout("this is not a help text\n") }, engine.CodeEngineReply},
		{"a help that fails", inst, func(Command) answer { return answer{res: Result{ExitCode: 1}} }, ""},
		{"a help that hangs", inst, func(Command) answer { return answer{err: ErrTimeout} }, ""},
		{"a program that does not start", inst, func(Command) answer { return answer{err: errors.New("no such file")} }, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{fn: tc.run}
			if tc.run == nil {
				runner.fn = func(Command) answer { t.Error("the adapter ran a program"); return answer{} }
			}
			a := New(Options{Runner: runner, Environ: func() []string { return nil }})
			_, err := a.Capabilities(context.Background(), tc.inst)
			if err == nil {
				t.Fatal("no error")
			}
			if tc.code != "" && !engine.HasCode(err, tc.code) {
				t.Errorf("error %v has no code %q", err, tc.code)
			}
		})
	}
}

func TestInspectLogsTheCountOfClosedOptions(t *testing.T) {
	serve := strings.Replace(serveHelp(t), "  --max-payload-mib MIB\n", "  --admin-listen ADDR   an invented option\n  --max-payload-mib MIB\n", 1)
	var log strings.Builder
	a := New(Options{
		Runner:  buildRunner(t, "v0.8.0", mainHelp(t), serve),
		Environ: func() []string { return []string{"HF_TOKEN=" + testKey} },
		Logger:  slog.New(slog.NewTextHandler(&log, nil)),
	})
	if _, err := a.Inspect(context.Background(), installationOf(testRoot(t))); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"unsorted=1", "admin-listen", "printed=191"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the log lacks %q:\n%s", want, log.String())
		}
	}
	if strings.Contains(log.String(), testKey) {
		t.Error("the log holds a text of the environment")
	}
}

func TestPromptProgressComesFromHealthLoading(t *testing.T) {
	// The recorded build prints the option that the feature follows.
	caps, err := New(Options{Runner: buildRunner(t, "v0.8.0", mainHelp(t), serveHelp(t)), Environ: func() []string { return nil }}).
		Capabilities(context.Background(), installationOf(testRoot(t)))
	if err != nil {
		t.Fatal(err)
	}
	if !caps.HasFeature(engine.FeaturePromptProgress) {
		t.Error("the recorded build has no prompt-progress feature")
	}
	// A build between the field and the option does not print it: it shows
	// the page as it did before.
	var kept []string
	for _, line := range strings.Split(serveHelp(t), "\n") {
		if !strings.Contains(line, "--health-loading") {
			kept = append(kept, line)
		}
	}
	old, err := New(Options{Runner: buildRunner(t, "v0.7.0", mainHelp(t), strings.Join(kept, "\n")), Environ: func() []string { return nil }}).
		Capabilities(context.Background(), installationOf(testRoot(t)))
	if err != nil {
		t.Fatal(err)
	}
	if old.HasFeature(engine.FeaturePromptProgress) {
		t.Error("a build without --health-loading has the prompt-progress feature")
	}
}

// linuxCaps returns the capabilities of the recorded build on Linux.
func linuxCaps(t testing.TB) engine.Capabilities {
	t.Helper()
	a := New(Options{GOOS: "linux", Runner: buildRunner(t, "v0.8.0", mainHelp(t), serveHelp(t)), Environ: func() []string { return nil }})
	caps, err := a.Capabilities(context.Background(), installationOf(testRoot(t)))
	if err != nil {
		t.Fatal(err)
	}
	return caps
}

// TestLinuxOffersIdleSleep checks the setting that Linux adds, and that the
// build of Linux holds no other option than the build of Windows.
func TestLinuxOffersIdleSleep(t *testing.T) {
	a := New(Options{GOOS: "linux", Runner: buildRunner(t, "v0.8.0", mainHelp(t), serveHelp(t)), Environ: func() []string { return nil }})
	caps := linuxCaps(t)
	if !caps.HasOption("idle-sleep") {
		t.Fatal("the Linux capabilities lack idle-sleep")
	}
	st, ok := a.Schema(caps).Lookup("idle-sleep")
	if !ok {
		t.Fatal("the schema of Linux lacks idle-sleep")
	}
	if st.Type != engine.TypeInt || st.Group != engine.GroupAdvanced || st.Unit != "s" {
		t.Errorf("idle-sleep = type %v, group %v, unit %q; want an advanced whole number in seconds", st.Type, st.Group, st.Unit)
	}
	if lo, ok := st.Min.Get(); !ok || lo != 0 {
		t.Errorf("idle-sleep minimum = %v, %v; want 0", lo, ok)
	}
	if def, ok := st.Default.AsInt(); !ok || def != 0 {
		t.Errorf("idle-sleep default = %v, %v; want 0", def, ok)
	}
	for _, name := range []string{"model-cache-mib", "shared-expert-arena"} {
		if caps.HasOption(name) {
			t.Errorf("the Linux capabilities hold %q", name)
		}
		if _, ok := a.Schema(caps).Lookup(name); ok {
			t.Errorf("the Linux schema offers %q", name)
		}
	}
	// The Linux build holds the options of the Windows build and idle-sleep.
	var without []string
	for _, name := range caps.Options {
		if name != "idle-sleep" {
			without = append(without, name)
		}
	}
	if want := capsOf(t).Options; !slices.Equal(without, want) {
		t.Errorf("the Linux options without idle-sleep differ from the Windows options:\n%v\n%v", without, want)
	}
}

// TestIdleSleepArgumentsOnLinux checks the launch plan of Linux. With no saved
// value the plan is the plan of Windows: no argument for idle-sleep. With a
// value it carries the value as an option before the managed tail, and the
// model entry of the settings file holds it, never the server block.
func TestIdleSleepArgumentsOnLinux(t *testing.T) {
	ctx := context.Background()
	linux := New(Options{GOOS: "linux", Runner: buildRunner(t, "v0.8.0", mainHelp(t), serveHelp(t)), Environ: func() []string { return nil }})
	base := validRequest(t)
	winPlan, err := New(Options{}).Plan(ctx, base)
	if err != nil {
		t.Fatal(err)
	}

	req := base
	req.Capabilities = linuxCaps(t)
	plan, err := linux.Plan(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(plan.Args, winPlan.Args) {
		t.Errorf("Linux args without idle-sleep:\n%q\nwant\n%q", plan.Args, winPlan.Args)
	}
	if slices.Contains(plan.Args, "--idle-sleep") {
		t.Error("the plan of Linux has an argument for idle-sleep without a saved value")
	}

	req.Options = engine.Options{
		"max-context": engine.Int(32768), "kv": engine.String("int8"), "idle-sleep": engine.Int(300),
	}
	plan, err = linux.Plan(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.Index(plan.Args, "--idle-sleep")
	if i < 0 || i+1 >= len(plan.Args) || plan.Args[i+1] != "300" {
		t.Fatalf("args = %q, want --idle-sleep 300", plan.Args)
	}
	if i >= len(plan.Args)-plan.ManagedArgs {
		t.Error("--idle-sleep sits in the managed tail")
	}

	// The settings file of a check writes the setting in the model entry.
	text, err := renderConfig(req)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Server map[string]any   `json:"server"`
		Models []map[string]any `json:"models"`
	}
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Models) != 1 || doc.Models[0]["idle-sleep"] != float64(300) {
		t.Errorf("the model entry = %v, want idle-sleep 300", doc.Models)
	}
	if _, ok := doc.Server["idle-sleep"]; ok {
		t.Error("the server block holds idle-sleep")
	}

	// On Windows the option is unknown, so a plan with it is refused.
	req.Capabilities = capsOf(t)
	if _, err := New(Options{}).Plan(ctx, req); !engine.HasCode(err, engine.CodeOptionUnknown) {
		t.Errorf("Plan on Windows with idle-sleep: %v, want %q", err, engine.CodeOptionUnknown)
	}
}
