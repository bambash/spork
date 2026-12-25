package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// fakeUsage is a daemon that answers the usage calls from lists. Each read
// takes the next answer, and the last answer repeats. The history answers only
// the hours of the span asked, as the route does. failure, when set, is the
// error of every call.
type fakeUsage struct {
	mu           sync.Mutex
	logs         []apitypes.UsageRequestsResponse
	histories    []apitypes.UsageHistoryResponse
	keys         []apitypes.GatewayKey
	failure      error
	logReads     int
	historyReads int
	keyReads     int
	spans        [][2]time.Time
}

// pick returns the i-th answer, or the last one when the list is shorter.
func pick[T any](list []T, i int) T {
	var zero T
	if len(list) == 0 {
		return zero
	}
	if i >= len(list) {
		i = len(list) - 1
	}
	return list[i]
}

func (f *fakeUsage) UsageHistory(_ context.Context, from, to time.Time) (apitypes.UsageHistoryResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.spans = append(f.spans, [2]time.Time{from, to})
	if f.failure != nil {
		return apitypes.UsageHistoryResponse{}, f.failure
	}
	h := pick(f.histories, f.historyReads)
	f.historyReads++
	out := apitypes.UsageHistoryResponse{Enabled: h.Enabled, RetentionDays: h.RetentionDays, Hours: []apitypes.UsageHour{}, Keys: h.Keys}
	for _, x := range h.Hours {
		if !x.Hour.Before(from) && x.Hour.Before(to) {
			out.Hours = append(out.Hours, x)
		}
	}
	return out, nil
}

func (f *fakeUsage) UsageRequests(context.Context) (apitypes.UsageRequestsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failure != nil {
		return apitypes.UsageRequestsResponse{}, f.failure
	}
	l := pick(f.logs, f.logReads)
	f.logReads++
	return l, nil
}

func (f *fakeUsage) GatewayKeys(context.Context) ([]apitypes.GatewayKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keyReads++
	if f.failure != nil {
		return nil, f.failure
	}
	return f.keys, nil
}

func (f *fakeUsage) Close() {}

// usageTestDeps returns the dependencies of the usage commands with the fake
// daemon and the clock of the tests, 2031-03-04 13:20 UTC.
func usageTestDeps(f *fakeUsage) *usageDeps {
	return &usageDeps{
		layout: func() (config.Layout, error) { return config.Layout{Home: "fake-home"}, nil },
		api:    func(config.Layout) (usageAPI, error) { return f, nil },
		now:    func() time.Time { return utcAt(4, 13, 20, 0) },
	}
}

// runUsageCLI runs spork usage, or one of its subcommands, with the args. A nil
// deps means the real ones; the args are never nil, so cobra never reads the
// arguments of the test binary.
func runUsageCLI(t *testing.T, deps *usageDeps, args ...string) result {
	t.Helper()
	if args == nil {
		args = []string{}
	}
	return runCmd(t, newUsageCmd(deps), args...)
}

// utcAt returns a time on 2031-03-day in UTC.
func utcAt(day, hour, min, sec int) time.Time {
	return time.Date(2031, 3, day, hour, min, sec, 0, time.UTC)
}

// localStamp is a time as the usage commands write it: local, to the minute.
func localStamp(t time.Time) string { return t.Local().Format(usageTimeLayout) }

// localDay is a time as the request list writes it: local, to the second.
func localDay(t time.Time) string { return t.Local().Format(time.DateTime) }

func i64(n int64) *int64 { return &n }

func f64(v float64) *float64 { return &v }

// okRequest is a request of the log that got a reply with its counts. The
// decode speed is set when the reply streamed and it has more than one token.
func okRequest(at time.Time, model, key, keyID string, prompt, output int64, first, total float64) apitypes.UsageRequest {
	r := apitypes.UsageRequest{At: at, Model: model, Engine: "fake", API: apitypes.UsageAPIOpenAIChat, Status: 200,
		PromptTokens: i64(prompt), CachedTokens: i64(0), OutputTokens: i64(output), FirstTokenSeconds: f64(first),
		TotalSeconds: total, KeyName: key, KeyID: keyID}
	if output > 1 && total > first {
		r.DecodeTokensPerSecond = f64(float64(output-1) / (total - first))
	}
	return r
}

// errRequest is a request that failed before it had a reply with counts.
func errRequest(at time.Time, model, key, keyID, code string) apitypes.UsageRequest {
	return apitypes.UsageRequest{At: at, Model: model, Engine: "fake", API: apitypes.UsageAPIOpenAIChat, Status: 503,
		Code: code, TotalSeconds: 0.5, KeyName: key, KeyID: keyID}
}

// idp is an ID of a key, for a field that can be null.
func idp(id string) *string { return &id }

// usageKeyHours is the usage history of the key fixture, by model.
func usageKeyHours() []apitypes.UsageHour {
	return []apitypes.UsageHour{
		{Hour: utcAt(4, 12, 0, 0), Model: "sourdough-7b", Requests: 2, Errors: 1, PromptTokens: 1000,
			OutputTokens: 300, DecodeRequests: 1, DecodeTokens: 299, DecodeSeconds: 6.0},
		{Hour: utcAt(4, 13, 0, 0), Model: "tern-9b", Requests: 2, PromptTokens: 250, OutputTokens: 50,
			DecodeRequests: 2, DecodeTokens: 48, DecodeSeconds: 1.5},
	}
}

// usageKeys are the keys of the gateway in the key fixture. old-job is revoked,
// so it has no entry.
func usageKeys() []apitypes.GatewayKey {
	return []apitypes.GatewayKey{{ID: "a1b2c3d4e5f6", Name: "ci-runner", Scope: apitypes.GatewayScopeInference,
		CreatedAt: utcAt(1, 9, 0, 0)}}
}

