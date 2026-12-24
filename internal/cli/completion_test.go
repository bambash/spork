package cli

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// completeCmd runs the hidden completion command of cobra for a command with
// the args, and returns what it printed. The last argument is the word that
// is being completed.
func completeCmd(t *testing.T, cmd *cobra.Command, args ...string) result {
	t.Helper()
	root := &cobra.Command{Use: "spork"}
	root.AddCommand(cmd)
	return runCmd(t, root, append([]string{cobra.ShellCompRequestCmd}, args...)...)
}

// cobraDirectiveNote is the line that cobra writes to standard error after
// every completion request.
const cobraDirectiveNote = "Completion ended with directive: ShellCompDirectiveNoFileComp\n"

// completedLines returns the lines that the shell gets, without the directive.
func completedLines(r result) []string {
	var lines []string
	for _, line := range strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n") {
		if line != "" && !strings.HasPrefix(line, ":") {
			lines = append(lines, line)
		}
	}
	return lines
}

// slowFleet is a daemon that never answers until the context ends.
type slowFleet struct{ *fakeFleet }

func (s slowFleet) Models(ctx context.Context) ([]apitypes.Model, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (s slowFleet) Fleet(ctx context.Context) ([]apitypes.Instance, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestCompletionListsModels(t *testing.T) {
	f := &fakeFleet{models: demoModels()}
	got := completeCmd(t, newLoadCmd(fakeServeDeps(f)), "load", "")
	got.wantCode(t, ExitOK)
	want := []string{
		"demo-mirepoix-9b\tMirepoix 9B",
		"demo-brioche-27b\tBrioche 27B",
		"demo-garnish-2b-vision\tGarnish 2B Vision",
	}
	if lines := completedLines(got); strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("entries = %q, want %q", lines, want)
	}
	if !strings.HasSuffix(got.stdout, ":4\n") {
		t.Errorf("directive line = %q, want the no file completion directive :4", got.stdout)
	}
}

func TestCompletionRunListsTheLibrary(t *testing.T) {
	f := &fakeFleet{models: demoModels()}
	c := &fakeChat{fakeFleet: f}
	got := completeCmd(t, newRunCmd(chatDeps(c, nil)), "run", "")
	got.wantCode(t, ExitOK)
	if lines := completedLines(got); len(lines) != 3 || lines[0] != "demo-mirepoix-9b\tMirepoix 9B" {
		t.Errorf("entries = %q", lines)
	}
}

func TestCompletionUnloadListsInstances(t *testing.T) {
	f := &fakeFleet{models: demoModels(), steps: []fleetStep{{insts: []apitypes.Instance{
		readyInst("i-1", "demo-mirepoix-9b"),
		failedInst("i-2", "demo-brioche-27b", nil),
	}}}}
	got := completeCmd(t, newUnloadCmd(fakeServeDeps(f)), "unload", "")
	got.wantCode(t, ExitOK)
	want := "demo-mirepoix-9b\tMirepoix 9B\nmirepoix-9b\tMirepoix 9B"
	if lines := completedLines(got); strings.Join(lines, "\n") != want {
		t.Errorf("unload entries = %q, want %q: a model that ended is not loaded", lines, want)
	}
}

func TestCompletionLogsListsEveryInstanceModelOnce(t *testing.T) {
	f := &fakeFleet{steps: []fleetStep{{insts: []apitypes.Instance{
		fleetInst("i-1", "demo-mirepoix-9b", apitypes.InstanceStopped),
		readyInst("i-2", "demo-mirepoix-9b"),
		failedInst("i-3", "demo-brioche-27b", nil),
	}}}}
	got := completeCmd(t, newLogsCmd(fakeServeDeps(f)), "logs", "")
	got.wantCode(t, ExitOK)
	// brioche-27b is not offered: its only instance failed, so the name is not
	// one that a log can take from the instances alone.
	want := "demo-mirepoix-9b\tMirepoix 9B\ndemo-brioche-27b\tBrioche 27B\nmirepoix-9b\tMirepoix 9B"
	if lines := completedLines(got); strings.Join(lines, "\n") != want {
		t.Errorf("logs entries = %q, want %q", lines, want)
	}
}

// TestLibraryRefsMarksOnlyDrafts checks that only the kind draft marks a draft.
// An empty kind, from an older daemon, is a model.
func TestLibraryRefsMarksOnlyDrafts(t *testing.T) {
	f := &fakeFleet{models: []apitypes.Model{
		{ID: "demo-empty-kind", Name: "Empty"},
		{ID: "demo-model-kind", Name: "Model", Kind: apitypes.ModelKindModel},
		draftModel,
	}}
	refs, err := libraryRefs(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 3 {
		t.Fatalf("refs = %+v, want 3", refs)
	}
	want := map[string]bool{"demo-empty-kind": false, "demo-model-kind": false, draftModel.ID: true}
	for _, r := range refs {
		if r.Draft != want[r.ID] {
			t.Errorf("Draft of %s = %v, want %v", r.ID, r.Draft, want[r.ID])
		}
	}
}

// TestCompletionLeavesOutDrafts checks that load and run offer no draft, and
// that unload still offers a loaded one.
func TestCompletionLeavesOutDrafts(t *testing.T) {
	want := "demo-mirepoix-9b\tMirepoix 9B\ndemo-brioche-27b\tBrioche 27B\ndemo-garnish-2b-vision\tGarnish 2B Vision"
	t.Run("load", func(t *testing.T) {
		f := &fakeFleet{models: append(demoModels(), draftModel)}
		got := completeCmd(t, newLoadCmd(fakeServeDeps(f)), "load", "")
		got.wantCode(t, ExitOK)
		if lines := completedLines(got); strings.Join(lines, "\n") != want {
			t.Errorf("entries = %q, want %q", lines, want)
		}
	})
	t.Run("run", func(t *testing.T) {
		f := &fakeFleet{models: append(demoModels(), draftModel)}
		got := completeCmd(t, newRunCmd(chatDeps(&fakeChat{fakeFleet: f}, nil)), "run", "")
		got.wantCode(t, ExitOK)
		if lines := completedLines(got); strings.Join(lines, "\n") != want {
			t.Errorf("entries = %q, want %q", lines, want)
		}
	})
	t.Run("unload", func(t *testing.T) {
		f := &fakeFleet{models: append(demoModels(), draftModel), steps: []fleetStep{{insts: []apitypes.Instance{
			readyInst("i-1", draftModel.ID),
		}}}}
		got := completeCmd(t, newUnloadCmd(fakeServeDeps(f)), "unload", "")
		got.wantCode(t, ExitOK)
		lines := completedLines(got)
		// The loaded draft is offered by its ID, and by its served name.
		if len(lines) != 2 || !strings.HasPrefix(lines[0], draftModel.ID+"\t") || !strings.HasPrefix(lines[1], "heron-draft\t") {
			t.Errorf("unload entries = %q, want the loaded draft by its ID and its served name", lines)
		}
	})
}

// TestCompletionIsSilentWithoutDaemon checks that a completion with Spork not
// running prints no entry and no error, exits 0, creates no home, and never
// asks the daemon to start or to load.
func TestCompletionIsSilentWithoutDaemon(t *testing.T) {
	home := configHome(t)
	for _, tt := range []struct {
		name string
		cmd  *cobra.Command
		args []string
	}{
		{"load", newLoadCmd(defaultServeDeps()), []string{"load", ""}},
		{"run", newRunCmd(defaultRunDeps()), []string{"run", ""}},
		{"unload", newUnloadCmd(defaultServeDeps()), []string{"unload", ""}},
		{"logs", newLogsCmd(defaultServeDeps()), []string{"logs", ""}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := completeCmd(t, tt.cmd, tt.args...)
			got.wantCode(t, ExitOK)
			if got.stdout != ":4\n" {
				t.Errorf("stdout = %q, want only the directive", got.stdout)
			}
			// cobra adds one line of its own to standard error. Every generated
			// script sends standard error to nowhere, so a user sees nothing.
			if got.stderr != cobraDirectiveNote {
				t.Errorf("stderr = %q, want only cobra's note %q", got.stderr, cobraDirectiveNote)
			}
		})
	}
	wantNoHome(t, home)
}

// TestCompletionStartsAndLoadsNothing checks that a daemon that does not answer
// gives no entries, and that the completion asks for no start, stop, or
// policy change.
func TestCompletionStartsAndLoadsNothing(t *testing.T) {
	f := &fakeFleet{models: demoModels(), modelsErr: client.ErrNotRunning,
		steps: []fleetStep{{err: client.ErrNotRunning}}}
	for _, cmd := range []*cobra.Command{
		newLoadCmd(fakeServeDeps(f)),
		newUnloadCmd(fakeServeDeps(f)),
	} {
		got := completeCmd(t, cmd, cmd.Name(), "")
		got.wantCode(t, ExitOK)
		if lines := completedLines(got); len(lines) != 0 {
			t.Errorf("%s entries = %q, want none", cmd.Name(), lines)
		}
	}
	started, stopped, puts := f.calls()
	if len(started) != 0 || len(stopped) != 0 || len(puts) != 0 {
		t.Errorf("completion sent start %v, stop %v, policy %v", started, stopped, puts)
	}
}

// TestCompletionSlowDaemonGivesNoEntriesInTime checks that a daemon that does
// not answer within the limit gives no entries, and that the command returns
// at once after the limit.
func TestCompletionSlowDaemonGivesNoEntriesInTime(t *testing.T) {
	deps := fakeServeDeps(&fakeFleet{})
	deps.api = func(config.Layout) (fleetAPI, error) {
		return slowFleet{&fakeFleet{models: demoModels()}}, nil
	}
	deps.completeWait = 10 * time.Millisecond

	start := time.Now()
	got := completeCmd(t, newLoadCmd(deps), "load", "")
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("completion took %v, want it to give up at the limit", elapsed)
	}
	got.wantCode(t, ExitOK)
	if got.stdout != ":4\n" {
		t.Errorf("stdout = %q, want only the directive", got.stdout)
	}
}

