package fleet

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
)

// tickingNow returns a clock that moves one minute at each call. It starts a
// day after testStart, later than every time that a test writes by hand.
func tickingNow() func() time.Time {
	at := testStart().Add(24 * time.Hour)
	return func() time.Time {
		at = at.Add(time.Minute)
		return at
	}
}

// openSavedIn opens the saved settings in the folder, with a log that the
// test can read.
func openSavedIn(t *testing.T, dir string) (*savedSettings, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	s := openSavedSettings(filepath.Join(dir, savedSettingsFile), tickingNow(), slog.New(slog.NewTextHandler(&logs, nil)))
	return s, &logs
}

// writeSavedJSON writes the value as the file of the saved settings in the
// folder.
func writeSavedJSON(t *testing.T, dir string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, savedSettingsFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// savedJSONEntry is one entry of a file that a test writes by hand.
func savedJSONEntry(options map[string]any) map[string]any {
	return map[string]any{"options": options, "changed": "2031-03-04T05:06:07Z"}
}

func TestSavedSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, _ := openSavedIn(t, dir)
	want := engine.Options{
		"context": engine.Int(4096), "fail": engine.String("load"),
		"load-time": engine.Float(0.5), "warm-start": engine.Bool(true),
	}
	if err := s.set("demo-alder-3b", want); err != nil {
		t.Fatalf("set: %v", err)
	}
	again, logs := openSavedIn(t, dir)
	if got := again.get("demo-alder-3b"); !reflect.DeepEqual(got, want) {
		t.Errorf("get after a new open = %v, want %v", got, want)
	}
	if got := again.get("demo-other-1b"); got != nil {
		t.Errorf("get of a model with nothing saved = %v, want nil", got)
	}
	if logs.Len() != 0 {
		t.Errorf("log = %q, want nothing", logs.String())
	}
}

func TestSavedSettingsWithNoOptionsAreRemoved(t *testing.T) {
	dir := t.TempDir()
	s, _ := openSavedIn(t, dir)
	if err := s.set("demo-alder-3b", engine.Options{"context": engine.Int(4096)}); err != nil {
		t.Fatal(err)
	}
	if err := s.set("demo-alder-3b", nil); err != nil {
		t.Fatalf("set with no options: %v", err)
	}
	if got := s.get("demo-alder-3b"); got != nil {
		t.Errorf("get = %v, want nil", got)
	}
	again, _ := openSavedIn(t, dir)
	if got := again.get("demo-alder-3b"); got != nil {
		t.Errorf("get after a new open = %v, want nil", got)
	}
}

func TestSavedSettingsKeepAtMostMaxModels(t *testing.T) {
	dir := t.TempDir()
	models := map[string]any{}
	for i := range savedSettingsMax + 1 {
		models[fmt.Sprintf("demo-model-%03d", i)] = map[string]any{
			"options": map[string]any{"context": 4096},
			"changed": testStart().Add(time.Duration(i) * time.Minute),
		}
	}
	writeSavedJSON(t, dir, map[string]any{"version": savedSettingsVersion, "models": models})

	s, logs := openSavedIn(t, dir)
	if n := len(s.models); n != savedSettingsMax {
		t.Fatalf("kept %d models, want %d", n, savedSettingsMax)
	}
	if s.get("demo-model-000") != nil {
		t.Error("the oldest model was kept")
	}
	if !strings.Contains(logs.String(), "dropped=1") {
		t.Errorf("log = %q, want one dropped entry", logs.String())
	}

	if err := s.set("demo-model-new", engine.Options{"context": engine.Int(8192)}); err != nil {
		t.Fatal(err)
	}
	if s.get("demo-model-001") != nil {
		t.Error("a save beyond the limit kept the oldest model")
	}
	if s.get("demo-model-new") == nil {
		t.Error("the new model was not saved")
	}
	if n := len(s.models); n != savedSettingsMax {
		t.Errorf("holds %d models after the save, want %d", n, savedSettingsMax)
	}
}

func TestSavedSettingsStayWithinTheSizeOfTheFile(t *testing.T) {
	dir := t.TempDir()
	s, _ := openSavedIn(t, dir)
	big := engine.Options{}
	for i := range apitypes.StartOptionsMax {
		big[fmt.Sprintf("text-%02d", i)] = engine.String(strings.Repeat("x", apitypes.StartOptionTextMaxBytes))
	}
	// One model takes about a quarter of the file.
	for i := range 5 {
		if err := s.set(fmt.Sprintf("demo-big-%d", i), big); err != nil {
			t.Fatalf("set %d: %v", i, err)
		}
	}
	if s.get("demo-big-0") != nil {
		t.Error("the oldest model was kept")
	}
	if s.get("demo-big-4") == nil {
		t.Error("the newest model was not saved")
	}
	info, err := os.Stat(filepath.Join(dir, savedSettingsFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > savedSettingsMaxBytes {
		t.Errorf("the file has %d bytes, want %d at most", info.Size(), savedSettingsMaxBytes)
	}
}

func TestSavedSettingsFromADamagedFileAreMovedAside(t *testing.T) {
	tests := []struct {
		name    string
		content []byte
	}{
		{"not JSON", []byte("{not json")},
		{"another version", []byte(`{"version":99,"models":{"demo-alder-3b":{"options":{"context":4096},"changed":"2031-03-04T05:06:07Z"}}}`)},
		{"a list as a value", []byte(`{"version":1,"models":{"demo-alder-3b":{"options":{"context":[1,2]},"changed":"2031-03-04T05:06:07Z"}}}`)},
		{"too large", bytes.Repeat([]byte(" "), savedSettingsMaxBytes+1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, savedSettingsFile), tt.content, 0o600); err != nil {
				t.Fatal(err)
			}
			s, logs := openSavedIn(t, dir)
			if len(s.models) != 0 {
				t.Errorf("holds %d models, want none", len(s.models))
			}
			if !strings.Contains(logs.String(), "is damaged") {
				t.Errorf("log = %q, want the reason", logs.String())
			}
			aside, _ := filepath.Glob(filepath.Join(dir, "model-settings.unreadable-*.json"))
			if len(aside) != 1 {
				t.Errorf("the files moved aside = %d, want 1", len(aside))
			}
			if err := s.set("demo-alder-3b", engine.Options{"context": engine.Int(4096)}); err != nil {
				t.Fatalf("set: %v", err)
			}
			again, _ := openSavedIn(t, dir)
			if again.get("demo-alder-3b") == nil {
				t.Error("the save did not replace the file")
			}
		})
	}
}