// usageKeyTotals are the totals by key of usageKeyHours: the ID of ci-runner,
// the requests without a key, and the ID of the revoked key. The rows add up to
// the hours.
func usageKeyTotals() []apitypes.UsageKeyTotals {
	return []apitypes.UsageKeyTotals{
		{KeyID: idp("a1b2c3d4e5f6"), Requests: 2, Errors: 1, PromptTokens: 1000, OutputTokens: 300,
			DecodeRequests: 1, DecodeTokens: 299, DecodeSeconds: 6.0},
		{KeyID: idp(""), Requests: 1, PromptTokens: 200, OutputTokens: 40, DecodeRequests: 1, DecodeTokens: 39, DecodeSeconds: 1.0},
		{KeyID: idp("0d0d0d0d0d0d"), Requests: 1, PromptTokens: 50, OutputTokens: 10, DecodeRequests: 1, DecodeTokens: 9, DecodeSeconds: 0.5},
	}
}

// usageKeyFake is the key fixture: the history by model and by key.
func usageKeyFake() *fakeUsage {
	return &fakeUsage{
		histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400, Hours: usageKeyHours(), Keys: usageKeyTotals()}},
		keys:      usageKeys(),
	}
}

// usageModelFake is the fixture of the table by model: sourdough-7b has 42
// requests and 61 tok/s, tern-9b has 3 requests and no speed.
func usageModelFake() *fakeUsage {
	return &fakeUsage{histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400, Hours: []apitypes.UsageHour{
		{Hour: utcAt(3, 13, 0, 0), Model: "sourdough-7b", Requests: 40, Errors: 1, PromptTokens: 120000,
			OutputTokens: 8000, DecodeRequests: 10, DecodeTokens: 6100, DecodeSeconds: 100},
		{Hour: utcAt(4, 12, 0, 0), Model: "sourdough-7b", Requests: 2, PromptTokens: 8400, OutputTokens: 1310},
		{Hour: utcAt(4, 12, 0, 0), Model: "tern-9b", Requests: 3, PromptTokens: 1200, OutputTokens: 240},
	}}}}
}

// wantUsageExit checks the exit code of a usage run.
func wantUsageExit(t *testing.T, got result, want int) {
	t.Helper()
	got.wantCode(t, want)
}

// cellsInOrder checks that the cells appear in the line, one after the other.
func cellsInOrder(t *testing.T, line string, cells ...string) {
	t.Helper()
	at := 0
	for _, c := range cells {
		i := strings.Index(line[at:], c)
		if i < 0 {
			t.Errorf("line %q lacks %q after column %d", line, c, at)
			return
		}
		at += i + len(c)
	}
}

// TestUsageByModelTable checks the whole table, its order, its total row and
// its span line.
func TestUsageByModelTable(t *testing.T) {
	got := runUsageCLI(t, usageTestDeps(usageModelFake()))
	got.wantCode(t, ExitOK)
	want := "MODEL         REQUESTS  ERRORS  PROMPT TOKENS  OUTPUT TOKENS  REPLY SPEED\n" +
		"sourdough-7b  42        1       128,400        9,310          61 tok/s\n" +
		"tern-9b       3         0       1,200          240            -\n" +
		"TOTAL         45        1       129,600        9,550          61 tok/s\n" +
		"Since " + localStamp(utcAt(3, 13, 0, 0)) + ", in whole hours.\n"
	if got.stdout != want {
		t.Errorf("stdout =\n%s\nwant\n%s", got.stdout, want)
	}
}

