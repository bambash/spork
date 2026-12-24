package usage_test

import (
	"io"
	"log/slog"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/usage"
)

// clock is a time source that the test moves by hand.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

var base = time.Date(2031, 3, 4, 22, 10, 0, 0, time.UTC)

// newRecorder builds a recorder in dir with the clock c. The log is quiet.
func newRecorder(t *testing.T, dir string, enabled bool, retention int, c *clock) *usage.Recorder {
	t.Helper()
	rec, err := usage.New(usage.Options{
		Dir:           dir,
		Enabled:       enabled,
		RetentionDays: retention,
		Now:           c.Now,
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("build the recorder: %v", err)
	}
	return rec
}

func TestAPIOfEachRoute(t *testing.T) {
	tests := []struct {
		route string
		want  apitypes.UsageAPI
	}{
		{"/v1/chat/completions", apitypes.UsageAPIOpenAIChat},
		{"/v1/completions", apitypes.UsageAPIOpenAICompletions},
		{"/v1/messages", apitypes.UsageAPIAnthropicMessages},
		{"/v1/embeddings", apitypes.UsageAPIOther},
		{"/v1/responses", apitypes.UsageAPIOther},
		{"/v1/messages/count_tokens", apitypes.UsageAPIOther},
	}
	for _, tc := range tests {
		if got := usage.APIOf(tc.route); got != tc.want {
			t.Errorf("APIOf(%q) = %q, want %q", tc.route, got, tc.want)
		}
	}
}

// TestDecodeAndSpeedAgree checks that the hour totals of the decode fields
// give the speed of Speed for one reply, and that a reply without a speed
// adds to no decode field.
func TestDecodeAndSpeedAgree(t *testing.T) {
	stream := usage.Record{Time: base, Model: "m", Route: "/v1/chat/completions", Status: 200,
		Stream: true, TokensKnown: true, OutputTokens: 11, FirstByte: time.Second, Total: 3 * time.Second}
	noSpeed := stream
	noSpeed.OutputTokens = 1

	rec := newRecorder(t, t.TempDir(), true, 400, &clock{now: base})
	rec.Add(stream)
	speed, ok := stream.Speed()
	if !ok {
		t.Fatal("Speed() of the stream is not known")
	}
	rec.Add(noSpeed)

	h, err := rec.History(base.Add(-time.Hour), base.Add(time.Hour))
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	row := h.Hours[0]
	if row.DecodeRequests != 1 {
		t.Fatalf("decode requests = %d, want 1: the reply without a speed adds none", row.DecodeRequests)
	}
	if got := float64(row.DecodeTokens) / row.DecodeSeconds; got != speed {
		t.Errorf("hour speed = %v, Speed() = %v", got, speed)
	}
}

func TestSpeedFollowsTheFieldNoteFormula(t *testing.T) {
	stream := usage.Record{Stream: true, TokensKnown: true, OutputTokens: 11, FirstByte: time.Second, Total: 3 * time.Second}
	tests := []struct {
		name   string
		change func(r *usage.Record)
		want   float64
		ok     bool
	}{
		{"a streamed reply", func(*usage.Record) {}, 5, true},
		{"not a stream", func(r *usage.Record) { r.Stream = false }, 0, false},
		{"tokens unknown", func(r *usage.Record) { r.TokensKnown = false }, 0, false},
		{"one output token", func(r *usage.Record) { r.OutputTokens = 1 }, 0, false},
		{"no time after the first byte", func(r *usage.Record) { r.Total = r.FirstByte }, 0, false},
		{"a stream with no content", func(r *usage.Record) { r.FirstByte = 0 }, 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := stream
			tc.change(&r)
			got, ok := r.Speed()
			if ok != tc.ok || got != tc.want {
				t.Errorf("Speed() = %v, %v; want %v, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestRequestLogKeepsTheLastNewestFirst(t *testing.T) {
	c := &clock{now: base}
	rec, err := usage.New(usage.Options{Requests: 3, Now: c.Now})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"m1", "m2", "m3", "m4", "m5"} {
		rec.Add(usage.Record{Time: base, Model: m, Route: "/v1/chat/completions", Status: 200})
	}
	got := rec.Requests()
	var models []string
	for _, r := range got.Requests {
		models = append(models, r.Model)
	}
	if want := []string{"m5", "m4", "m3"}; !slices.Equal(models, want) {
		t.Errorf("models = %v, want %v", models, want)
	}
	if got.Capacity != 3 {
		t.Errorf("Capacity = %d, want 3", got.Capacity)
	}
}

func TestRequestLogWireForm(t *testing.T) {
	c := &clock{now: base}
	rec, err := usage.New(usage.Options{Requests: 2, Now: c.Now})
	if err != nil {
		t.Fatal(err)
	}
	rec.Add(usage.Record{
		Time: base, Model: "m1", Route: "/v1/chat/completions", Status: 200, Stream: true,
		TokensKnown: true, PromptTokens: 40, CachedTokens: 10, OutputTokens: 21,
		FirstByte: 3 * time.Second, Total: 5 * time.Second, WaitedForLoad: true, LoadWait: 2 * time.Second,
		KeyName: "team-key", KeyID: "a1b2c3d4e5f6",
	})
	rec.Add(usage.Record{Time: base, Model: "m2", Route: "/v1/messages", Status: 500, Code: "engine_error"})
	got := rec.Requests().Requests
	stream, plain := got[1], got[0]
	if stream.KeyName != "team-key" || stream.KeyID != "a1b2c3d4e5f6" {
		t.Errorf("key name and ID = %q and %q, want team-key and a1b2c3d4e5f6", stream.KeyName, stream.KeyID)
	}
	if plain.KeyName != "" || plain.KeyID != "" {
		t.Errorf("a request without a key has the key name %q and ID %q, want both empty", plain.KeyName, plain.KeyID)
	}
	if plain.Code != "engine_error" || stream.Code != "" {
		t.Errorf("codes = %q and %q, want engine_error and empty", plain.Code, stream.Code)
	}
	if *stream.PromptTokens != 40 || *stream.OutputTokens != 21 || *stream.CachedTokens != 10 {
		t.Errorf("tokens = %v %v %v", *stream.PromptTokens, *stream.CachedTokens, *stream.OutputTokens)
	}
	if *stream.LoadWaitSeconds != 2 || *stream.FirstTokenSeconds != 3 {
		t.Errorf("load wait %v, first token %v", *stream.LoadWaitSeconds, *stream.FirstTokenSeconds)
	}
	if *stream.DecodeTokensPerSecond != 10 {
		t.Errorf("decode speed = %v, want 10", *stream.DecodeTokensPerSecond)
	}
	if stream.API != apitypes.UsageAPIOpenAIChat {
		t.Errorf("API = %q", stream.API)
	}
	if plain.PromptTokens != nil || plain.CachedTokens != nil || plain.OutputTokens != nil ||
		plain.LoadWaitSeconds != nil || plain.FirstTokenSeconds != nil || plain.DecodeTokensPerSecond != nil {
		t.Errorf("a reply without tokens has values: %+v", plain)
	}
}

// TestRecordHoldsNoTextOfARequest is a structural privacy check. A new
// string field fails it, and then the new field needs a privacy review.
func TestRecordHoldsNoTextOfARequest(t *testing.T) {
	var names []string
	typ := reflect.TypeOf(usage.Record{})
	for i := range typ.NumField() {
		if typ.Field(i).Type.Kind() == reflect.String {
			names = append(names, typ.Field(i).Name)
		}
	}
	want := []string{"Model", "Engine", "Route", "Code", "KeyName", "KeyID"}
	if !slices.Equal(names, want) {
		t.Errorf("string fields of usage.Record = %v, want %v", names, want)
	}
}

// TestAToolCallFirstKeepsItsFirstTokenButNoSpeed checks a stream whose first
// token is a tool call. Its first-token time is in the request log, but it has
// no speed there, and the hour does not count its tokens (D1544).
func TestAToolCallFirstKeepsItsFirstTokenButNoSpeed(t *testing.T) {
	plain := usage.Record{Time: base, Model: "m", Route: "/v1/chat/completions", Status: 200,
		Stream: true, TokensKnown: true, OutputTokens: 11, FirstByte: 3 * time.Second, Total: 5 * time.Second}
	tool := plain
	tool.ToolCallFirst = true

	rec := newRecorder(t, t.TempDir(), true, 400, &clock{now: base})
	rec.Add(tool)
	rec.Add(plain)

	got := rec.Requests().Requests
	var toolRow, plainRow *apitypes.UsageRequest
	for i := range got {
		if got[i].FirstTokenSeconds != nil && *got[i].FirstTokenSeconds == 3 && got[i].DecodeTokensPerSecond == nil {
			toolRow = &got[i]
		}
	}
	for i := range got {
		if got[i].DecodeTokensPerSecond != nil {
			plainRow = &got[i]
		}
	}
	if toolRow == nil {
		t.Fatalf("no request-log row with the first token and no speed: %+v", got)
	}
	if plainRow == nil || *plainRow.DecodeTokensPerSecond != 5 {
		t.Errorf("the plain reply has no speed of 5 tokens a second: %+v", got)
	}

	h, err := rec.History(base.Add(-time.Hour), base.Add(time.Hour))
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	row := h.Hours[0]
	if row.DecodeRequests != 1 || row.DecodeTokens != 10 || row.DecodeSeconds != 2 {
		t.Errorf("hour decode = %d requests, %d tokens, %v seconds; want only the plain reply: 1, 10, 2",
			row.DecodeRequests, row.DecodeTokens, row.DecodeSeconds)
	}
}
