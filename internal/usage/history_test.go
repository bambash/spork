package usage_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/usage"
)

// hourLine turns a row of the history into one line of text, to compare.
func hourLine(h apitypes.UsageHour) string {
	return fmt.Sprintf("%s %s req=%d err=%d prompt=%d cached=%d output=%d seconds=%.3f",
		h.Hour.UTC().Format(time.RFC3339), h.Model, h.Requests, h.Errors,
		h.PromptTokens, h.CachedTokens, h.OutputTokens, h.Seconds)
}

// fileNames returns the names of the files in dir, sorted.
func fileNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("list %s: %v", dir, err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names
}

func TestHourlyTotalsEqualTheSumOfTheRequests(t *testing.T) {
	dir := t.TempDir()
	c := &clock{now: base}
	records := []usage.Record{
		{Time: base, Model: "m1", Route: "/v1/chat/completions", Status: 200, TokensKnown: true, PromptTokens: 10, CachedTokens: 4, OutputTokens: 5, Total: 2 * time.Second},
		{Time: base.Add(20 * time.Minute), Model: "m2", Route: "/v1/messages", Status: 200, TokensKnown: true, PromptTokens: 20, OutputTokens: 8, Total: 3 * time.Second},
		{Time: base.Add(30 * time.Minute), Model: "m1", Route: "/v1/chat/completions", Status: 500, Total: time.Second},
		{Time: base.Add(70 * time.Minute), Model: "m1", Route: "/v1/chat/completions", Status: 200, TokensKnown: true, PromptTokens: 7, CachedTokens: 7, OutputTokens: 1, Total: 4 * time.Second},
		{Time: base.Add(170 * time.Minute), Model: "m2", Route: "/v1/completions", Status: 429, TokensKnown: true, PromptTokens: 5, OutputTokens: 2, Total: 2 * time.Second},
	}

	// The totals that the records must add up to, by hour and model.
	type key struct {
		hour  time.Time
		model string
	}
	want := map[key]*apitypes.UsageHour{}
	for _, r := range records {
		k := key{r.Time.UTC().Truncate(time.Hour), r.Model}
		h := want[k]
		if h == nil {
			h = &apitypes.UsageHour{Hour: k.hour, Model: k.model}
			want[k] = h
		}
		h.Requests++
		if r.Status >= 400 {
			h.Errors++
		}
		if r.TokensKnown {
			h.PromptTokens += r.PromptTokens
			h.CachedTokens += r.CachedTokens
			h.OutputTokens += r.OutputTokens
		}
		h.Seconds += r.Total.Seconds()
	}
	var wantLines []string
	for _, h := range want {
		wantLines = append(wantLines, hourLine(*h))
	}
	slices.Sort(wantLines)

	from, to := base.Add(-time.Hour), base.Add(4*time.Hour)
	linesOf := func(rec *usage.Recorder) []string {
		t.Helper()
		h, err := rec.History(from, to)
		if err != nil {
			t.Fatalf("History: %v", err)
		}
		var out []string
		for _, row := range h.Hours {
			out = append(out, hourLine(row))
		}
		slices.Sort(out)
		return out
	}

	rec := newRecorder(t, dir, true, 400, c)
	for _, r := range records {
		rec.Add(r)
	}
	if got := linesOf(rec); !slices.Equal(got, wantLines) {
		t.Errorf("from memory:\n got %s\nwant %s", strings.Join(got, "\n"), strings.Join(wantLines, "\n"))
	}
	if err := rec.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got, want := fileNames(t, dir), []string{"usage-2031-03-04.jsonl", "usage-2031-03-05.jsonl"}; !slices.Equal(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}

	again := newRecorder(t, dir, true, 400, c)
	if got := linesOf(again); !slices.Equal(got, wantLines) {
		t.Errorf("from the files:\n got %s\nwant %s", strings.Join(got, "\n"), strings.Join(wantLines, "\n"))
	}
}