// TestUsageSpeedIsOneDivision checks that the speed divides the sums once.
// Two hours of 100 tokens in 1 s and in 9 s give 20 tok/s, not their mean.
func TestUsageSpeedIsOneDivision(t *testing.T) {
	f := &fakeUsage{histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400, Hours: []apitypes.UsageHour{
		{Hour: utcAt(4, 12, 0, 0), Model: "sourdough-7b", Requests: 1, DecodeRequests: 1, DecodeTokens: 100, DecodeSeconds: 1},
		{Hour: utcAt(4, 13, 0, 0), Model: "sourdough-7b", Requests: 1, DecodeRequests: 1, DecodeTokens: 100, DecodeSeconds: 9},
	}}}}
	got := runUsageCLI(t, usageTestDeps(f), "--json")
	got.wantCode(t, ExitOK)
	var doc struct {
		Total struct {
			Speed *float64 `json:"decode_tokens_per_second"`
		} `json:"total"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("decode: %v\n%s", err, got.stdout)
	}
	if doc.Total.Speed == nil || *doc.Total.Speed != 20 {
		t.Errorf("speed = %v, want 20", doc.Total.Speed)
	}
}

// TestUsageSpeedText checks the rule of the Usage page for the speed of a row.
func TestUsageSpeedText(t *testing.T) {
	tests := []struct {
		name string
		v    *float64
		want string
	}{
		{"unknown", nil, "-"},
		{"below a tenth", f64(0.01), "<0.1 tok/s"},
		{"nine", f64(9), "9 tok/s"},
		{"nine and a bit", f64(9.94), "9.9 tok/s"},
		{"just under ten rounds to ten", f64(9.96), "10 tok/s"},
		{"sixty-one", f64(61.2), "61 tok/s"},
		{"thousands", f64(1234), "1,234 tok/s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := usageSpeedText(tt.v); got != tt.want {
				t.Errorf("usageSpeedText = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestUsageAsksForWholeHours checks that the span starts at a whole hour and
// ends now.
func TestUsageAsksForWholeHours(t *testing.T) {
	f := usageModelFake()
	got := runUsageCLI(t, usageTestDeps(f))
	got.wantCode(t, ExitOK)
	if len(f.spans) != 1 {
		t.Fatalf("history calls = %d, want 1", len(f.spans))
	}
	if from, to := f.spans[0][0], f.spans[0][1]; !from.Equal(utcAt(3, 13, 0, 0)) || !to.Equal(utcAt(4, 13, 20, 0)) {
		t.Errorf("span = %s to %s, want 2031-03-03 13:00 to 2031-03-04 13:20 UTC", from, to)
	}
}

// TestUsageSince checks the spans that pass and the values that exit with 2
// before any request.
func TestUsageSince(t *testing.T) {
	for _, v := range []string{"30m", "24h", "7d"} {
		t.Run("passes "+v, func(t *testing.T) {
			runUsageCLI(t, usageTestDeps(usageModelFake()), "--since="+v).wantCode(t, ExitOK)
		})
	}
	for _, v := range []string{"", "0", "-1h", "0d", "1.5d", "36501d", "x"} {
		t.Run("refuses "+v, func(t *testing.T) {
			f := usageModelFake()
			wantUsageExit(t, runUsageCLI(t, usageTestDeps(f), "--since="+v), ExitUsage)
			if f.historyReads != 0 || f.logReads != 0 {
				t.Errorf("reads = %d history and %d log, want none", f.historyReads, f.logReads)
			}
		})
	}
}

// TestUsageByIsChecked checks that --by takes model or key, and sends no request for another value.
func TestUsageByIsChecked(t *testing.T) {
	f := usageModelFake()
	got := runUsageCLI(t, usageTestDeps(f), "--by", "host")
	wantUsageExit(t, got, ExitUsage)
	if !strings.Contains(got.stderr, `--by must be model or key, and it is "host"`) {
		t.Errorf("stderr = %q, want the message of --by", got.stderr)
	}
	if f.historyReads != 0 || f.logReads != 0 {
		t.Errorf("requests were sent for a wrong --by")
	}
}

// TestUsageByKeyTable checks the rows of the key fixture: a key, a request
// without a key and a revoked key. The totals equal those of --by model.
func TestUsageByKeyTable(t *testing.T) {
	got := runUsageCLI(t, usageTestDeps(usageKeyFake()), "--by", "key")
	got.wantCode(t, ExitOK)
	lines := strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n")
	if len(lines) != 6 {
		t.Fatalf("lines = %d, want 6 (header, three keys, total, span)\n%s", len(lines), got.stdout)
	}
	cellsInOrder(t, lines[0], "KEY", "REQUESTS", "ERRORS", "PROMPT TOKENS", "OUTPUT TOKENS", "REPLY SPEED")
	cellsInOrder(t, lines[1], "ci-runner (a1b2c3d4e5f6)", "2", "1", "1,000", "300", "50 tok/s")
	cellsInOrder(t, lines[2], "-", "1", "0", "200", "40", "39 tok/s")
	cellsInOrder(t, lines[3], "0d0d0d0d0d0d (revoked)", "1", "0", "50", "10", "18 tok/s")
	cellsInOrder(t, lines[4], "TOTAL", "4", "1", "1,250", "350", "46 tok/s")
	if want := "Since " + localStamp(utcAt(3, 13, 0, 0)) + ", in whole hours."; lines[5] != want {
		t.Errorf("span line = %q, want %q", lines[5], want)
	}

	byKey := runUsageCLI(t, usageTestDeps(usageKeyFake()), "--by", "key", "--json")
	byModel := runUsageCLI(t, usageTestDeps(usageKeyFake()), "--by", "model", "--json")
	byKey.wantCode(t, ExitOK)
	byModel.wantCode(t, ExitOK)
	var k, m map[string]any
	if err := json.Unmarshal([]byte(byKey.stdout), &k); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(byModel.stdout), &m); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(k["total"], m["total"]) {
		t.Errorf("total by key = %v, by model = %v; want equal", k["total"], m["total"])
	}

	// One reply of the span gave no token counts. Both views count it, and
	// --by key prints the line of it.
	uncounted := func() *fakeUsage {
		f := usageKeyFake()
		f.histories[0].Hours[1].UncountedRequests = 1
		f.histories[0].Keys[1].UncountedRequests = 1
		return f
	}
	for _, args := range [][]string{{"--by", "key", "--json"}, {"--by", "model", "--json"}} {
		got := runUsageCLI(t, usageTestDeps(uncounted()), args...)
		got.wantCode(t, ExitOK)
		var doc struct {
			Uncounted int64 `json:"uncounted_requests"`
		}
		if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
			t.Fatalf("decode: %v\n%s", err, got.stdout)
		}
		if doc.Uncounted != 1 {
			t.Errorf("args %v: uncounted_requests = %d, want 1", args, doc.Uncounted)
		}
	}
	text := runUsageCLI(t, usageTestDeps(uncounted()), "--by", "key")
	text.wantCode(t, ExitOK)
	if !strings.HasSuffix(text.stdout, "One reply gave no token counts.\n") {
		t.Errorf("stdout = %q, want the line of one reply without token counts at the end", text.stdout)
	}
}

// TestUsageByKeyJSON checks the rows of --by key in JSON: the key name and the
// key ID of each row, and the exact keys of a row.
func TestUsageByKeyJSON(t *testing.T) {
	got := runUsageCLI(t, usageTestDeps(usageKeyFake()), "--by", "key", "--json")
	got.wantCode(t, ExitOK)
	var doc map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("decode: %v\n%s", err, got.stdout)
	}
	assertKeys(t, doc, "by", "from", "to", "total", "uncounted_requests", "keys")
	if doc["by"] != "key" {
		t.Errorf("by = %v, want key", doc["by"])
	}
	rows, ok := doc["keys"].([]any)
	if !ok || len(rows) != 3 {
		t.Fatalf("keys = %#v, want three rows", doc["keys"])
	}
	want := []struct {
		name string
		id   any
	}{{"ci-runner", "a1b2c3d4e5f6"}, {"", ""}, {"", "0d0d0d0d0d0d"}}
	for i, w := range want {
		row := rows[i].(map[string]any)
		if i == 0 {
			assertKeys(t, row, "key_name", "key_id", "requests", "errors", "prompt_tokens", "cached_tokens", "output_tokens", "decode_tokens_per_second")
		}
		if row["key_name"] != w.name || row["key_id"] != w.id {
			t.Errorf("row %d = name %v and ID %v, want %q and %v", i, row["key_name"], row["key_id"], w.name, w.id)
		}
	}
}

// TestUsageByKeyTwoKeysWithOneName checks that two keys with one name have two
// rows, each with its own ID.
func TestUsageByKeyTwoKeysWithOneName(t *testing.T) {
	f := &fakeUsage{
		histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400, Hours: usageKeyHours(), Keys: []apitypes.UsageKeyTotals{
			{KeyID: idp("a1b2c3d4e5f6"), Requests: 1, PromptTokens: 100, OutputTokens: 10},
			{KeyID: idp("0f0f0f0f0f0f"), Requests: 1, PromptTokens: 900, OutputTokens: 290},
		}}},
		keys: []apitypes.GatewayKey{
			{ID: "a1b2c3d4e5f6", Name: "ci-runner", CreatedAt: utcAt(1, 9, 0, 0)},
			{ID: "0f0f0f0f0f0f", Name: "ci-runner", CreatedAt: utcAt(2, 9, 0, 0)},
		},
	}
	got := runUsageCLI(t, usageTestDeps(f), "--by", "key")
	got.wantCode(t, ExitOK)
	lines := strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("lines = %d, want 5 (header, two keys, total, span)\n%s", len(lines), got.stdout)
	}
	cellsInOrder(t, lines[1], "ci-runner (0f0f0f0f0f0f)", "1", "900", "290")
	cellsInOrder(t, lines[2], "ci-runner (a1b2c3d4e5f6)", "1", "100", "10")
}

// TestUsageByKeyNotRecorded checks that the rows of an earlier version read
// not recorded, and that no key list is read for them.
func TestUsageByKeyNotRecorded(t *testing.T) {
	f := &fakeUsage{histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400, Hours: usageKeyHours(), Keys: []apitypes.UsageKeyTotals{
		{KeyID: nil, Requests: 3, PromptTokens: 300, OutputTokens: 30},
		{KeyID: idp(""), Requests: 1, PromptTokens: 50, OutputTokens: 5},
	}}}}
	got := runUsageCLI(t, usageTestDeps(f), "--by", "key")
	got.wantCode(t, ExitOK)
	lines := strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("lines = %d, want 5\n%s", len(lines), got.stdout)
	}
	cellsInOrder(t, lines[1], "not recorded", "3", "0", "300", "30")
	cellsInOrder(t, lines[2], "-", "1", "0", "50", "5")
	if f.keyReads != 0 {
		t.Errorf("the key list was read %d times, want none", f.keyReads)
	}
}

// TestUsageByKeyFromAnEarlierDaemon checks that a daemon with hours and no keys
// is refused with usage_no_keys, in both forms, and that it prints nothing.
func TestUsageByKeyFromAnEarlierDaemon(t *testing.T) {
	for _, args := range [][]string{{"--by", "key"}, {"--by", "key", "--json"}} {
		f := &fakeUsage{histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400, Hours: usageKeyHours()}}}
		got := runUsageCLI(t, usageTestDeps(f), args...)
		wantUsageExit(t, got, ExitError)
		if got.stdout != "" || !strings.Contains(got.stderr, "[usage_no_keys]") {
			t.Errorf("args %v: stdout %q, stderr %q; want no stdout and usage_no_keys", args, got.stdout, got.stderr)
		}
	}
}

// TestUsageHistoryOff checks that both values of --by end with 1 and the code
// when the history is off, and print nothing.
func TestUsageHistoryOff(t *testing.T) {
	for _, args := range [][]string{{}, {"--by", "key"}} {
		f := &fakeUsage{
			histories: []apitypes.UsageHistoryResponse{{Enabled: false, RetentionDays: 400}},
			keys:      usageKeys(),
		}
		got := runUsageCLI(t, usageTestDeps(f), args...)
		wantUsageExit(t, got, ExitError)
		if !strings.Contains(got.stderr, "[usage_history_off]") || got.stdout != "" {
			t.Errorf("args %v: stdout %q, stderr %q; want no stdout and usage_history_off", args, got.stdout, got.stderr)
		}
	}
}

// TestUsageEmptySpan checks the one line of an empty span, and the empty lists
// of its JSON.
func TestUsageEmptySpan(t *testing.T) {
	empty := func() *fakeUsage {
		return &fakeUsage{
			logs:      []apitypes.UsageRequestsResponse{{Requests: nil, Capacity: 500}},
			histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400}},
		}
	}
	want := "No requests since " + localStamp(utcAt(3, 13, 0, 0)) + ".\n"
	for _, args := range [][]string{{}, {"--by", "key"}} {
		got := runUsageCLI(t, usageTestDeps(empty()), args...)
		got.wantCode(t, ExitOK)
		if got.stdout != want {
			t.Errorf("args %v: stdout = %q, want %q", args, got.stdout, want)
		}
	}
	for _, tt := range []struct {
		args []string
		list string
	}{{[]string{"--json"}, "models"}, {[]string{"--by", "key", "--json"}, "keys"}} {
		got := runUsageCLI(t, usageTestDeps(empty()), tt.args...)
		got.wantCode(t, ExitOK)
		var doc map[string]any
		if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
			t.Fatal(err)
		}
		if list, ok := doc[tt.list].([]any); !ok || len(list) != 0 {
			t.Errorf("args %v: %s = %#v, want an empty list", tt.args, tt.list, doc[tt.list])
		}
	}
}

// TestUsageUncountedLine checks the line of the replies without token counts.
func TestUsageUncountedLine(t *testing.T) {
	tests := []struct {
		uncounted int64
		want      string
	}{
		{0, ""},
		{1, "One reply gave no token counts.\n"},
		{3, "3 replies gave no token counts.\n"},
	}
	for _, tt := range tests {
		f := &fakeUsage{histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400, Hours: []apitypes.UsageHour{
			{Hour: utcAt(4, 12, 0, 0), Model: "sourdough-7b", Requests: 1, PromptTokens: 10, OutputTokens: 1, UncountedRequests: tt.uncounted},
		}}}}
		got := runUsageCLI(t, usageTestDeps(f))
		got.wantCode(t, ExitOK)
		if tt.want == "" {
			if strings.Contains(got.stdout, "gave no token counts") {
				t.Errorf("uncounted %d: stdout has the line:\n%s", tt.uncounted, got.stdout)
			}
			continue
		}
		if !strings.HasSuffix(got.stdout, tt.want) {
			t.Errorf("uncounted %d: stdout = %q, want it to end with %q", tt.uncounted, got.stdout, tt.want)
		}
	}
}

// TestUsageRetentionNote checks that the note about the kept days is on stderr
// only, and only when the span starts before the kept days.
func TestUsageRetentionNote(t *testing.T) {
	fake := func() *fakeUsage {
		return &fakeUsage{histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 3, Hours: []apitypes.UsageHour{
			{Hour: utcAt(4, 12, 0, 0), Model: "sourdough-7b", Requests: 1, PromptTokens: 10, OutputTokens: 1},
		}}}}
	}
	const note = "Spork keeps the usage history for 3 days. The totals hold no request from before that."
	long := runUsageCLI(t, usageTestDeps(fake()), "--since", "7d")
	long.wantCode(t, ExitOK)
	if !strings.Contains(long.stderr, note) {
		t.Errorf("stderr = %q, want the note", long.stderr)
	}
	if strings.Contains(long.stdout, "Spork keeps") {
		t.Errorf("stdout holds the note: %q", long.stdout)
	}
	short := runUsageCLI(t, usageTestDeps(fake()))
	short.wantCode(t, ExitOK)
	if strings.Contains(short.stderr, "Spork keeps") {
		t.Errorf("stderr = %q, want no note for a span inside the kept days", short.stderr)
	}
}

// TestUsageJSON checks the document: numbers are numbers, the times end in Z,
// the speed is null when it is not known, and the keys are exact.
func TestUsageJSON(t *testing.T) {
	f := &fakeUsage{histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400, Hours: []apitypes.UsageHour{
		{Hour: utcAt(4, 12, 0, 0), Model: "sourdough-7b", Requests: 2, PromptTokens: 100, OutputTokens: 20,
			DecodeRequests: 1, DecodeTokens: 19, DecodeSeconds: 0.5},
		{Hour: utcAt(4, 12, 0, 0), Model: "kiln-2b", Requests: 1, PromptTokens: 7, OutputTokens: 3},
	}}}}
	got := runUsageCLI(t, usageTestDeps(f), "--json")
	got.wantCode(t, ExitOK)
	var doc map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("decode: %v\n%s", err, got.stdout)
	}
	assertKeys(t, doc, "by", "from", "to", "total", "uncounted_requests", "models")
	if doc["by"] != "model" {
		t.Errorf("by = %v, want model", doc["by"])
	}
	for _, name := range []string{"from", "to"} {
		if s, ok := doc[name].(string); !ok || !strings.HasSuffix(s, "Z") {
			t.Errorf("%s = %v, want an RFC 3339 time in UTC", name, doc[name])
		}
	}
	models, ok := doc["models"].([]any)
	if !ok || len(models) != 2 {
		t.Fatalf("models = %#v, want two", doc["models"])
	}
	first := models[0].(map[string]any)
	assertKeys(t, first, "model", "requests", "errors", "prompt_tokens", "cached_tokens", "output_tokens", "decode_tokens_per_second")
	if first["model"] != "sourdough-7b" || first["requests"] != float64(2) || first["decode_tokens_per_second"] != float64(38) {
		t.Errorf("first model = %v, want sourdough-7b, 2 requests, 38 tok/s", first)
	}
	if second := models[1].(map[string]any); second["decode_tokens_per_second"] != nil {
		t.Errorf("kiln speed = %v, want null", second["decode_tokens_per_second"])
	}
}

// assertKeys checks that a JSON object has exactly the keys.
func assertKeys(t *testing.T, obj map[string]any, keys ...string) {
	t.Helper()
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	for k := range obj {
		if !want[k] {
			t.Errorf("unexpected key %q in %v", k, obj)
		}
	}
	for _, k := range keys {
		if _, ok := obj[k]; !ok {
			t.Errorf("missing key %q in %v", k, obj)
		}
	}
}

// requestsFake is the request log of the list tests: a key with a name, a
// failed request without a key, and a revoked key.
func requestsFake() *fakeUsage {
	return &fakeUsage{
		logs: []apitypes.UsageRequestsResponse{{Capacity: 500, Requests: []apitypes.UsageRequest{
			okRequest(utcAt(4, 13, 20, 11), "sourdough-7b", "ci-runner", "a1b2c3d4e5f6", 1204, 310, 0.5, 6.2),
			errRequest(utcAt(4, 13, 18, 40), "sourdough-7b", "", "", "model_load_failed"),
			okRequest(utcAt(4, 13, 10, 0), "tern-9b", "old-job", "0d0d0d0d0d0d", 50, 10, 0.25, 0.75),
		}}},
		keys: usageKeys(),
	}
}

// TestUsageRequests checks the table, the count, a missing count, a code after
// a status, and the empty log.
func TestUsageRequests(t *testing.T) {
	got := runUsageCLI(t, usageTestDeps(requestsFake()), "requests")
	got.wantCode(t, ExitOK)
	lines := strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("lines = %d, want 4 (header and three requests)\n%s", len(lines), got.stdout)
	}
	cellsInOrder(t, lines[0], "TIME", "KEY", "MODEL", "PROMPT TOKENS", "OUTPUT TOKENS", "DURATION", "RESULT")
	cellsInOrder(t, lines[1], localDay(utcAt(4, 13, 20, 11)), "ci-runner (a1b2c3d4e5f6)", "sourdough-7b", "1,204", "310", "6.2 s", "200")
	cellsInOrder(t, lines[2], localDay(utcAt(4, 13, 18, 40)), "-", "sourdough-7b", "-", "-", "0.5 s", "503 model_load_failed")
	cellsInOrder(t, lines[3], localDay(utcAt(4, 13, 10, 0)), "old-job (0d0d0d0d0d0d)", "tern-9b", "50", "10", "0.8 s", "200")

	two := runUsageCLI(t, usageTestDeps(requestsFake()), "requests", "-n", "2")
	two.wantCode(t, ExitOK)
	if n := strings.Count(strings.TrimSuffix(two.stdout, "\n"), "\n"); n != 2 {
		t.Errorf("-n 2 printed %d lines after the header, want 2", n)
	}

	empty := &fakeUsage{logs: []apitypes.UsageRequestsResponse{{Capacity: 500}}}
	none := runUsageCLI(t, usageTestDeps(empty), "requests")
	none.wantCode(t, ExitOK)
	if none.stdout != "The request log is empty.\n" {
		t.Errorf("stdout = %q, want the empty line", none.stdout)
	}
}

// TestUsageRequestsCount checks that -n below 1 is a wrong use, and that a
// count above the size of the log prints every entry.
func TestUsageRequestsCount(t *testing.T) {
	f := requestsFake()
	wantUsageExit(t, runUsageCLI(t, usageTestDeps(f), "requests", "-n", "0"), ExitUsage)
	if f.logReads != 0 {
		t.Errorf("the log was read for -n 0")
	}
	all := runUsageCLI(t, usageTestDeps(requestsFake()), "requests", "-n", "9999")
	all.wantCode(t, ExitOK)
	if n := strings.Count(strings.TrimSuffix(all.stdout, "\n"), "\n"); n != 3 {
		t.Errorf("-n 9999 printed %d lines after the header, want 3", n)
	}
}

// TestUsageRequestsJSON checks that a time with an offset prints in UTC, and
// that key_id is the ID of the key, or an empty string without a key.
func TestUsageRequestsJSON(t *testing.T) {
	at := time.Date(2031, 3, 4, 15, 20, 11, 0, time.FixedZone("UTC+2", 2*3600))
	f := requestsFake()
	f.logs[0].Requests[0].At = at
	got := runUsageCLI(t, usageTestDeps(f), "requests", "--json")
	got.wantCode(t, ExitOK)
	var doc struct {
		Requests []map[string]any `json:"requests"`
		Capacity float64          `json:"capacity"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("decode: %v\n%s", err, got.stdout)
	}
	if doc.Capacity != 500 || len(doc.Requests) != 3 {
		t.Fatalf("capacity %v and %d requests, want 500 and 3", doc.Capacity, len(doc.Requests))
	}
	if doc.Requests[0]["at"] != "2031-03-04T13:20:11Z" {
		t.Errorf("at = %v, want 2031-03-04T13:20:11Z", doc.Requests[0]["at"])
	}
	if doc.Requests[0]["key_id"] != "a1b2c3d4e5f6" {
		t.Errorf("key_id = %v, want the ID of ci-runner", doc.Requests[0]["key_id"])
	}
	if doc.Requests[1]["key_id"] != "" {
		t.Errorf("key_id of a request without a key = %v, want an empty string", doc.Requests[1]["key_id"])
	}
	if doc.Requests[2]["key_id"] != "0d0d0d0d0d0d" {
		t.Errorf("key_id of a revoked key = %v, want its ID", doc.Requests[2]["key_id"])
	}
	if f.keyReads != 0 {
		t.Errorf("the key list was read %d times, want none", f.keyReads)
	}
}

