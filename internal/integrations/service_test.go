package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/config/configtest"
	"github.com/bambash/spork/internal/gateway"
)

// fakeKeys is the key store of a test. Values are invented.
type fakeKeys struct {
	mu        sync.Mutex
	next      int
	live      map[string]apitypes.GatewayKey
	revoked   []string
	createErr error
	revokeErr error
	values    []string // every value handed out
}

func (k *fakeKeys) ListKeys(context.Context) ([]apitypes.GatewayKey, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := make([]apitypes.GatewayKey, 0, len(k.live))
	for _, key := range k.live {
		out = append(out, key)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (k *fakeKeys) CreateKey(_ context.Context, req apitypes.GatewayKeyCreateRequest) (apitypes.GatewayKeyCreated, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.createErr != nil {
		return apitypes.GatewayKeyCreated{}, k.createErr
	}
	k.next++
	id := "k" + string(rune('0'+k.next))
	value := "example-value-not-a-key-" + id
	key := apitypes.GatewayKey{ID: id, Name: req.Name, Scope: req.Scope}
	k.live[id] = key
	k.values = append(k.values, value)
	return apitypes.GatewayKeyCreated{Key: key, Value: value}, nil
}

func (k *fakeKeys) RevokeKey(_ context.Context, id string) (apitypes.GatewayKey, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.revokeErr != nil {
		return apitypes.GatewayKey{}, k.revokeErr
	}
	key, ok := k.live[id]
	if !ok {
		return apitypes.GatewayKey{}, &gateway.Error{Code: gateway.CodeKeyNotFound, Message: "no key"}
	}
	delete(k.live, id)
	k.revoked = append(k.revoked, id)
	return key, nil
}

type fakeGateway struct{ urls []string }

func (g fakeGateway) GatewaySettings(context.Context) (apitypes.GatewaySettings, error) {
	return apitypes.GatewaySettings{ClientURLs: g.urls}, nil
}

type fakeModels struct {
	mu   sync.Mutex
	list []apitypes.Instance
}

func (m *fakeModels) List() []apitypes.Instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]apitypes.Instance(nil), m.list...)
}

func (m *fakeModels) set(list []apitypes.Instance) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.list = list
}

// readyModel is a loaded model with invented values.
func readyModel() apitypes.Instance {
	return apitypes.Instance{ID: "i-example1", Model: "example-model-7b", ServedName: "example-model-7b",
		State: apitypes.InstanceReady, ContextLength: 32768}
}

type testEnv struct {
	svc    *Service
	home   string
	spork  string
	keys   *fakeKeys
	models *fakeModels
	logs   *bytes.Buffer
	now    *time.Time
}