func TestHistoryIsWrittenAtMostOnceAMinuteAndAtClose(t *testing.T) {
	dir := t.TempDir()
	c := &clock{now: base}
	rec := newRecorder(t, dir, true, 400, c)
	rec.Add(usage.Record{Time: base, Model: "m1", Route: "/v1/chat/completions", Status: 200})
	if got := fileNames(t, dir); len(got) != 0 {
		t.Fatalf("files after the first add = %v, want none", got)
	}

	c.now = base.Add(61 * time.Second)
	rec.Add(usage.Record{Time: base, Model: "m1", Route: "/v1/chat/completions", Status: 200})
	if got := fileNames(t, dir); len(got) != 1 {
		t.Fatalf("files after a minute = %v, want one", got)
	}

	c.now = base.Add(62 * time.Second)
	rec.Add(usage.Record{Time: base, Model: "m1", Route: "/v1/chat/completions", Status: 200})
	if err := rec.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	again := newRecorder(t, dir, true, 400, c)
	h, err := again.History(base.Add(-time.Hour), base.Add(time.Hour))
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(h.Hours) != 1 || h.Hours[0].Requests != 3 {
		t.Errorf("hours after Close = %+v, want one row with 3 requests", h.Hours)
	}
}

func TestRetentionRemovesOldDays(t *testing.T) {
	t.Run("at the start", func(t *testing.T) {
		dir := t.TempDir()
		c := &clock{now: base}
		rec := newRecorder(t, dir, true, 3, c)
		rec.Add(usage.Record{Time: base, Model: "m1", Route: "/v1/chat/completions", Status: 200})
		if err := rec.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}

		c.now = base.AddDate(0, 0, 4)
		again := newRecorder(t, dir, true, 3, c)
		if got := fileNames(t, dir); len(got) != 0 {
			t.Errorf("files after the start = %v, want none", got)
		}
		h, err := again.History(base.Add(-time.Hour), base.Add(time.Hour))
		if err != nil {
			t.Fatalf("History: %v", err)
		}
		if len(h.Hours) != 0 {
			t.Errorf("hours of an old day = %+v, want none", h.Hours)
		}
	})

	t.Run("at each write", func(t *testing.T) {
		dir := t.TempDir()
		c := &clock{now: base}
		rec := newRecorder(t, dir, true, 3, c)
		rec.Add(usage.Record{Time: base, Model: "m1", Route: "/v1/chat/completions", Status: 200})

		c.now = base.AddDate(0, 0, 4)
		rec.Add(usage.Record{Time: c.now, Model: "m1", Route: "/v1/chat/completions", Status: 200})
		if err := rec.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
		want := []string{"usage-" + c.now.UTC().Format("2006-01-02") + ".jsonl"}
		if got := fileNames(t, dir); !slices.Equal(got, want) {
			t.Errorf("files = %v, want %v", got, want)
		}
	})
}

func TestHistoryOffWritesNothing(t *testing.T) {
	dir := t.TempDir()
	c := &clock{now: base}
	rec := newRecorder(t, dir, false, 400, c)
	for i := range 10 {
		c.now = base.Add(time.Duration(2*i) * time.Minute)
		rec.Add(usage.Record{Time: c.now, Model: "m1", Route: "/v1/chat/completions", Status: 200})
	}
	if err := rec.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := fileNames(t, dir); len(got) != 0 {
		t.Errorf("files = %v, want none", got)
	}
	h, err := rec.History(base.Add(-time.Hour), base.Add(time.Hour))
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if h.Enabled || len(h.Hours) != 0 {
		t.Errorf("History = enabled %v with %d hours, want off and none", h.Enabled, len(h.Hours))
	}
	if got := len(rec.Requests().Requests); got != 10 {
		t.Errorf("requests in the log = %d, want 10", got)
	}
}