// TestUsageDaemonErrors checks the exit codes of a daemon that is not running,
// that does not answer, and that refuses with a code.
func TestUsageDaemonErrors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantExit int
		wantCode string
	}{
		{"not running", client.ErrNotRunning, exitNotRunning, codeNotRunning},
		{"does not answer", client.ErrNoAnswer, exitNoAnswer, codeNoAnswer},
		{"refused", &client.Error{Status: http.StatusServiceUnavailable, Code: "state_unreadable", Message: "the state cannot be read"}, ExitError, "state_unreadable"},
	}
	commands := [][]string{{}, {"--by", "key"}, {"requests"}}
	for _, tt := range tests {
		for _, args := range commands {
			t.Run(tt.name+" "+strings.Join(args, " "), func(t *testing.T) {
				f := usageKeyFake()
				f.failure = tt.err
				got := runUsageCLI(t, usageTestDeps(f), args...)
				wantUsageExit(t, got, tt.wantExit)
				if got.stdout != "" || !strings.Contains(got.stderr, "["+tt.wantCode+"]") {
					t.Errorf("stdout %q, stderr %q; want no stdout and the code %s", got.stdout, got.stderr, tt.wantCode)
				}
			})
		}
	}
}

// TestUsageNamesAreSafe checks that a control character in a model name or a
// key name prints as an escape.
func TestUsageNamesAreSafe(t *testing.T) {
	model := "sour\x1bdough-7b"
	key := "ci\x1brunner"
	f := &fakeUsage{
		logs: []apitypes.UsageRequestsResponse{{Capacity: 500, Requests: []apitypes.UsageRequest{
			okRequest(utcAt(4, 12, 10, 0), model, key, "a1b2c3d4e5f6", 10, 5, 0.25, 1.25),
		}}},
		histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400, Hours: []apitypes.UsageHour{
			{Hour: utcAt(4, 12, 0, 0), Model: model, Requests: 1, PromptTokens: 10, OutputTokens: 5},
		}, Keys: []apitypes.UsageKeyTotals{
			{KeyID: idp("a1b2c3d4e5f6"), Requests: 1, PromptTokens: 10, OutputTokens: 5},
		}}},
		keys: []apitypes.GatewayKey{{ID: "a1b2c3d4e5f6", Name: key, CreatedAt: utcAt(1, 9, 0, 0)}},
	}
	for _, args := range [][]string{{}, {"--by", "key"}, {"requests"}} {
		got := runUsageCLI(t, usageTestDeps(f), args...)
		got.wantCode(t, ExitOK)
		if strings.Contains(got.stdout, "\x1b") {
			t.Errorf("args %v: the output holds the control character: %q", args, got.stdout)
		}
		if !strings.Contains(got.stdout, `\u001b`) {
			t.Errorf("args %v: the output holds no escape: %q", args, got.stdout)
		}
	}
}