// newTestEnv builds the service on temporary folders. No test reads the
// real profile.
func newTestEnv(t *testing.T, mutate ...func(*Deps)) *testEnv {
	t.Helper()
	e := &testEnv{home: t.TempDir(), spork: configtest.Home(t), keys: &fakeKeys{live: map[string]apitypes.GatewayKey{}},
		models: &fakeModels{list: []apitypes.Instance{readyModel()}}, logs: &bytes.Buffer{}}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	e.now = &now
	deps := Deps{
		Home: e.home, Layout: config.Layout{Home: e.spork}, Tools: Registry(),
		Keys: e.keys, Gateway: fakeGateway{urls: []string{"http://127.0.0.1:7775/v1"}}, Models: e.models,
		LookPath: func(string) (string, error) { return "", exec.ErrNotFound },
		Getenv:   func(string) string { return "" },
		Now:      func() time.Time { return *e.now },
		Logger:   slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	for _, m := range mutate {
		m(&deps)
	}
	svc, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	e.svc = svc
	return e
}

// install makes the folder of Claude Code, so detect finds it.
func (e *testEnv) install(t *testing.T) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(e.home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// settingsPath is the Claude Code settings file under the temporary home.
func (e *testEnv) settingsPath() string {
	return filepath.Join(e.home, ".claude", "settings.json")
}

// snapshot returns every entry under root with its content. Folders map to
// "".
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			out[rel] = ""
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[rel] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// sampleSettings is a settings file with invented content.
const sampleSettings = `{
  "$schema": "https://json.schemastore.org/claude-code-settings.json",
  "theme": "dark",
  "env": {
    "EXAMPLE_TIMEOUT_MS": "60000"
  },
  "permissions": {
    "allow": ["Bash(npm run lint)"]
  }
}
`

// sampleApplied is sampleSettings after an apply with the value of the
// fake key k1 and model example-model-7b.
const sampleApplied = `{
  "$schema": "https://json.schemastore.org/claude-code-settings.json",
  "theme": "dark",
  "env": {
    "EXAMPLE_TIMEOUT_MS": "60000",
    "ANTHROPIC_BASE_URL": "http://127.0.0.1:7775",
    "ANTHROPIC_AUTH_TOKEN": "example-value-not-a-key-k1",
    "ANTHROPIC_MODEL": "example-model-7b",
    "ANTHROPIC_DEFAULT_OPUS_MODEL": "example-model-7b",
    "ANTHROPIC_DEFAULT_SONNET_MODEL": "example-model-7b",
    "ANTHROPIC_DEFAULT_HAIKU_MODEL": "example-model-7b",
    "CLAUDE_CODE_MAX_CONTEXT_TOKENS": "32768"
  },
  "permissions": {
    "allow": ["Bash(npm run lint)"]
  }
}
`

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// stateOf returns the state of the Claude Code integration.
func (e *testEnv) stateOf(t *testing.T) apitypes.IntegrationState {
	t.Helper()
	list, err := e.svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range list.Integrations {
		if in.ID == "claude-code" {
			return in.State
		}
	}
	t.Fatal("no claude-code integration")
	return ""
}

// codeOf returns the code of an *Error, or "" for another error.
func codeOf(err error) string {
	var coded *Error
	if errors.As(err, &coded) {
		return coded.Code
	}
	return ""
}

// previewAndApply previews and applies the Claude Code integration.
func (e *testEnv) previewAndApply(t *testing.T) apitypes.IntegrationResult {
	t.Helper()
	p, err := e.svc.Preview(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Apply(context.Background(), "claude-code", p.Token)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestNewNeedsFullPathsAndUniqueTools(t *testing.T) {
	base := Deps{
		Home: t.TempDir(), Layout: config.Layout{Home: t.TempDir()}, Tools: Registry(),
		Keys: &fakeKeys{live: map[string]apitypes.GatewayKey{}}, Gateway: fakeGateway{}, Models: &fakeModels{},
	}
	if _, err := New(base); err != nil {
		t.Fatalf("New with full paths: %v", err)
	}
	relative := base
	relative.Home = "relative/home"
	if _, err := New(relative); err == nil {
		t.Error("a relative home folder was accepted")
	}
	relativeSpork := base
	relativeSpork.Layout = config.Layout{Home: "relative/spork"}
	if _, err := New(relativeSpork); err == nil {
		t.Error("a relative Spork home was accepted")
	}
	twice := base
	twice.Tools = append(Registry(), Registry()...)
	if _, err := New(twice); err == nil {
		t.Error("two tools with one ID were accepted")
	}
}

// TestAToolWithAKeyNeedsALaunchWithoutItsFile checks that New refuses a tool
// with its key in its settings file and no launch that works without the file.
// The refusal names the tool, and a tool without a key is not held to it.
func TestAToolWithAKeyNeedsALaunchWithoutItsFile(t *testing.T) {
	claude := toolByID(t, "claude-code")
	noLaunch := claude
	noLaunch.LaunchEnv = nil
	needsFile := claude
	needsFile.LaunchNeedsFile = true
	noLaunchPi := toolByID(t, "pi")
	noLaunchPi.LaunchEnv = nil
	cases := []struct {
		name string
		tool Tool
		bad  bool
	}{
		{name: "a key in a file and no launch", tool: noLaunch, bad: true},
		{name: "a key in a file and a launch that needs the file", tool: needsFile, bad: true},
		{name: "Claude Code as it is", tool: claude},
		{name: "a tool without a key and no launch", tool: noLaunchPi},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := New(Deps{
				Home: t.TempDir(), Layout: config.Layout{Home: t.TempDir()}, Tools: []Tool{c.tool},
				Keys: &fakeKeys{live: map[string]apitypes.GatewayKey{}}, Gateway: fakeGateway{}, Models: &fakeModels{},
			})
			if !c.bad {
				if err != nil {
					t.Errorf("New refused a tool that is allowed: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.tool.ID) {
				t.Error("New did not refuse the tool, or its error does not name the tool")
			}
		})
	}
}

func TestDetect(t *testing.T) {
	t.Run("nothing found", func(t *testing.T) {
		e := newTestEnv(t)
		if got := e.stateOf(t); got != apitypes.IntegrationNotFound {
			t.Fatalf("state = %q, want not_found", got)
		}
	})
	t.Run("program on the search path", func(t *testing.T) {
		var asked []string
		e := newTestEnv(t, func(d *Deps) {
			d.LookPath = func(name string) (string, error) {
				asked = append(asked, name)
				return "/usr/example/bin/claude", nil
			}
		})
		if got := e.stateOf(t); got != apitypes.IntegrationReady {
			t.Fatalf("state = %q, want ready", got)
		}
		if len(asked) == 0 || asked[0] != "claude" {
			t.Fatalf("LookPath asked for %v, want claude", asked)
		}
	})
	t.Run("folder only", func(t *testing.T) {
		e := newTestEnv(t)
		e.install(t)
		if got := e.stateOf(t); got != apitypes.IntegrationReady {
			t.Fatalf("state = %q, want ready", got)
		}
	})
}

func TestManualWhenConfigDirIsSet(t *testing.T) {
	e := newTestEnv(t, func(d *Deps) {
		d.Getenv = func(name string) string {
			if name == "CLAUDE_CONFIG_DIR" {
				return "/example/config"
			}
			return ""
		}
	})
	e.install(t)
	list, err := e.svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := list.Integrations[0]; got.State != apitypes.IntegrationManual || got.Reason == "" {
		t.Fatalf("state = %q reason %q, want manual with a reason", got.State, got.Reason)
	}
	_, err = e.svc.Preview(context.Background(), "claude-code")
	if codeOf(err) != apitypes.CodeIntegrationCannotApply {
		t.Fatalf("preview error = %v, want %s", err, apitypes.CodeIntegrationCannotApply)
	}
}

func TestManualWhenTheFileIsNotJSON(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), `{ "a": 1, }`)
	list, err := e.svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := list.Integrations[0].State; got != apitypes.IntegrationManual {
		t.Fatalf("state = %q, want manual", got)
	}
}

func TestPreviewWritesNothing(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	homeBefore, sporkBefore := snapshot(t, e.home), snapshot(t, e.spork)
	if _, err := e.svc.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Preview(context.Background(), "claude-code"); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(t, e.home); !equalSnapshots(got, homeBefore) {
		t.Errorf("the home folder changed:\nbefore %v\nafter  %v", homeBefore, got)
	}
	if got := snapshot(t, e.spork); !equalSnapshots(got, sporkBefore) {
		t.Errorf("the Spork home changed")
	}
	if len(e.keys.values) != 0 {
		t.Errorf("a preview created %d keys", len(e.keys.values))
	}
}

func equalSnapshots(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || v != w {
			return false
		}
	}
	return true
}

func TestPreviewShowsTheDiffWithTheKeyMasked(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	p, err := e.svc.Preview(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`+    "ANTHROPIC_AUTH_TOKEN": "spork_********",`,
		`"ANTHROPIC_BASE_URL": "http://127.0.0.1:7775"`,
	} {
		if !strings.Contains(p.Diff, want) {
			t.Errorf("the diff lacks %q:\n%s", want, p.Diff)
		}
	}
	if !strings.Contains(strings.Join(p.Notes, "\n"), "first API key of the gateway") {
		t.Errorf("the notes lack the first-key warning: %v", p.Notes)
	}
}

func TestNoModelRefusesPreview(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	e.models.set(nil)
	_, err := e.svc.Preview(context.Background(), "claude-code")
	if codeOf(err) != apitypes.CodeIntegrationNoModel {
		t.Fatalf("preview error = %v, want %s", err, apitypes.CodeIntegrationNoModel)
	}
	if !strings.Contains(err.Error(), "on the Models page") {
		t.Errorf("message = %q, want it to name the Models page", err.Error())
	}
}

func TestApplyNeedsThePreviewToken(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	if _, err := e.svc.Preview(context.Background(), "claude-code"); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", "wrong-token"} {
		_, err := e.svc.Apply(context.Background(), "claude-code", token)
		if codeOf(err) != apitypes.CodeIntegrationTokenInvalid {
			t.Fatalf("apply with %q: error = %v, want %s", token, err, apitypes.CodeIntegrationTokenInvalid)
		}
	}
	if got := readFile(t, e.settingsPath()); got != sampleSettings {
		t.Error("a refused apply changed the file")
	}
	if len(e.keys.values) != 0 {
		t.Error("a refused apply created a key")
	}
}

