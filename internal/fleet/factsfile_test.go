package fleet

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// openFactsIn opens the facts in the folder, with a log that the test can
// read.
func openFactsIn(t *testing.T, dir string) (*savedFacts, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	s := openSavedFacts(filepath.Join(dir, factsFile), tickingNow(), slog.New(slog.NewTextHandler(&logs, nil)))
	return s, &logs
}

// writeFactsJSON writes the value as the file of the facts in the folder.
func writeFactsJSON(t *testing.T, dir string, v any) {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, factsFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSavedFactsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, _ := openFactsIn(t, dir)
	want := OwnerFacts{MaxOutputTokens: factInt(2048), Vision: factBool(false), Reasoning: factBool(true), ReasoningLevels: []string{"low", "high"}}
	if err := s.set("model-a", want); err != nil {
		t.Fatalf("set: %v", err)
	}
	reopened, _ := openFactsIn(t, dir)
	got := reopened.get("model-a")
	if *got.MaxOutputTokens != 2048 || *got.Vision || !*got.Reasoning || !slices.Equal(got.ReasoningLevels, want.ReasoningLevels) {
		t.Errorf("read back %+v, want %+v", got, want)
	}
	// A copy: a change of the result changes nothing kept.
	got.ReasoningLevels[0] = "max"
	if reopened.get("model-a").ReasoningLevels[0] != "low" {
		t.Error("get shares memory with the store")
	}
	// Nothing set removes the entry.
	if err := reopened.set("model-a", OwnerFacts{}); err != nil {
		t.Fatalf("set: %v", err)
	}
	if again, _ := openFactsIn(t, dir); len(again.models) != 0 {
		t.Errorf("models = %v, want none", again.models)
	}
}

func TestSavedFactsKeepTheNewestModels(t *testing.T) {
	dir := t.TempDir()
	models := map[string]any{}
	start := time.Date(2031, time.March, 4, 5, 0, 0, 0, time.UTC)
	for i := range factsMax + 2 {
		models[fmt.Sprintf("model-%03d", i)] = map[string]any{
			"facts":   map[string]any{"vision": true},
			"changed": start.Add(time.Duration(i) * time.Minute).Format(time.RFC3339),
		}
	}
	writeFactsJSON(t, dir, map[string]any{"version": factsVersion, "models": models})
	s, logs := openFactsIn(t, dir)
	if len(s.models) != factsMax {
		t.Fatalf("kept %d models, want %d", len(s.models), factsMax)
	}
	for _, gone := range []string{"model-000", "model-001"} {
		if !s.get(gone).isEmpty() {
			t.Errorf("%s is kept, want it dropped as the oldest", gone)
		}
	}
	if !strings.Contains(logs.String(), "dropped=2") {
		t.Errorf("log = %q, want the number of dropped entries", logs.String())
	}
	// A save of a new model drops the oldest one that is left.
	if err := s.set("model-new", OwnerFacts{Vision: factBool(true)}); err != nil {
		t.Fatalf("set: %v", err)
	}
	reopened, _ := openFactsIn(t, dir)
	if len(reopened.models) != factsMax || !reopened.get("model-002").isEmpty() || reopened.get("model-new").isEmpty() {
		t.Errorf("after the save: %d models, model-002 kept %v, model-new kept %v",
			len(reopened.models), !reopened.get("model-002").isEmpty(), !reopened.get("model-new").isEmpty())
	}
}

func TestADamagedFactsFileLoadsAsEmpty(t *testing.T) {
	for name, content := range map[string]string{
		"not JSON":        "{",
		"another version": `{"version":9,"models":{"model-a":{"facts":{"vision":true}}}}`,
		"too large":       `{"version":1,"models":{}}` + strings.Repeat(" ", factsMaxBytes),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, factsFile), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			s, logs := openFactsIn(t, dir)
			if len(s.models) != 0 {
				t.Errorf("models = %v, want none", s.models)
			}
			if !strings.Contains(logs.String(), "the facts of the models cannot be read") {
				t.Errorf("log = %q, want the warning", logs.String())
			}
			if err := s.set("model-a", OwnerFacts{Vision: factBool(true)}); err != nil {
				t.Fatalf("the next save: %v", err)
			}
			if reopened, _ := openFactsIn(t, dir); reopened.get("model-a").isEmpty() {
				t.Error("the next save did not replace the file")
			}
		})
	}
}

func TestFactsThatBreakARuleAreDroppedAtTheRead(t *testing.T) {
	dir := t.TempDir()
	entry := func(facts map[string]any) map[string]any {
		return map[string]any{"facts": facts, "changed": "2031-03-04T05:06:07Z"}
	}
	writeFactsJSON(t, dir, map[string]any{"version": factsVersion, "models": map[string]any{
		"":            entry(map[string]any{"vision": true}),
		"model-empty": entry(map[string]any{}),
		"model-zero":  entry(map[string]any{"max_output_tokens": 0}),
		"model-loud":  entry(map[string]any{"reasoning_levels": []string{"loud"}}),
		"model-kept":  entry(map[string]any{"reasoning": true, "reasoning_levels": []string{"high", "low"}}),
	}})
	s, logs := openFactsIn(t, dir)
	if len(s.models) != 1 {
		t.Errorf("kept %v, want model-kept alone", s.models)
	}
	if got := s.get("model-kept").ReasoningLevels; !slices.Equal(got, []string{"low", "high"}) {
		t.Errorf("levels = %v, want them in order", got)
	}
	if !strings.Contains(logs.String(), "dropped=4") {
		t.Errorf("log = %q, want dropped=4", logs.String())
	}
}

func TestSavedFactsAreWrittenWholeForTheOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	s, _ := openFactsIn(t, dir)
	if err := s.set("model-a", OwnerFacts{Vision: factBool(true)}); err != nil {
		t.Fatalf("set: %v", err)
	}
	names, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[0].Name() != factsFile {
		t.Errorf("the folder holds %v, want the file alone: no temporary file stays", names)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, factsFile))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("mode = %v, want 0600", perm)
		}
	}
}

func TestConcurrentFactSavesKeepEveryModel(t *testing.T) {
	dir := t.TempDir()
	s, _ := openFactsIn(t, dir)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			if err := s.set(fmt.Sprintf("model-%02d", i), OwnerFacts{MaxOutputTokens: factInt(100 + i)}); err != nil {
				t.Errorf("set %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	reopened, _ := openFactsIn(t, dir)
	for i := range 16 {
		got := reopened.get(fmt.Sprintf("model-%02d", i)).MaxOutputTokens
		if got == nil || *got != 100+i {
			t.Errorf("model-%02d: reply %v, want %d", i, got, 100+i)
		}
	}
}