// TestUsageCompletion checks that --by offers model and key, and that --since
// and the arguments offer no file.
func TestUsageCompletion(t *testing.T) {
	got := completeCmd(t, newUsageCmd(usageTestDeps(usageModelFake())), "usage", "--by", "")
	got.wantCode(t, ExitOK)
	if lines := completedLines(got); strings.Join(lines, "\n") != "model\nkey" {
		t.Errorf("--by offers %q, want model and key", lines)
	}
	if !strings.HasSuffix(got.stdout, ":4\n") {
		t.Errorf("directive line = %q, want the no file completion directive :4", got.stdout)
	}
	since := completeCmd(t, newUsageCmd(usageTestDeps(usageModelFake())), "usage", "--since", "")
	since.wantCode(t, ExitOK)
	if !strings.HasSuffix(since.stdout, ":4\n") {
		t.Errorf("--since directive = %q, want :4", since.stdout)
	}
}

// streamedChat asks the gateway for a streamed reply with usage, and returns
// the text of the reply. The key is only in the header.
func streamedChat(addr, key, prompt string) (string, error) {
	body, err := json.Marshal(map[string]any{
		"model":          "mirepoix-9b",
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
		"messages":       []map[string]string{{"role": "user", "content": prompt}},
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://"+addr+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("send the chat request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the chat request got status %d", resp.StatusCode)
	}
	var text strings.Builder
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return "", fmt.Errorf("decode a chunk: %w", err)
		}
		for _, c := range chunk.Choices {
			text.WriteString(c.Delta.Content)
		}
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("read the reply: %w", err)
	}
	return text.String(), nil
}