func TestPreviewTokenWorksOnceAndExpires(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	p, err := e.svc.Preview(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Apply(context.Background(), "claude-code", p.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Undo(context.Background(), "claude-code"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Apply(context.Background(), "claude-code", p.Token); codeOf(err) != apitypes.CodeIntegrationTokenInvalid {
		t.Fatalf("reused token: error = %v, want %s", err, apitypes.CodeIntegrationTokenInvalid)
	}

	p, err = e.svc.Preview(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	*e.now = e.now.Add(PreviewLifetime + time.Second)
	if _, err := e.svc.Apply(context.Background(), "claude-code", p.Token); codeOf(err) != apitypes.CodeIntegrationTokenInvalid {
		t.Fatalf("expired token: error = %v, want %s", err, apitypes.CodeIntegrationTokenInvalid)
	}
}

func TestApplyRefusesWhenTheFileChangedAfterThePreview(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	p, err := e.svc.Preview(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	user := sampleSettings + "\n"
	writeFile(t, e.settingsPath(), user)
	if _, err := e.svc.Apply(context.Background(), "claude-code", p.Token); codeOf(err) != apitypes.CodeIntegrationTokenInvalid {
		t.Fatalf("apply after a file change: error = %v, want %s", err, apitypes.CodeIntegrationTokenInvalid)
	}
	if got := readFile(t, e.settingsPath()); got != user {
		t.Error("the file is not the user's write")
	}
	if len(e.keys.values) != 0 {
		t.Error("a refused apply created a key")
	}
}

func TestApplyRefusesWhenTheModelChangedAfterThePreview(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	p, err := e.svc.Preview(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	other := readyModel()
	other.ServedName, other.Model = "example-model-9b", "example-model-9b"
	e.models.set([]apitypes.Instance{other})
	if _, err := e.svc.Apply(context.Background(), "claude-code", p.Token); codeOf(err) != apitypes.CodeIntegrationTokenInvalid {
		t.Fatalf("apply after a model change: error = %v, want %s", err, apitypes.CodeIntegrationTokenInvalid)
	}
	if len(e.keys.values) != 0 {
		t.Error("a refused apply created a key")
	}
}

func TestApplyBacksUpAndKeepsOtherSettings(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)

	if got := readFile(t, e.settingsPath()); got != sampleApplied {
		t.Fatalf("the settings file:\n%s\nwant:\n%s", got, sampleApplied)
	}
	backup := e.settingsPath() + ".spork-backup-20260102T030405Z"
	if got := readFile(t, backup); got != sampleSettings {
		t.Errorf("the backup differs from the old file")
	}
	journalText := readFile(t, filepath.Join(e.spork, "state", "integrations-journal.json"))
	if strings.Contains(journalText, "example-value-not-a-key") {
		t.Error("the journal holds a key value")
	}
	if !strings.Contains(journalText, digest([]byte(sampleApplied))) {
		t.Error("the journal lacks the SHA-256 of the written file")
	}
	if len(e.keys.live) != 1 {
		t.Fatalf("live keys = %d, want 1", len(e.keys.live))
	}
	for _, k := range e.keys.live {
		if k.Name != "Claude Code" || k.Scope != apitypes.GatewayScopeInferenceModels {
			t.Errorf("key = %+v, want name Claude Code and scope %s", k, apitypes.GatewayScopeInferenceModels)
		}
	}
	if got := e.stateOf(t); got != apitypes.IntegrationApplied {
		t.Errorf("state = %q, want applied", got)
	}
}

func TestApplyCreatesTheFileAndUndoRemovesIt(t *testing.T) {
	// Detect by the program only, so the folder of Claude Code can be missing.
	e := newTestEnv(t, func(d *Deps) {
		d.LookPath = func(string) (string, error) { return "/usr/example/bin/claude", nil }
	})

	e.previewAndApply(t)
	if _, err := os.Stat(e.settingsPath()); err != nil {
		t.Fatalf("apply did not create the file: %v", err)
	}
	if _, err := e.svc.Undo(context.Background(), "claude-code"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.home, ".claude")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("undo left the folder: %v", err)
	}
	if len(e.keys.live) != 0 {
		t.Error("undo left a key live")
	}
	journalText := readFile(t, filepath.Join(e.spork, "state", "integrations-journal.json"))
	if strings.Contains(journalText, "claude-code") {
		t.Error("the journal still holds the entry")
	}
}

func TestUndoRestoresTheBackup(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	backup := e.settingsPath() + ".spork-backup-20260102T030405Z"

	if _, err := e.svc.Undo(context.Background(), "claude-code"); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, e.settingsPath()); got != sampleSettings {
		t.Errorf("undo did not restore the file:\n%s", got)
	}
	if _, err := os.Stat(backup); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the backup is still there: %v", err)
	}
	if len(e.keys.revoked) != 1 {
		t.Errorf("revoked = %v, want one key", e.keys.revoked)
	}
	if got := e.stateOf(t); got != apitypes.IntegrationReady {
		t.Errorf("state = %q, want ready", got)
	}
}

func TestUndoRefusesWhenTheFileChanged(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	writeFile(t, e.settingsPath(), sampleApplied+"# a line of the user\n")

	_, err := e.svc.Undo(context.Background(), "claude-code")
	if codeOf(err) != apitypes.CodeIntegrationFileChanged {
		t.Fatalf("undo error = %v, want %s", err, apitypes.CodeIntegrationFileChanged)
	}
	if !strings.Contains(err.Error(), "changed after Spork wrote it") ||
		!strings.Contains(err.Error(), ".spork-backup-20260102T030405Z") {
		t.Errorf("the message does not say why and name the copy: %v", err)
	}
	if got := readFile(t, e.settingsPath()); !strings.HasSuffix(got, "# a line of the user\n") {
		t.Error("undo changed the user's file")
	}
	if len(e.keys.revoked) != 0 {
		t.Error("a refused undo revoked the key")
	}
	if got := e.stateOf(t); got != apitypes.IntegrationChanged {
		t.Errorf("state = %q, want changed", got)
	}
}

func TestApplyAgainAfterAChange(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	writeFile(t, e.settingsPath(), sampleApplied+"\n")

	p, err := e.svc.Preview(context.Background(), "claude-code")
	if err != nil {
		t.Fatalf("preview from changed: %v", err)
	}
	res, err := e.svc.Apply(context.Background(), "claude-code", p.Token)
	if err != nil {
		t.Fatalf("apply from changed: %v", err)
	}
	if len(e.keys.revoked) != 1 {
		t.Errorf("the first key was not revoked: %v", e.keys.revoked)
	}
	if !strings.Contains(strings.Join(res.Notes, "\n"), ".spork-backup-20260102T030405Z") {
		t.Errorf("the notes do not name the old copy: %v", res.Notes)
	}
}

func TestUndoWithoutApplyIsRefused(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	_, err := e.svc.Undo(context.Background(), "claude-code")
	if codeOf(err) != apitypes.CodeIntegrationNotApplied {
		t.Fatalf("undo error = %v, want %s", err, apitypes.CodeIntegrationNotApplied)
	}
}

func TestApplyFailureRevokesTheKeyAndPutsTheFileBack(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	p, err := e.svc.Preview(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	// A regular file where the state folder belongs makes the journal fail.
	writeFile(t, filepath.Join(e.spork, "state"), "not a folder")

	if _, err := e.svc.Apply(context.Background(), "claude-code", p.Token); err == nil {
		t.Fatal("apply succeeded with a broken journal")
	}
	if got := readFile(t, e.settingsPath()); got != sampleSettings {
		t.Error("a failed apply changed the file")
	}
	if _, err := os.Stat(e.settingsPath() + ".spork-backup-20260102T030405Z"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a copy was left behind: %v", err)
	}
	if len(e.keys.live) != 0 {
		t.Error("a failed apply left a key live")
	}
}

func TestUndoWhenTheKeyCannotBeRevoked(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	e.keys.revokeErr = errors.New("the gateway is busy")

	res, err := e.svc.Undo(context.Background(), "claude-code")
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	if len(res.Notes) != 1 {
		t.Errorf("notes = %v, want one sentence about the key", res.Notes)
	}
}

func TestNoKeyValueInPreviewLogJournalOrAnswers(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer gw.Close()
	e := newTestEnv(t, func(d *Deps) {
		d.Gateway = fakeGateway{urls: []string{gw.URL + "/v1"}}
		d.HTTP = gw.Client()
	})
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)

	var answers []any
	p, err := e.svc.Preview(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	answers = append(answers, p)
	res, err := e.svc.Apply(context.Background(), "claude-code", p.Token)
	if err != nil {
		t.Fatal(err)
	}
	answers = append(answers, res)
	list, err := e.svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	answers = append(answers, list)
	test, err := e.svc.Test(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	answers = append(answers, test)
	undo, err := e.svc.Undo(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	answers = append(answers, undo)

	var blob strings.Builder
	for _, a := range answers {
		b, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		blob.Write(b)
	}
	blob.WriteString(e.logs.String())
	blob.WriteString(readFile(t, filepath.Join(e.spork, "state", "integrations-journal.json")))
	if !strings.Contains(p.Diff, MaskedKey) {
		t.Error("the diff does not show the masked key")
	}
	for _, value := range e.keys.values {
		if strings.Contains(blob.String(), value) {
			t.Errorf("a key value reached an answer, the log or the journal: %s", value)
		}
	}
}

func TestLinkIsRefused(t *testing.T) {
	e := newTestEnv(t)
	other := t.TempDir()
	if err := os.Symlink(other, filepath.Join(e.home, ".claude")); err != nil {
		t.Skipf("cannot make a link here: %v", err)
	}
	writeFile(t, filepath.Join(other, "settings.json"), sampleSettings)

	list, err := e.svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := list.Integrations[0].State; got != apitypes.IntegrationManual {
		t.Fatalf("state = %q, want manual", got)
	}
	if _, err := e.svc.Preview(context.Background(), "claude-code"); err == nil {
		t.Fatal("preview of a linked folder succeeded")
	}
	if got := readFile(t, filepath.Join(other, "settings.json")); got != sampleSettings {
		t.Error("the linked folder changed")
	}
}

func TestReadOnlyRefusesWrites(t *testing.T) {
	e := newTestEnv(t, func(d *Deps) { d.ReadOnly = true })
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	before := snapshot(t, e.home)

	if _, err := e.svc.Preview(context.Background(), "claude-code"); err != nil {
		t.Fatalf("preview in demo mode: %v", err)
	}
	if _, err := e.svc.Apply(context.Background(), "claude-code", "token"); codeOf(err) != apitypes.CodeIntegrationReadOnly {
		t.Errorf("apply: %v, want %s", err, apitypes.CodeIntegrationReadOnly)
	}
	if _, err := e.svc.Undo(context.Background(), "claude-code"); codeOf(err) != apitypes.CodeIntegrationReadOnly {
		t.Errorf("undo: %v, want %s", err, apitypes.CodeIntegrationReadOnly)
	}
	if _, err := e.svc.Test(context.Background(), "claude-code"); codeOf(err) != apitypes.CodeIntegrationReadOnly {
		t.Errorf("test: %v, want %s", err, apitypes.CodeIntegrationReadOnly)
	}
	if !equalSnapshots(snapshot(t, e.home), before) {
		t.Error("demo mode changed the home folder")
	}
}

func TestTestSendsTheSettingsOfTheFile(t *testing.T) {
	var got struct {
		path, auth, version string
		body                map[string]any
	}
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path = r.URL.Path
		got.auth = r.Header.Get("Authorization")
		got.version = r.Header.Get("anthropic-version")
		_ = json.NewDecoder(r.Body).Decode(&got.body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer gw.Close()
	e := newTestEnv(t, func(d *Deps) {
		d.Gateway = fakeGateway{urls: []string{gw.URL + "/v1"}}
		d.HTTP = gw.Client()
	})
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)

	res, err := e.svc.Test(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Status != http.StatusOK {
		t.Fatalf("test = %+v, want OK", res)
	}
	if got.path != "/v1/messages" {
		t.Errorf("path = %q, want /v1/messages", got.path)
	}
	if got.auth != "Bearer example-value-not-a-key-k1" {
		t.Errorf("authorization = %q", got.auth)
	}
	if got.version != "2023-06-01" {
		t.Errorf("anthropic-version = %q", got.version)
	}
	if got.body["model"] != "example-model-7b" || got.body["max_tokens"] != float64(1) {
		t.Errorf("body = %v", got.body)
	}
}

func TestTestWhenTheModelIsNotLoaded(t *testing.T) {
	hits := 0
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer gw.Close()
	e := newTestEnv(t, func(d *Deps) {
		d.Gateway = fakeGateway{urls: []string{gw.URL + "/v1"}}
		d.HTTP = gw.Client()
	})
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	e.models.set(nil)

	res, err := e.svc.Test(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || !strings.Contains(res.Message, "example-model-7b") {
		t.Errorf("test = %+v, want a refused test that names the model", res)
	}
	if hits != 0 {
		t.Errorf("the gateway got %d requests", hits)
	}
}

func TestTestMessageNeverHoldsTheKey(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key ` + r.Header.Get("Authorization") + `"}}`))
	}))
	defer gw.Close()
	e := newTestEnv(t, func(d *Deps) {
		d.Gateway = fakeGateway{urls: []string{gw.URL + "/v1"}}
		d.HTTP = gw.Client()
	})
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)

	res, err := e.svc.Test(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	if res.OK || res.Status != http.StatusUnauthorized {
		t.Fatalf("test = %+v, want a 401 answer", res)
	}
	if strings.Contains(res.Message, "example-value-not-a-key") {
		t.Errorf("the message holds the key: %s", res.Message)
	}
	if !strings.Contains(res.Message, MaskedKey) {
		t.Errorf("the message does not show the masked key: %s", res.Message)
	}
}

func TestTestWritesNothing(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer gw.Close()
	e := newTestEnv(t, func(d *Deps) {
		d.Gateway = fakeGateway{urls: []string{gw.URL + "/v1"}}
		d.HTTP = gw.Client()
	})
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	homeBefore, sporkBefore := snapshot(t, e.home), snapshot(t, e.spork)
	if _, err := e.svc.Test(context.Background(), "claude-code"); err != nil {
		t.Fatal(err)
	}
	if !equalSnapshots(snapshot(t, e.home), homeBefore) || !equalSnapshots(snapshot(t, e.spork), sporkBefore) {
		t.Error("a test changed a file")
	}
}

// toolByID returns the registered tool with the ID.
func toolByID(t *testing.T, id string) Tool {
	t.Helper()
	for _, tool := range Registry() {
		if tool.ID == id {
			return tool
		}
	}
	t.Fatalf("no tool %q", id)
	return Tool{}
}

// TestNewToolsPreviewApplyUndo runs the one-step setup of the tools that
// read their key from the environment. The file holds no key, so apply
// makes no key.
func TestNewToolsPreviewApplyUndo(t *testing.T) {
	cases := []struct {
		id      string
		sample  string
		present bool
	}{
		{id: "pi", sample: piSample, present: true},
		{id: "openclaw", sample: openClawSample, present: true},
		{id: "hermes", sample: hermesSample, present: true},
		{id: "pi", present: false},
		{id: "openclaw", present: false},
		{id: "hermes", present: false},
	}
	for _, tc := range cases {
		name := tc.id + " without a file"
		if tc.present {
			name = tc.id + " with a file"
		}
		t.Run(name, func(t *testing.T) {
			tool := toolByID(t, tc.id)
			e := newTestEnv(t, func(d *Deps) {
				d.LookPath = func(string) (string, error) { return "/example/bin/" + tool.Program, nil }
			})
			ctx := context.Background()
			path := filepath.Join(append([]string{e.home}, tool.File...)...)
			if tc.present {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				writeFile(t, path, tc.sample)
			}

			before := snapshot(t, e.home)
			p, err := e.svc.Preview(ctx, tc.id)
			if err != nil {
				t.Fatal(err)
			}
			if !equalSnapshots(before, snapshot(t, e.home)) {
				t.Error("the preview wrote a file")
			}
			if !strings.Contains(p.Diff, "127.0.0.1:7775/v1") {
				t.Errorf("the diff lacks the gateway address:\n%s", p.Diff)
			}

			if _, err := e.svc.Apply(ctx, tc.id, p.Token); err != nil {
				t.Fatal(err)
			}
			got := readFile(t, path)
			if strings.Contains(got, "spork_") {
				t.Errorf("the file holds a key:\n%s", got)
			}
			if !strings.Contains(got, "127.0.0.1:7775/v1") {
				t.Errorf("the file lacks the gateway address:\n%s", got)
			}
			if len(e.keys.live) != 0 {
				t.Errorf("apply made %d keys, want none", len(e.keys.live))
			}
			if tc.present {
				backup := path + ".spork-backup-20260102T030405Z"
				if got := readFile(t, backup); got != tc.sample {
					t.Errorf("the backup differs from the old file")
				}
			}

			if _, err := e.svc.Undo(ctx, tc.id); err != nil {
				t.Fatal(err)
			}
			if tc.present {
				if got := readFile(t, path); got != tc.sample {
					t.Errorf("undo did not put back the old file:\n%s", got)
				}
				return
			}
			if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("undo left the file: %v", err)
			}
			if _, err := os.Stat(filepath.Join(e.home, tool.Dir[0])); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("undo left the folder %s: %v", tool.Dir[0], err)
			}
		})
	}
}

// TestUnreadableSettingsAreLeftAlone checks the forms of a settings file
// that the editors refuse. The state is manual, preview and apply change
// nothing, and no backup is made.
func TestUnreadableSettingsAreLeftAlone(t *testing.T) {
	cases := []struct {
		name, id, text string
	}{
		{"openclaw unquoted key", "openclaw", "{\n  gateway: {\"port\": 18789}\n}\n"},
		{"openclaw single-quoted string", "openclaw", "{\n  \"gateway\": {\"mode\": 'local'}\n}\n"},
		{"openclaw hex number", "openclaw", "{\n  \"gateway\": {\"port\": 0x4a}\n}\n"},
		{"openclaw Infinity", "openclaw", "{\n  \"gateway\": {\"timeout\": Infinity}\n}\n"},
		{"pi comment", "pi", "{\n  // my settings\n  \"providers\": {}\n}\n"},
		{"hermes tab indent", "hermes", "model:\n\tprovider: \"auto\"\n"},
		{"hermes flow block", "hermes", "model: {provider: auto}\n"},
		{"hermes anchor", "hermes", "model: &a\n  provider: x\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := toolByID(t, tc.id)
			e := newTestEnv(t, func(d *Deps) {
				d.LookPath = func(string) (string, error) { return "/example/bin/" + tool.Program, nil }
			})
			ctx := context.Background()
			path := filepath.Join(append([]string{e.home}, tool.File...)...)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, tc.text)
			before := snapshot(t, e.home)

			list, err := e.svc.List(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, in := range list.Integrations {
				if in.ID == tc.id && in.State != apitypes.IntegrationManual {
					t.Errorf("state = %q, want manual", in.State)
				}
			}
			if _, err := e.svc.Preview(ctx, tc.id); codeOf(err) != apitypes.CodeIntegrationCannotApply {
				t.Errorf("preview error = %v, want the cannot-apply code", err)
			}
			if _, err := e.svc.Apply(ctx, tc.id, "example-token-not-issued"); err == nil {
				t.Error("apply with a token that was never issued succeeded")
			}
			if !equalSnapshots(before, snapshot(t, e.home)) {
				t.Error("a file or folder changed")
			}
			if got := readFile(t, path); got != tc.text {
				t.Errorf("the settings file changed:\n%s", got)
			}
			if backups, _ := filepath.Glob(path + ".spork-backup-*"); len(backups) != 0 {
				t.Errorf("a backup was made: %v", backups)
			}
		})
	}
}

// TestOpenClawTrailingCommaStaysValid checks that the editor accepts a
// trailing comma, so the edit goes through and the file is still valid.
func TestOpenClawTrailingCommaStaysValid(t *testing.T) {
	tool := toolByID(t, "openclaw")
	e := newTestEnv(t, func(d *Deps) {
		d.LookPath = func(string) (string, error) { return "/example/bin/openclaw", nil }
	})
	ctx := context.Background()
	path := filepath.Join(append([]string{e.home}, tool.File...)...)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "{\n  \"gateway\": {\"port\": 18789,},\n}\n")
	p, err := e.svc.Preview(ctx, tool.ID)
	if err != nil {
		t.Fatalf("preview of a file with trailing commas: %v", err)
	}
	if _, err := e.svc.Apply(ctx, tool.ID, p.Token); err != nil {
		t.Fatal(err)
	}
	got := readFile(t, path)
	if err := checkFormat(tool.Format, []byte(got)); err != nil {
		t.Errorf("the edited file is not valid: %v\n%s", err, got)
	}
	if !strings.Contains(got, `"baseUrl": "http://127.0.0.1:7775/v1"`) {
		t.Errorf("the edit is missing:\n%s", got)
	}
}