// TestCompletionSkipsIDsThatAShellWouldAct checks that an ID with a character
// outside the allowed set is left out, and that a plain ID stays.
func TestCompletionSkipsIDsThatAShellWouldAct(t *testing.T) {
	bad := []string{
		"demo(a", "demo)a", "demo*a", "demo?a", "demo[a", "demo]a", "demo{a", "demo}a",
		"demo#a", "demo~a", "demo!a", "demo%a", "demo$a", "demo`a", `demo"a`, "demo'a",
		"demo a", "demo\ta", "demo\na", "demo\u00e8a", "-demo", "",
		"demo;a", "demo&a", "demo|a", "demo<a", "demo>a", `demo\a`, "demo\x07a",
	}
	var models []apitypes.Model
	for _, id := range bad {
		models = append(models, apitypes.Model{ID: id, Name: "Unsafe"})
	}
	models = append(models, apitypes.Model{ID: "demo-ok.v1_2", Name: "Safe"})
	f := &fakeFleet{models: models}
	got := completeCmd(t, newLoadCmd(fakeServeDeps(f)), "load", "")
	got.wantCode(t, ExitOK)
	if lines := completedLines(got); strings.Join(lines, "\n") != "demo-ok.v1_2\tSafe" {
		t.Errorf("entries = %q, want only the safe ID", lines)
	}
}