func TestSavedSettingsDropEntriesOverTheLimits(t *testing.T) {
	dir := t.TempDir()
	many := map[string]any{}
	for i := range apitypes.StartOptionsMax + 1 {
		many[fmt.Sprintf("key-%02d", i)] = 1
	}
	writeSavedJSON(t, dir, map[string]any{"version": savedSettingsVersion, "models": map[string]any{
		"":               savedJSONEntry(map[string]any{"context": 4096}),
		"demo-empty":     savedJSONEntry(map[string]any{}),
		"demo-many":      savedJSONEntry(many),
		"demo-long-text": savedJSONEntry(map[string]any{"chat-template": strings.Repeat("x", apitypes.StartOptionTextMaxBytes+1)}),
		"demo-null":      savedJSONEntry(map[string]any{"context": nil}),
		"demo-bad-key":   savedJSONEntry(map[string]any{"Not_Plain": 1}),
		"demo-kept":      savedJSONEntry(map[string]any{"context": 4096, "warp-drive": true}),
	}})
	s, logs := openSavedIn(t, dir)
	want := engine.Options{"context": engine.Int(4096), "warp-drive": engine.Bool(true)}
	if got := s.get("demo-kept"); !reflect.DeepEqual(got, want) {
		t.Errorf("the kept model = %v, want %v: a key that the engine may not take stays", got, want)
	}
	if len(s.models) != 1 {
		t.Errorf("holds %d models, want 1", len(s.models))
	}
	if !strings.Contains(logs.String(), "dropped=6") {
		t.Errorf("log = %q, want six dropped entries", logs.String())
	}
}

func TestAFailedSaveChangesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing-folder", savedSettingsFile)
	s := openSavedSettings(path, tickingNow(), slog.New(slog.DiscardHandler))
	if err := s.set("demo-alder-3b", engine.Options{"context": engine.Int(4096)}); err == nil {
		t.Fatal("set into a folder that does not exist succeeded")
	}
	if got := s.get("demo-alder-3b"); got != nil {
		t.Errorf("get after a failed save = %v, want nil", got)
	}
}

func TestTheSavedSettingsFileIsOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("package store tests the access list of a file on Windows")
	}
	dir := t.TempDir()
	s, _ := openSavedIn(t, dir)
	if err := s.set("demo-alder-3b", engine.Options{"context": engine.Int(4096)}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, savedSettingsFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, want 0600", info.Mode().Perm())
	}
}

// The flag of the proposal lives in the same file as the saved options. A
// file from before the flag has it off, an entry with only the flag is kept,
// and a clear removes it.
func TestTheIgnoreFlagInTheStore(t *testing.T) {
	const id = "demo-alder-3b"
	tests := []struct {
		name        string
		file        map[string]any // written before the store opens, or nil
		change      func(*savedSettings) error
		wantIgnored bool
		wantOptions engine.Options
	}{
		{"a file from before the flag has it off",
			map[string]any{"version": savedSettingsVersion, "models": map[string]any{
				id: savedJSONEntry(map[string]any{"context": 4096}),
			}},
			nil, false, engine.Options{"context": engine.Int(4096)}},
		{"an entry with only the flag survives a write and a load", nil,
			func(s *savedSettings) error { return s.setIgnored(id, true) }, true, nil},
		{"a clear removes the flag with the options",
			map[string]any{"version": savedSettingsVersion, "models": map[string]any{
				id: map[string]any{"options": map[string]any{"context": 4096}, "changed": "2031-03-04T05:06:07Z", "ignore_proposal": true},
			}},
			func(s *savedSettings) error { return s.set(id, nil) }, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.file != nil {
				writeSavedJSON(t, dir, tt.file)
			}
			s, _ := openSavedIn(t, dir)
			if tt.change != nil {
				if err := tt.change(s); err != nil {
					t.Fatalf("change: %v", err)
				}
			}
			again, _ := openSavedIn(t, dir)
			if got := again.proposalIgnored(id); got != tt.wantIgnored {
				t.Errorf("proposalIgnored after a new open = %v, want %v", got, tt.wantIgnored)
			}
			// A model with no options may read as nil or as an empty map.
			if got := again.get(id); len(got) != len(tt.wantOptions) || (len(got) > 0 && !reflect.DeepEqual(got, tt.wantOptions)) {
				t.Errorf("get after a new open = %v, want %v", got, tt.wantOptions)
			}
		})
	}
}