// TestHermesRefusedFormsChangeNothingThroughTheService runs every form that
// the YAML editor refuses through Preview and Apply. Preview gives the manual
// state and the cannot-apply code, Apply without a token fails, and the file
// keeps its bytes with no backup beside it.
func TestHermesRefusedFormsChangeNothingThroughTheService(t *testing.T) {
	for _, tc := range yamlRefusalCases() {
		t.Run(tc.name, func(t *testing.T) {
			tool := toolByID(t, "hermes")
			e := newTestEnv(t, func(d *Deps) {
				d.LookPath = func(string) (string, error) { return "/example/bin/" + tool.Program, nil }
			})
			ctx := context.Background()
			path := filepath.Join(append([]string{e.home}, tool.File...)...)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, tc.in)
			before := snapshot(t, e.home)

			if _, err := e.svc.Preview(ctx, "hermes"); codeOf(err) != apitypes.CodeIntegrationCannotApply {
				t.Errorf("preview error = %v, want the cannot-apply code", err)
			}
			if _, err := e.svc.Apply(ctx, "hermes", "example-token-not-issued"); err == nil {
				t.Error("apply with a token that was never issued succeeded")
			}
			if !equalSnapshots(before, snapshot(t, e.home)) {
				t.Error("a file or folder changed")
			}
			if got := readFile(t, path); got != tc.in {
				t.Errorf("the settings file changed:\n%q", got)
			}
			if backups, _ := filepath.Glob(path + ".spork-backup-*"); len(backups) != 0 {
				t.Errorf("a backup was made: %v", backups)
			}
		})
	}
}