// TestCompletionEscapesNames checks that a name with a control character, a
// tab, or a line break gives the entry with no description, and that no raw
// escape character reaches the shell.
func TestCompletionEscapesNames(t *testing.T) {
	f := &fakeFleet{models: []apitypes.Model{
		{ID: "demo-escape", Name: "Mir\x1b[2Jpeque\tx\nnew"},
	}}
	got := completeCmd(t, newLoadCmd(fakeServeDeps(f)), "load", "")
	got.wantCode(t, ExitOK)
	want := "demo-escape"
	if lines := completedLines(got); len(lines) != 1 || lines[0] != want {
		t.Errorf("entries = %q, want %q", lines, want)
	}
	if strings.ContainsRune(got.stdout, 0x1b) {
		t.Errorf("stdout holds a raw escape character: %q", got.stdout)
	}
}

// TestCompletionEntryFilter checks the rule of one entry: a safe ID and a
// name pass, an unsafe ID does not.
func TestCompletionEntryFilter(t *testing.T) {
	tests := []struct {
		name string
		ref  modelRef
		want string
		ok   bool
	}{
		{"plain", modelRef{ID: "demo-a", Name: "Demo A"}, "demo-a\tDemo A", true},
		{"no name", modelRef{ID: "demo-a"}, "demo-a", true},
		{"unsafe ID", modelRef{ID: "demo a", Name: "X"}, "", false},
		{"empty ID", modelRef{Name: "X"}, "", false},
		{"escaped name", modelRef{ID: "demo-a", Name: "A\x07B"}, "demo-a", true},
		{"command substitution", modelRef{ID: "demo-a", Name: "$(x)"}, "demo-a", true},
		{"backtick", modelRef{ID: "demo-a", Name: "a`x`"}, "demo-a", true},
		{"brace list", modelRef{ID: "demo-a", Name: "{a,b}"}, "demo-a", true},
		{"tilde", modelRef{ID: "demo-a", Name: "~x"}, "demo-a", true},
		{"pattern", modelRef{ID: "demo-a", Name: "a*"}, "demo-a", true},
		{"escape character", modelRef{ID: "demo-a", Name: "a\x1b"}, "demo-a", true},
		{"81 runes", modelRef{ID: "demo-a", Name: strings.Repeat("a", 81)}, "demo-a", true},
		{"80 runes", modelRef{ID: "demo-a", Name: strings.Repeat("a", 80)}, "demo-a\t" + strings.Repeat("a", 80), true},
		{"allowed punctuation", modelRef{ID: "demo-a", Name: "Mirepoix 9B. v_1+2-x"}, "demo-a\tMirepoix 9B. v_1+2-x", true},
		{"non-ASCII letters", modelRef{ID: "demo-a", Name: "Crème 9B"}, "demo-a\tCrème 9B", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := completionEntry(tt.ref)
			if ok != tt.ok || got != tt.want {
				t.Errorf("completionEntry = %q, %v; want %q, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

// TestCompletionCompletesOnlyTheFirstArgument checks that a second word gets
// no entries and no call to the daemon.
func TestCompletionCompletesOnlyTheFirstArgument(t *testing.T) {
	f := &fakeFleet{models: demoModels()}
	c := &fakeChat{fakeFleet: f}
	cmds := []struct {
		name string
		cmd  *cobra.Command
		args []string
	}{
		{"load", newLoadCmd(fakeServeDeps(f)), []string{"load", "demo-mirepoix-9b", ""}},
		{"run", newRunCmd(chatDeps(c, nil)), []string{"run", "demo-mirepoix-9b", ""}},
		{"logs", newLogsCmd(fakeServeDeps(f)), []string{"logs", "demo-mirepoix-9b", ""}},
	}
	for _, tt := range cmds {
		t.Run(tt.name, func(t *testing.T) {
			got := completeCmd(t, tt.cmd, tt.args...)
			got.wantCode(t, ExitOK)
			if got.stdout != ":4\n" {
				t.Errorf("stdout = %q, want only the directive", got.stdout)
			}
		})
	}
	if f.modelsCalls != 0 || f.fleetCalls != 0 {
		t.Errorf("a second word made %d model calls and %d fleet calls", f.modelsCalls, f.fleetCalls)
	}
}

// TestLoadAndRunResolveTheModelOnce checks that one command asks the daemon
// for the library once, and that the match is the one that the load uses.
func TestLoadAndRunResolveTheModelOnce(t *testing.T) {
	t.Run("load", func(t *testing.T) {
		f := &fakeFleet{models: demoModels(), steps: []fleetStep{
			{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}},
		}}
		got := runCmd(t, newLoadCmd(fakeServeDeps(f)), "mirepoix")
		got.wantCode(t, ExitOK)
		if f.modelsCalls != 1 {
			t.Errorf("load asked for the library %d times, want 1", f.modelsCalls)
		}
	})
	t.Run("run", func(t *testing.T) {
		f := &fakeFleet{models: demoModels(), steps: []fleetStep{
			{insts: []apitypes.Instance{readyInst("i-1", "demo-mirepoix-9b")}},
		}}
		c := &fakeChat{fakeFleet: f, body: scripted(textEvent("hi back") + done)}
		got := runWithInput(t, newRunCmd(chatDeps(c, nil)), strings.NewReader(""), "mirepoix", "hi")
		got.wantCode(t, ExitOK)
		if f.modelsCalls != 1 {
			t.Errorf("run asked for the library %d times, want 1", f.modelsCalls)
		}
	})
}

// TestCompletionCommandIsVisible checks that the completion command is in the
// help, and that cobra writes the script for each shell.
func TestCompletionCommandIsVisible(t *testing.T) {
	help := runCmd(t, NewRoot(io.Discard, io.Discard), "--help")
	help.wantCode(t, ExitOK)
	if !strings.Contains(help.stdout, "completion") {
		t.Errorf("help does not list completion:\n%s", help.stdout)
	}
	scripts := map[string]string{
		"bash":       "__start_spork",
		"zsh":        "#compdef spork",
		"fish":       "complete -c spork",
		"powershell": "Register-ArgumentCompleter",
	}
	for shell, marker := range scripts {
		t.Run(shell, func(t *testing.T) {
			got := runCmd(t, NewRoot(io.Discard, io.Discard), "completion", shell)
			got.wantCode(t, ExitOK)
			if !strings.Contains(got.stdout, marker) {
				t.Errorf("the %s script lacks %q", shell, marker)
			}
		})
	}
}

// TestCompletionAgainstDemoDaemon completes against a demo daemon with the fake
// engine: the library lists the demo models, and the unload list is empty
// until a model is loaded.
func TestCompletionAgainstDemoDaemon(t *testing.T) {
	d := startTestDaemon(t)
	deps := defaultServeDeps()
	deps.layout = func() (config.Layout, error) { return d.layout, nil }

	got := completeCmd(t, newLoadCmd(deps), "load", "")
	got.wantCode(t, ExitOK)
	if lines := completedLines(got); len(lines) == 0 || !strings.HasPrefix(lines[0], "demo-") {
		t.Errorf("load entries = %q, want the demo models", lines)
	}
	got = completeCmd(t, newUnloadCmd(deps), "unload", "")
	got.wantCode(t, ExitOK)
	if lines := completedLines(got); len(lines) != 0 {
		t.Errorf("unload entries = %q, want none before a load", lines)
	}
}

// TestLibraryRefsLeaveOutAFileOfAnUnknownType checks that a file of the kind
// other is offered by no command: no command can load it.
func TestLibraryRefsLeaveOutAFileOfAnUnknownType(t *testing.T) {
	f := &fakeFleet{models: []apitypes.Model{
		{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", Kind: apitypes.ModelKindModel},
		{ID: "gguf-invented-stats-0a1b2c3d", Name: "invented-stats.gguf", Kind: apitypes.ModelKindOther},
	}}
	refs, err := libraryRefs(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].ID != "demo-mirepoix-9b" {
		t.Errorf("refs = %+v, want only the model", refs)
	}
}

// TestCompletionOffersIDsThenNames checks that the IDs come first, in their
// order, and that the short name and the served name follow, each once.
func TestCompletionOffersIDsThenNames(t *testing.T) {
	f := &fakeFleet{models: []apitypes.Model{
		{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", ServedName: "mirepoix-9b", Alias: "coder"},
		{ID: "demo-brioche-27b", Name: "Brioche 27B", ServedName: "brioche-27b"},
	}}
	got := completeCmd(t, newLoadCmd(fakeServeDeps(f)), "load", "")
	got.wantCode(t, ExitOK)
	want := "demo-mirepoix-9b\tMirepoix 9B\ndemo-brioche-27b\tBrioche 27B\n" +
		"coder\tMirepoix 9B\nmirepoix-9b\tMirepoix 9B\nbrioche-27b\tBrioche 27B"
	if lines := completedLines(got); strings.Join(lines, "\n") != want {
		t.Errorf("entries = %q, want %q", lines, want)
	}
}

// TestCompletionSkipsASharedName checks that a served name that two models share
// is not offered, and that the IDs of both stay.
func TestCompletionSkipsASharedName(t *testing.T) {
	f := &fakeFleet{models: []apitypes.Model{
		{ID: "demo-garnish-2b-vision", Name: "Garnish 2B Vision", ServedName: "garnish-2b"},
		{ID: "demo-garnish-2b", Name: "Garnish 2B", ServedName: "garnish-2b"},
	}}
	got := completeCmd(t, newLoadCmd(fakeServeDeps(f)), "load", "")
	got.wantCode(t, ExitOK)
	want := "demo-garnish-2b-vision\tGarnish 2B Vision\ndemo-garnish-2b\tGarnish 2B"
	if lines := completedLines(got); strings.Join(lines, "\n") != want {
		t.Errorf("entries = %q, want %q: the shared name is not offered", lines, want)
	}
}

// TestCompletionSkipsAnUnsafeServedName checks that a served name with a space
// is not offered, as an ID with a space is not.
func TestCompletionSkipsAnUnsafeServedName(t *testing.T) {
	f := &fakeFleet{models: []apitypes.Model{
		{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", ServedName: "mirepoix 9b"},
	}}
	got := completeCmd(t, newLoadCmd(fakeServeDeps(f)), "load", "")
	got.wantCode(t, ExitOK)
	if lines := completedLines(got); strings.Join(lines, "\n") != "demo-mirepoix-9b\tMirepoix 9B" {
		t.Errorf("entries = %q, want only the ID", lines)
	}
}

// TestCompletionLogsOffersNoNameOfAnEndedInstance checks that the served name of
// an ended instance is not offered. The log command matches a name against the
// library, where the same name may belong to another model. The second case has
// two ended instances that share the name, which the list already refuses.
func TestCompletionLogsOffersNoNameOfAnEndedInstance(t *testing.T) {
	t.Run("one ended instance", func(t *testing.T) {
		brioche := failedInst("i-1", "demo-brioche-27b", nil)
		brioche.ServedName = "ended-name"
		f := &fakeFleet{steps: []fleetStep{{insts: []apitypes.Instance{brioche}}}}
		got := completeCmd(t, newLogsCmd(fakeServeDeps(f)), "logs", "")
		got.wantCode(t, ExitOK)
		if lines := completedLines(got); strings.Join(lines, "\n") != "demo-brioche-27b\tBrioche 27B" {
			t.Errorf("logs entries = %q, want only the ID", lines)
		}
	})
	t.Run("two ended instances with one name", func(t *testing.T) {
		brioche := failedInst("i-1", "demo-brioche-27b", nil)
		brioche.ServedName = "shared-name"
		mirepoix := failedInst("i-2", "demo-mirepoix-9b", nil)
		mirepoix.ServedName = "shared-name"
		f := &fakeFleet{steps: []fleetStep{{insts: []apitypes.Instance{brioche, mirepoix}}}}
		got := completeCmd(t, newLogsCmd(fakeServeDeps(f)), "logs", "")
		got.wantCode(t, ExitOK)
		want := "demo-brioche-27b\tBrioche 27B\ndemo-mirepoix-9b\tMirepoix 9B"
		if lines := completedLines(got); strings.Join(lines, "\n") != want {
			t.Errorf("logs entries = %q, want %q", lines, want)
		}
	})
}

// ModelSettings is a daemon that never answers the settings until the context ends.
func (s slowFleet) ModelSettings(ctx context.Context, _ string) (apitypes.ModelSettingsResponse, error) {
	<-ctx.Done()
	return apitypes.ModelSettingsResponse{}, ctx.Err()
}

// TestCompletionOffersRecipes checks the names that load --recipe offers. A
// name that is not safe to complete is left out, and an unknown model, an
// error, or a slow daemon gives none.
func TestCompletionOffersRecipes(t *testing.T) {
	settings := apitypes.ModelSettingsResponse{Recipes: recipesOf("long", "short", "Bad Name")}
	f := &fakeFleet{models: demoModels(), settings: settings}
	got := completeCmd(t, newLoadCmd(fakeServeDeps(f)), "load", "demo-mirepoix-9b", "--recipe", "")
	got.wantCode(t, ExitOK)
	if lines := completedLines(got); strings.Join(lines, ",") != "long,short" {
		t.Errorf("completed = %q, want long and short", lines)
	}
	if strings.Contains(got.stdout, "Bad Name") {
		t.Errorf("stdout = %q, want no unsafe name", got.stdout)
	}

	tests := []struct {
		name string
		deps func() *serveDeps
		arg  string
	}{
		{"unknown model", func() *serveDeps { return fakeServeDeps(f) }, "nope"},
		{"error of the settings", func() *serveDeps {
			return fakeServeDeps(&fakeFleet{models: demoModels(), settingsErr: client.ErrNoAnswer})
		}, "demo-mirepoix-9b"},
		{"slow daemon", func() *serveDeps {
			d := fakeServeDeps(f)
			d.api = func(config.Layout) (fleetAPI, error) { return slowFleet{f}, nil }
			d.completeWait = 10 * time.Millisecond
			return d
		}, "demo-mirepoix-9b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := completeCmd(t, newLoadCmd(tt.deps()), "load", tt.arg, "--recipe", "")
			got.wantCode(t, ExitOK)
			if lines := completedLines(got); len(lines) != 0 {
				t.Errorf("completed = %q, want none", lines)
			}
		})
	}
}