// TestUsageAgainstDemoDaemon runs the usage commands against a demo daemon of
// this process, after one streamed chat with each of two keys of one name. No
// output holds a key value, the prompt or a reply. Then the second key is
// revoked, and its row shows its ID.
func TestUsageAgainstDemoDaemon(t *testing.T) {
	const prompt = "sentinel-prompt-83"
	d := startTestDaemon(t)
	setModelOptions(t, d, "demo-mirepoix-9b", map[string]any{"load-time": 0.1})
	c, err := client.New(d.layout)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	var created [2]apitypes.GatewayKeyCreated
	for i := range created {
		if err := c.Do(ctx, http.MethodPost, "/api/v1/gateway/keys",
			apitypes.GatewayKeyCreateRequest{Name: "ci-runner", Scope: apitypes.GatewayScopeInferenceModels}, &created[i]); err != nil {
			t.Fatalf("create key %d: %v", i, err)
		}
	}
	info, err := client.ReadRunInfo(d.layout)
	if err != nil {
		t.Fatal(err)
	}
	var replies [2]string
	for i := range created {
		reply, err := streamedChat(info.GatewayAddr, created[i].Value, prompt)
		if err != nil {
			t.Fatalf("the chat request %d failed: %v", i, err)
		}
		if len(reply) < 8 {
			t.Fatalf("the reply %d is %d bytes, too short for a real check", i, len(reply))
		}
		replies[i] = reply
	}

	// The record comes after the reply. Wait until the log holds both.
	deadline := time.Now().Add(processWait)
	for {
		answer, err := c.UsageRequests(ctx)
		if err != nil {
			t.Fatalf("read the request log: %v", err)
		}
		if len(answer.Requests) >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the request log holds fewer than two requests")
		}
		time.Sleep(20 * time.Millisecond)
	}

	secrets := []string{created[0].Value, created[1].Value, prompt, replies[0], replies[1]}
	for _, args := range [][]string{
		{}, {"--json"},
		{"--by", "key"}, {"--by", "key", "--json"},
		{"requests"}, {"requests", "--json"},
	} {
		got := runUsageCLI(t, nil, args...)
		if got.code != ExitOK {
			t.Fatalf("args %v: exit code = %d, want 0\nstdout:\n%s\nstderr:\n%s", args, got.code, got.stdout, got.stderr)
		}
		for _, secret := range secrets {
			if strings.Contains(got.stdout+got.stderr, secret) {
				t.Errorf("args %v: the output holds a secret, a prompt or a reply", args)
			}
		}
		if !strings.Contains(got.stdout, "mirepoix-9b") && !strings.Contains(got.stdout, "ci-runner") {
			t.Errorf("args %v: the output names neither the model nor the key: %q", args, got.stdout)
		}
	}

	ids := [2]string{created[0].Key.ID, created[1].Key.ID}
	byKey := runUsageCLI(t, nil, "--by", "key")
	byKey.wantCode(t, ExitOK)
	for _, id := range ids {
		if !strings.Contains(byKey.stdout, "ci-runner ("+id+")") {
			t.Errorf("by key shows %q, want the name and the ID %s", byKey.stdout, id)
		}
	}
	byKeyJSON := runUsageCLI(t, nil, "--by", "key", "--json")
	byModelJSON := runUsageCLI(t, nil, "--by", "model", "--json")
	byKeyJSON.wantCode(t, ExitOK)
	byModelJSON.wantCode(t, ExitOK)
	sameTotals(t, byKeyJSON.stdout, byModelJSON.stdout)

	if err := c.Do(ctx, http.MethodDelete, "/api/v1/gateway/keys/"+ids[1], nil, nil); err != nil {
		t.Fatalf("revoke the second key: %v", err)
	}
	revoked := runUsageCLI(t, nil, "--by", "key")
	revoked.wantCode(t, ExitOK)
	if !strings.Contains(revoked.stdout, ids[1]+" (revoked)") {
		t.Errorf("by key after the revoke shows %q, want %s (revoked)", revoked.stdout, ids[1])
	}
	list := runUsageCLI(t, nil, "requests")
	list.wantCode(t, ExitOK)
	if !strings.Contains(list.stdout, "ci-runner ("+ids[0]+")") || !strings.Contains(list.stdout, "200") {
		t.Errorf("requests shows %q, want the key and the status 200", list.stdout)
	}
}