// Settings files with invented secrets. Each secret is the word canary and
// a number, so no scanner takes it for a key.
const claudeCodeSecrets = `{
  "env": {
    "ANTHROPIC_AUTH_TOKEN": "canary-1",
    "ANTHROPIC_API_KEY": "canary-2",
    "ANTHROPIC_BASE_URL": "https://user:canary-3@example.invalid/v1",
    "EXAMPLE_NOTE": "canary-4 \u001b"
  }
}
`

const claudeCodeOneLine = `{"env": {"ANTHROPIC_AUTH_TOKEN": "canary-5", "EXAMPLE_TOKEN": "canary-6"}, "theme": "dark"}
`

const codexSecrets = "# my settings \x1b\n" + `model = "canary-model" # canary-comment
approval_policy = "on-request"
model_provider = "other"

[model_providers.other]
name = "Other"
http_headers = { Authorization = "canary-header" }

[model_providers.spork]
name = "Old"
base_url = "https://old.example.invalid/v1?token=canary-7"
experimental = "canary-8"
`

const openCodeSecrets = `{
  // canary-comment
  "$schema": "https://opencode.ai/config.json",
  "providers": {
    "spork": {
      "settings": {"apiKey": "canary-9", "baseURL": "https://old.example.invalid/v1"},
      "headers": {"Authorization": "canary-10"}
    }
  }
}
`