func TestClearRemovesTheLogAndTheHistory(t *testing.T) {
	dir := t.TempDir()
	c := &clock{now: base}
	rec := newRecorder(t, dir, true, 400, c)
	rec.Add(usage.Record{Time: base, Model: "m1", Route: "/v1/chat/completions", Status: 200})
	if err := rec.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := rec.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if got, want := fileNames(t, dir), []string{"notes.txt"}; !slices.Equal(got, want) {
		t.Errorf("files after Clear = %v, want %v", got, want)
	}
	if got := rec.Requests().Requests; len(got) != 0 {
		t.Errorf("requests after Clear = %d, want none", len(got))
	}
	h, err := rec.History(base.Add(-time.Hour), base.Add(time.Hour))
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(h.Hours) != 0 {
		t.Errorf("hours after Clear = %+v, want none", h.Hours)
	}
}

// TestHistoryFilesHoldOnlyCounts is the privacy check of the files: each
// line has the eight counts and names, and nothing else.
func TestHistoryFilesHoldOnlyCounts(t *testing.T) {
	dir := t.TempDir()
	c := &clock{now: base}
	rec := newRecorder(t, dir, true, 400, c)
	rec.Add(usage.Record{
		Time: base, Model: "mirepoix-9b", Engine: "fake", Route: "/v1/chat/completions", Status: 200,
		TokensKnown: true, PromptTokens: 3, OutputTokens: 2, Total: time.Second, KeyName: "team-key",
	})
	if err := rec.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	want := []string{"errors", "hour", "model", "output_tokens", "prompt_tokens", "cached_tokens", "requests", "seconds"}
	slices.Sort(want)
	for _, name := range fileNames(t, dir) {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "team-key") {
			t.Errorf("%s holds the key name", name)
		}
		for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
			var row map[string]any
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				t.Fatalf("%s: line does not decode: %v", name, err)
			}
			var keys []string
			for k := range row {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			if !slices.Equal(keys, want) {
				t.Errorf("%s: keys = %v, want %v", name, keys, want)
			}
		}
	}
}

// TestHourBucketsSaturate checks that two large adds to one hour stop at the
// largest 64-bit number, and do not wrap to a negative total.
func TestHourBucketsSaturate(t *testing.T) {
	c := &clock{now: base}
	rec := newRecorder(t, t.TempDir(), true, 400, c)
	for range 2 {
		rec.Add(usage.Record{
			Time: base, Model: "m1", Route: "/v1/chat/completions", Status: 200,
			TokensKnown: true, PromptTokens: math.MaxInt64 - 5, CachedTokens: math.MaxInt64 - 5, OutputTokens: 10,
		})
	}
	h, err := rec.History(base.Add(-time.Hour), base.Add(time.Hour))
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(h.Hours) != 1 {
		t.Fatalf("hours = %+v, want one row", h.Hours)
	}
	row := h.Hours[0]
	if row.PromptTokens != math.MaxInt64 || row.CachedTokens != math.MaxInt64 {
		t.Errorf("prompt %d and cached %d, want both %d", row.PromptTokens, row.CachedTokens, int64(math.MaxInt64))
	}
	if row.OutputTokens != 20 || row.Requests != 2 {
		t.Errorf("output %d and requests %d, want 20 and 2", row.OutputTokens, row.Requests)
	}
}

func TestAddSatAtTheLimit(t *testing.T) {
	tests := []struct{ a, b, want int64 }{
		{1, 2, 3},
		{math.MaxInt64 - 1, 1, math.MaxInt64},
		{math.MaxInt64, 1, math.MaxInt64},
		{math.MaxInt64 - 5, 10, math.MaxInt64},
	}
	for _, tt := range tests {
		c := &clock{now: base}
		rec := newRecorder(t, t.TempDir(), true, 400, c)
		rec.Add(usage.Record{Time: base, Model: "m", Route: "/v1/chat/completions", Status: 200,
			TokensKnown: true, OutputTokens: tt.a})
		rec.Add(usage.Record{Time: base, Model: "m", Route: "/v1/chat/completions", Status: 200,
			TokensKnown: true, OutputTokens: tt.b})
		h, err := rec.History(base.Add(-time.Hour), base.Add(time.Hour))
		if err != nil {
			t.Fatalf("History: %v", err)
		}
		if got := h.Hours[0].OutputTokens; got != tt.want {
			t.Errorf("sum of %d and %d = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}