// sameTotals checks that the totals of two --json documents agree: the counts
// exactly, and the speed within a small tolerance, since the order of a sum of
// floats can differ.
func sameTotals(t *testing.T, a, b string) {
	t.Helper()
	type doc struct {
		Total             usageSums `json:"total"`
		UncountedRequests int64     `json:"uncounted_requests"`
	}
	var x, y doc
	if err := json.Unmarshal([]byte(a), &x); err != nil {
		t.Fatalf("decode: %v\n%s", err, a)
	}
	if err := json.Unmarshal([]byte(b), &y); err != nil {
		t.Fatalf("decode: %v\n%s", err, b)
	}
	if x.Total.Requests != y.Total.Requests || x.Total.Errors != y.Total.Errors ||
		x.Total.PromptTokens != y.Total.PromptTokens || x.Total.CachedTokens != y.Total.CachedTokens ||
		x.Total.OutputTokens != y.Total.OutputTokens || x.UncountedRequests != y.UncountedRequests {
		t.Errorf("totals by key %+v, by model %+v; want equal counts", x, y)
	}
	if (x.Total.DecodeTokensPerSecond == nil) != (y.Total.DecodeTokensPerSecond == nil) ||
		(x.Total.DecodeTokensPerSecond != nil && math.Abs(*x.Total.DecodeTokensPerSecond-*y.Total.DecodeTokensPerSecond) > 1e-6) {
		t.Errorf("speed by key %v, by model %v; want equal", x.Total.DecodeTokensPerSecond, y.Total.DecodeTokensPerSecond)
	}
}

