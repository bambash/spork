package bench

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine/fake"
)

func TestResultsAreListedNewestFirstAndTheOldestRemoved(t *testing.T) {
	clock := fake.NewManualClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	h := engineHandler(t, fake.Config{Speed: 25, PromptSpeed: 500, Clock: clock})
	s := newService(t, h, &fakeInstances{ready: true, target: exampleTarget()}, clock,
		func(o *Options) { o.Keep = 2; o.Runs = 1 })

	var ids []string
	for range 3 {
		// The clock moves on between the runs, so the IDs differ in their time.
		clock.Advance(time.Minute)
		run, err := s.Start(context.Background())
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		waitEnded(t, s, run.ID)
		ids = append(ids, run.ID)
	}

	list, err := s.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if list.Keep != 2 {
		t.Errorf("keep = %d, want 2", list.Keep)
	}
	if len(list.Results) != 2 {
		t.Fatalf("results = %d, want 2", len(list.Results))
	}
	if list.Results[0].ID != ids[2] || list.Results[1].ID != ids[1] {
		t.Errorf("results = %s, %s; want %s, %s (newest first)", list.Results[0].ID, list.Results[1].ID, ids[2], ids[1])
	}
	_, err = s.Get(context.Background(), ids[0])
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != apitypes.CodeBenchNotFound {
		t.Errorf("Get of the oldest run = %v, want code %s", err, apitypes.CodeBenchNotFound)
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatalf("read the folder: %v", err)
	}
	jsons := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			jsons++
		}
	}
	if jsons != 2 {
		t.Errorf("the folder holds %d result files, want 2", jsons)
	}
}

func TestGetRefusesANameThatIsNoRunID(t *testing.T) {
	clock := fake.NewManualClock(time.Unix(0, 0))
	s := newService(t, engineHandler(t, fake.Config{Clock: clock}), &fakeInstances{ready: true, target: exampleTarget()}, clock)
	for _, id := range []string{"../x", "b-1", "b-20260101-000000-ZZZZZZZZ", ""} {
		_, err := s.Get(context.Background(), id)
		var coded *Error
		if !errors.As(err, &coded) || coded.Code != apitypes.CodeBenchNotFound {
			t.Errorf("Get(%q) = %v, want code %s", id, err, apitypes.CodeBenchNotFound)
		}
	}
}

func TestListSkipsAFileThatCannotBeRead(t *testing.T) {
	clock := fake.NewManualClock(time.Unix(0, 0))
	s := newService(t, engineHandler(t, fake.Config{Clock: clock}), &fakeInstances{ready: true, target: exampleTarget()}, clock)
	if err := os.WriteFile(filepath.Join(s.dir, "b-20260101-000000-0a0b0c0d.json"), []byte("not json"), 0o600); err != nil {
		t.Fatalf("write the broken file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "notes.txt"), []byte("notes"), 0o600); err != nil {
		t.Fatalf("write the notes: %v", err)
	}
	list, err := s.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list.Results) != 0 {
		t.Errorf("results = %d, want none", len(list.Results))
	}
}