const piSecrets = `{
  "providers": {
    "spork": {
      "baseUrl": "https://old.example.invalid/v1",
      "apiKey": "canary-11",
      "models": [{"id": "example-old", "headers": {"Authorization": "canary-12"}}]
    },
    "other": {"apiKey": "canary-13", "headers": {"X-Key": "canary-14"}}
  }
}
`

const openClawSecrets = `{
  // canary-comment
  "models": {
    "providers": {
      "spork": {
        "baseUrl": "https://old.example.invalid/v1",
        "apiKey": "canary-15",
        "models": [{"id": "example-old"}]
      }
    }
  }
}
`

const hermesSecrets = `# my settings
model:
  default: "example/remote-model"  # canary-comment
  provider: "canary-16"
  api_key: "canary-17"
  base_url: "https://user:canary-18@example.invalid/v1"
other:
  token: "canary-19"  # canary-20
`

// TestPreviewShowsNoTextOfTheFile checks that a preview of a settings file
// with invented secrets shows none of them, in the answer or in the log.
// A replaced value shows as a fixed mask.
func TestPreviewShowsNoTextOfTheFile(t *testing.T) {
	cases := []struct {
		name string
		id   string
		file string
	}{
		{name: "claude code", id: "claude-code", file: claudeCodeSecrets},
		{name: "claude code on one line", id: "claude-code", file: claudeCodeOneLine},
		{name: "codex", id: "codex", file: codexSecrets},
		{name: "opencode", id: "opencode", file: openCodeSecrets},
		{name: "pi", id: "pi", file: piSecrets},
		{name: "openclaw", id: "openclaw", file: openClawSecrets},
		{name: "hermes", id: "hermes", file: hermesSecrets},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := toolByID(t, tc.id)
			e := newTestEnv(t, func(d *Deps) {
				d.LookPath = func(string) (string, error) { return "/example/bin/" + tool.Program, nil }
			})
			path := filepath.Join(append([]string{e.home}, tool.File...)...)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, tc.file)

			p, err := e.svc.Preview(context.Background(), tc.id)
			if err != nil {
				t.Fatal(err)
			}
			// The new key also holds the mask, so the check looks at a removed
			// line: the old value of a setting that Spork writes, hidden.
			hidden := false
			for _, line := range strings.Split(p.Diff, "\n") {
				if strings.HasPrefix(line, "-") && strings.Contains(line, `"********"`) {
					hidden = true
				}
			}
			if !hidden {
				t.Errorf("no removed line shows a hidden old value:\n%s", p.Diff)
			}
			b, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			blob := string(b) + e.logs.String()
			for _, bad := range []string{"canary", "\x1b", `\u001b`} {
				if strings.Contains(blob, bad) {
					t.Errorf("the answer or the log holds %q:\n%s", bad, p.Diff)
				}
			}
		})
	}
}