// TestUsageByKeyStopsAtTheKeptDays checks that a span which starts before the
// kept days counts only the kept days, for both values of --by. The daemon
// gives the rows of the kept hours only. The start is the first kept day, at
// midnight UTC.
func TestUsageByKeyStopsAtTheKeptDays(t *testing.T) {
	newFake := func() *fakeUsage {
		return &fakeUsage{
			histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 1, Hours: []apitypes.UsageHour{
				{Hour: utcAt(3, 13, 0, 0), Model: "sourdough-7b", Requests: 1, PromptTokens: 100, OutputTokens: 10,
					DecodeRequests: 1, DecodeTokens: 9, DecodeSeconds: 0.5},
			}, Keys: []apitypes.UsageKeyTotals{
				{KeyID: idp("a1b2c3d4e5f6"), Requests: 1, PromptTokens: 100, OutputTokens: 10,
					DecodeRequests: 1, DecodeTokens: 9, DecodeSeconds: 0.5},
			}}},
			keys: usageKeys(),
		}
	}
	const note = "Spork keeps the usage history for 1 days. The totals hold no request from before that."
	kept := utcAt(3, 0, 0, 0).Format(time.RFC3339)

	byKey := runUsageCLI(t, usageTestDeps(newFake()), "--by", "key", "--since", "7d", "--json")
	byKey.wantCode(t, ExitOK)
	byModel := runUsageCLI(t, usageTestDeps(newFake()), "--by", "model", "--since", "7d", "--json")
	byModel.wantCode(t, ExitOK)
	var k, m map[string]any
	if err := json.Unmarshal([]byte(byKey.stdout), &k); err != nil {
		t.Fatalf("decode: %v\n%s", err, byKey.stdout)
	}
	if err := json.Unmarshal([]byte(byModel.stdout), &m); err != nil {
		t.Fatalf("decode: %v\n%s", err, byModel.stdout)
	}
	if k["from"] != kept || m["from"] != kept {
		t.Errorf("from = %v by key and %v by model, want %s", k["from"], m["from"], kept)
	}
	total := k["total"].(map[string]any)
	if total["requests"] != float64(1) || total["prompt_tokens"] != float64(100) || total["output_tokens"] != float64(10) {
		t.Errorf("total by key = %v, want the one kept request", total)
	}
	if !reflect.DeepEqual(k["total"], m["total"]) {
		t.Errorf("total by key = %v, by model = %v; want equal", k["total"], m["total"])
	}
	if !strings.Contains(byKey.stderr, note) {
		t.Errorf("stderr = %q, want the note", byKey.stderr)
	}

	text := runUsageCLI(t, usageTestDeps(newFake()), "--by", "key", "--since", "7d")
	text.wantCode(t, ExitOK)
	if !strings.Contains(text.stdout, "Since "+localStamp(utcAt(3, 0, 0, 0))+", in whole hours.") {
		t.Errorf("stdout = %q, want the span line from the first kept day", text.stdout)
	}
	lines := strings.Split(strings.TrimSuffix(text.stdout, "\n"), "\n")
	cellsInOrder(t, lines[len(lines)-2], "TOTAL", "1", "0", "100", "10")
}