// TestPreviewAfterAnApplyShowsNoKey previews again after an apply, when the
// file holds the key of the first apply. The old key shows nowhere, and the
// second apply still works.
func TestPreviewAfterAnApplyShowsNoKey(t *testing.T) {
	e := newTestEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	writeFile(t, e.settingsPath(), sampleApplied+"\n")

	p, err := e.svc.Preview(context.Background(), "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	old := e.keys.values[0]
	if strings.Contains(string(b)+e.logs.String(), old) {
		t.Errorf("the answer or the log holds the key of the first apply")
	}
	for _, want := range []string{
		`-    "ANTHROPIC_AUTH_TOKEN": "********",`,
		`+    "ANTHROPIC_AUTH_TOKEN": "spork_********",`,
	} {
		if !strings.Contains(p.Diff, want) {
			t.Errorf("the diff lacks %q:\n%s", want, p.Diff)
		}
	}
	if _, err := e.svc.Apply(context.Background(), "claude-code", p.Token); err != nil {
		t.Errorf("apply with the token of the second preview: %v", err)
	}
}

// TestPreviewOfAFileWithAControlCharacter checks that a settings file with a
// raw escape character is refused, and that the refusal holds no such byte.
func TestPreviewOfAFileWithAControlCharacter(t *testing.T) {
	tool := toolByID(t, "hermes")
	e := newTestEnv(t, func(d *Deps) {
		d.LookPath = func(string) (string, error) { return "/example/bin/" + tool.Program, nil }
	})
	path := filepath.Join(append([]string{e.home}, tool.File...)...)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "# my settings \x1b\nmodel:\n  default: \"canary-21\"\n")

	_, err := e.svc.Preview(context.Background(), "hermes")
	if codeOf(err) != apitypes.CodeIntegrationCannotApply {
		t.Fatalf("preview error = %v, want the cannot-apply code", err)
	}
	if strings.Contains(err.Error()+e.logs.String(), "\x1b") {
		t.Errorf("the error or the log holds the escape character: %v", err)
	}
}

// modelLines counts the lines of a TOML file that set model, in any form
// that a reader takes for the key: bare, in single quotes, or with an escape.
func modelLines(content string) int {
	n := 0
	for _, line := range strings.Split(strings.TrimPrefix(content, "\xef\xbb\xbf"), "\n") {
		line = strings.TrimSpace(line)
		for _, key := range []string{"model", "'model'", `"mod\u0065l"`} {
			if rest, ok := strings.CutPrefix(line, key); ok && strings.HasPrefix(strings.TrimSpace(rest), "=") {
				n++
			}
		}
	}
	return n
}

// TestCodexKeyInAnotherFormIsReplacedOnce checks that the key of the model is
// replaced where the file writes it in another form, and is not written a
// second time.
func TestCodexKeyInAnotherFormIsReplacedOnce(t *testing.T) {
	cases := []struct{ name, file string }{
		{"single-quoted key", "'model' = \"canary-1\"\napproval = \"on\"\n"},
		{"byte-order mark", "\xef\xbb\xbfmodel = \"canary-1\"\napproval = \"on\"\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := toolByID(t, "codex")
			e := newTestEnv(t, func(d *Deps) {
				d.LookPath = func(string) (string, error) { return "/example/bin/" + tool.Program, nil }
			})
			ctx := context.Background()
			path := filepath.Join(append([]string{e.home}, tool.File...)...)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, tc.file)

			p, err := e.svc.Preview(ctx, "codex")
			if err != nil {
				t.Fatal(err)
			}
			removed := false
			for _, line := range strings.Split(p.Diff, "\n") {
				if strings.HasPrefix(line, "-") && strings.Contains(line, "model") && strings.Contains(line, `"********"`) {
					removed = true
				}
			}
			if !removed {
				t.Errorf("no removed line shows the old model:\n%s", p.Diff)
			}
			if b, _ := json.Marshal(p); strings.Contains(string(b)+e.logs.String(), "canary") {
				t.Error("the preview or the log holds text of the file")
			}
			if _, err := e.svc.Apply(ctx, "codex", p.Token); err != nil {
				t.Fatal(err)
			}
			got := readFile(t, path)
			if n := modelLines(got); n != 1 {
				t.Fatalf("the file sets model %d times:\n%s", n, got)
			}
			if !strings.Contains(got, "= \"example-model-7b\"") || strings.Contains(got, "canary-1") {
				t.Fatalf("the model value is not the new one:\n%s", got)
			}
		})
	}
}

// TestARefusalNamesTheLineAndNoTextOfTheFile checks a file that the editors
// cannot change safely. The list and the preview give the same text. That
// text names a line and holds no text of the file.
func TestARefusalNamesTheLineAndNoTextOfTheFile(t *testing.T) {
	cases := []struct{ name, id, file string }{
		{"codex with a key twice", "codex", "model = \"canary-1\"\nmodel = \"canary-2\"\n"},
		{"claude code with a byte-order mark", "claude-code", "\xef\xbb\xbf{\n  \"theme\": \"canary\"\n}\n"},
		{"hermes with a quoted key", "hermes", "\"model\": \"canary\"\nx: 1\n"},
		{"openclaw with a string without an end", "openclaw", "{\n  \"theme\": \"canary\n}\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := toolByID(t, tc.id)
			e := newTestEnv(t, func(d *Deps) {
				d.LookPath = func(string) (string, error) { return "/example/bin/" + tool.Program, nil }
			})
			ctx := context.Background()
			path := filepath.Join(append([]string{e.home}, tool.File...)...)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, tc.file)
			before := snapshot(t, e.home)

			list, err := e.svc.List(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var state apitypes.IntegrationState
			var reason string
			for _, in := range list.Integrations {
				if in.ID == tc.id {
					state, reason = in.State, in.Reason
				}
			}
			if state != apitypes.IntegrationManual {
				t.Fatalf("state = %q, want manual", state)
			}
			_, err = e.svc.Preview(ctx, tc.id)
			if codeOf(err) != apitypes.CodeIntegrationCannotApply {
				t.Fatalf("preview error = %v, want the cannot-apply code", err)
			}
			msg := err.Error()
			if reason != msg {
				t.Errorf("list reason = %q, preview = %q", reason, msg)
			}
			if !strings.HasPrefix(msg, "Spork cannot change this file: ") || !strings.Contains(msg, "line ") {
				t.Errorf("the text does not name a line: %q", msg)
			}
			if _, err := e.svc.Apply(ctx, tc.id, "example-token-not-issued"); err == nil {
				t.Error("apply with a token that was never issued succeeded")
			}
			b, _ := json.Marshal(list)
			if blob := string(b) + msg + e.logs.String(); strings.Contains(blob, "canary") {
				t.Errorf("the list, the error or the log holds text of the file:\n%s", blob)
			}
			if !equalSnapshots(before, snapshot(t, e.home)) {
				t.Error("a file or folder changed")
			}
		})
	}
}

// TestCodexKeyTwiceAfterAnApplyIsRefused checks a file that Spork set up, and
// that a person then changed so that the top-level model is set twice. The state is
// changed, and the preview gives the sentence of a refusal. The file stays.
func TestCodexKeyTwiceAfterAnApplyIsRefused(t *testing.T) {
	tool := toolByID(t, "codex")
	e := newTestEnv(t, func(d *Deps) {
		d.LookPath = func(string) (string, error) { return "/example/bin/" + tool.Program, nil }
	})
	ctx := context.Background()
	path := filepath.Join(append([]string{e.home}, tool.File...)...)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "approval = \"on\"\n")
	p, err := e.svc.Preview(ctx, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Apply(ctx, "codex", p.Token); err != nil {
		t.Fatal(err)
	}
	// Apply put model at the top of the file. A second one above it is a
	// second definition of the top-level key.
	writeFile(t, path, "model = \"canary-1\"\n"+readFile(t, path))
	list, err := e.svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range list.Integrations {
		if in.ID == "codex" && in.State != apitypes.IntegrationChanged {
			t.Fatalf("state = %q, want changed", in.State)
		}
	}
	before := readFile(t, path)
	_, err = e.svc.Preview(ctx, "codex")
	if codeOf(err) != apitypes.CodeIntegrationCannotApply {
		t.Fatalf("preview error = %v, want the cannot-apply code", err)
	}
	if !strings.HasPrefix(err.Error(), "Spork cannot change this file: line ") {
		t.Errorf("preview text = %q", err.Error())
	}
	if strings.Contains(err.Error()+e.logs.String(), "canary") {
		t.Error("the error or the log holds text of the file")
	}
	if got := readFile(t, path); got != before {
		t.Errorf("the file changed:\n%s", got)
	}
}

// TestApplyEditsNamesTheLineOfTheFile checks that a refusal names a line of
// the file as the person has it, and not a line of a document that earlier
// edits changed (D1662). Each input is refused by a Codex edit, with and
// without a context length.
func TestApplyEditsNamesTheLineOfTheFile(t *testing.T) {
	tests := []struct{ name, doc, line string }{
		{"table array", "[[model_providers]]\nname = \"x\"\n", "line 1 "},
		{"key twice", "[model_providers.spork]\nname = \"a\"\nname = \"b\"\n", "line 3 "},
		{"value not scalar", "[model_providers.spork]\nbase_url = []\n", "line 2 "},
	}
	sets := map[string]Settings{
		"without a context length": {Key: SnippetKey, Model: SnippetModel},
		"with a context length":    {Key: SnippetKey, Model: SnippetModel, ContextLength: 1},
	}
	for _, tt := range tests {
		for name, set := range sets {
			t.Run(tt.name+" "+name, func(t *testing.T) {
				_, err := applyEdits(FormatTOML, []byte(tt.doc), toolByID(t, "codex").Edits(set))
				if err == nil {
					t.Fatal("no error")
				}
				if !strings.HasPrefix(err.Error(), tt.line) {
					t.Fatalf("error = %q, want it to start with %q", err.Error(), tt.line)
				}
			})
		}
	}
}

// TestApplyEditsChecksTheFormatFirst checks that a file the editors cannot
// read gives its own refusal, not the text of a check of the result.
func TestApplyEditsChecksTheFormatFirst(t *testing.T) {
	doc := "{\n  // note\n  \"theme\": \"dark\"\n}\n"
	edits := toolByID(t, "claude-code").Edits(Settings{Key: SnippetKey, Model: SnippetModel})
	_, err := applyEdits(FormatJSON, []byte(doc), edits)
	if err == nil || err.Error() != "the file is not valid JSON" {
		t.Fatalf("error = %v, want %q", err, "the file is not valid JSON")
	}
}

// TestCodexContextKeyInAFormThatCannotChangeIsRefused checks the trial edit of
// the list, which writes a context length. A file in which that key cannot be
// changed is listed as manual, with the text of the preview.
func TestCodexContextKeyInAFormThatCannotChangeIsRefused(t *testing.T) {
	tool := toolByID(t, "codex")
	e := newTestEnv(t, func(d *Deps) {
		d.LookPath = func(string) (string, error) { return "/example/bin/" + tool.Program, nil }
	})
	ctx := context.Background()
	path := filepath.Join(append([]string{e.home}, tool.File...)...)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "model_context_window = [1]\n")

	list, err := e.svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var state apitypes.IntegrationState
	var reason string
	for _, in := range list.Integrations {
		if in.ID == "codex" {
			state, reason = in.State, in.Reason
		}
	}
	if state != apitypes.IntegrationManual {
		t.Fatalf("state = %q, want manual", state)
	}
	_, err = e.svc.Preview(ctx, "codex")
	if codeOf(err) != apitypes.CodeIntegrationCannotApply {
		t.Fatalf("preview error = %v, want the cannot-apply code", err)
	}
	if reason != err.Error() {
		t.Errorf("list reason = %q, preview = %q", reason, err.Error())
	}
	if !strings.HasPrefix(reason, "Spork cannot change this file: line 1 ") {
		t.Errorf("reason = %q", reason)
	}
}

// TestCodexListAndPreviewGiveTheSameLine checks a file that is refused by a
// second definition, when the model has a known context length. The list and
// the preview give the same line.
func TestCodexListAndPreviewGiveTheSameLine(t *testing.T) {
	tool := toolByID(t, "codex")
	e := newTestEnv(t, func(d *Deps) {
		d.LookPath = func(string) (string, error) { return "/example/bin/" + tool.Program, nil }
	})
	ctx := context.Background()
	path := filepath.Join(append([]string{e.home}, tool.File...)...)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "[model_providers.spork]\nname = \"a\"\nname = \"b\"\n")

	list, err := e.svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var reason string
	for _, in := range list.Integrations {
		if in.ID == "codex" {
			reason = in.Reason
		}
	}
	_, err = e.svc.Preview(ctx, "codex")
	if codeOf(err) != apitypes.CodeIntegrationCannotApply {
		t.Fatalf("preview error = %v, want the cannot-apply code", err)
	}
	if reason != err.Error() || !strings.HasPrefix(reason, "Spork cannot change this file: line 3 ") {
		t.Errorf("list reason = %q, preview = %q", reason, err.Error())
	}
}
