package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	out := apitypes.UsageHistoryResponse{Enabled: h.Enabled, RetentionDays: h.RetentionDays, Hours: []apitypes.UsageHour{}}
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
func okRequest(at time.Time, model, key string, prompt, output int64, first, total float64) apitypes.UsageRequest {
	r := apitypes.UsageRequest{At: at, Model: model, Engine: "fake", API: apitypes.UsageAPIOpenAIChat, Status: 200,
		PromptTokens: i64(prompt), CachedTokens: i64(0), OutputTokens: i64(output), FirstTokenSeconds: f64(first),
		TotalSeconds: total, KeyName: key}
	if output > 1 && total > first {
		r.DecodeTokensPerSecond = f64(float64(output-1) / (total - first))
	}
	return r
}

// errRequest is a request that failed before it had a reply with counts.
func errRequest(at time.Time, model, key, code string) apitypes.UsageRequest {
	return apitypes.UsageRequest{At: at, Model: model, Engine: "fake", API: apitypes.UsageAPIOpenAIChat, Status: 503,
		Code: code, TotalSeconds: 0.5, KeyName: key}
}

// usageKeyLog is the request log of the key fixture, newest first. The times
// are dyadic, so that the speeds add up exactly in any order.
func usageKeyLog() []apitypes.UsageRequest {
	return []apitypes.UsageRequest{
		okRequest(utcAt(4, 13, 10, 0), "tern-9b", "old-job", 50, 10, 0.25, 0.75),
		okRequest(utcAt(4, 13, 5, 0), "tern-9b", "", 200, 40, 0.25, 1.25),
		errRequest(utcAt(4, 12, 20, 0), "sourdough-7b", "ci-runner", "model_load_failed"),
		okRequest(utcAt(4, 12, 10, 0), "sourdough-7b", "ci-runner", 1000, 300, 0.5, 6.5),
	}
}

// usageKeyHours is the usage history of usageKeyLog: each hour agrees with the log.
func usageKeyHours() []apitypes.UsageHour {
	return []apitypes.UsageHour{
		{Hour: utcAt(4, 12, 0, 0), Model: "sourdough-7b", Requests: 2, Errors: 1, PromptTokens: 1000,
			OutputTokens: 300, DecodeRequests: 1, DecodeTokens: 299, DecodeSeconds: 6.0},
		{Hour: utcAt(4, 13, 0, 0), Model: "tern-9b", Requests: 2, PromptTokens: 250, OutputTokens: 50,
			DecodeRequests: 2, DecodeTokens: 48, DecodeSeconds: 1.5},
	}
}

// usageKeys are the keys of the gateway in the key fixture. old-job is revoked.
func usageKeys() []apitypes.GatewayKey {
	return []apitypes.GatewayKey{{ID: "a1b2c3d4e5f6", Name: "ci-runner", Scope: apitypes.GatewayScopeInference,
		CreatedAt: utcAt(1, 9, 0, 0)}}
}

// usageKeyFake is the key fixture. With short, the history counts one more
// request of sourdough-7b at 10:00 than the log holds.
func usageKeyFake(short bool) *fakeUsage {
	hours := usageKeyHours()
	if short {
		hours = append([]apitypes.UsageHour{{Hour: utcAt(4, 10, 0, 0), Model: "sourdough-7b", Requests: 1,
			PromptTokens: 100, OutputTokens: 10}}, hours...)
	}
	return &fakeUsage{
		logs:      []apitypes.UsageRequestsResponse{{Requests: usageKeyLog(), Capacity: 500}},
		histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400, Hours: hours}},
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

// TestUsageByKeyTable checks the rows of the key fixture: a key, a revoked key
// and a request without a key. The totals equal those of --by model.
func TestUsageByKeyTable(t *testing.T) {
	got := runUsageCLI(t, usageTestDeps(usageKeyFake(false)), "--by", "key")
	got.wantCode(t, ExitOK)
	lines := strings.Split(strings.TrimSuffix(got.stdout, "\n"), "\n")
	if len(lines) != 6 {
		t.Fatalf("lines = %d, want 6 (header, three keys, total, span)\n%s", len(lines), got.stdout)
	}
	cellsInOrder(t, lines[1], "ci-runner (a1b2c3d4e5f6)", "2", "1", "1,000", "300", "50 tok/s")
	cellsInOrder(t, lines[2], "-", "1", "0", "200", "40", "39 tok/s")
	cellsInOrder(t, lines[3], "old-job", "1", "0", "50", "10", "18 tok/s")
	cellsInOrder(t, lines[4], "TOTAL", "4", "1", "1,250", "350", "46 tok/s")

	byKey := runUsageCLI(t, usageTestDeps(usageKeyFake(false)), "--by", "key", "--json")
	byModel := runUsageCLI(t, usageTestDeps(usageKeyFake(false)), "--by", "model", "--json")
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
}

// TestUsageByKeyRefusesAShortLog checks that a log without every request of the
// span prints no totals, ends with 1, and names the span that is complete.
func TestUsageByKeyRefusesAShortLog(t *testing.T) {
	for _, args := range [][]string{{"--by", "key"}, {"--by", "key", "--json"}} {
		got := runUsageCLI(t, usageTestDeps(usageKeyFake(true)), args...)
		wantUsageExit(t, got, ExitError)
		if got.stdout != "" {
			t.Errorf("stdout = %q, want none", got.stdout)
		}
		if !strings.Contains(got.stderr, "[usage_log_short]") {
			t.Errorf("stderr = %q, want usage_log_short", got.stderr)
		}
		if !strings.Contains(got.stderr, "--since 2h") {
			t.Errorf("stderr = %q, want the span --since 2h", got.stderr)
		}
		if want := "since " + localStamp(utcAt(4, 11, 0, 0)) + ". Run spork usage --by key --since 2h."; !strings.Contains(got.stderr, want) {
			t.Errorf("stderr = %q, want it to hold %q", got.stderr, want)
		}
	}
}

// TestUsageByKeySuggestionIsComplete checks that the span the message offers
// runs with no refusal.
func TestUsageByKeySuggestionIsComplete(t *testing.T) {
	runUsageCLI(t, usageTestDeps(usageKeyFake(true)), "--by", "key", "--since", "2h").wantCode(t, ExitOK)
}

// TestUsageByKeyShortInThisHour checks that no span is offered when the short
// hour is the current one, because no complete span starts after it.
func TestUsageByKeyShortInThisHour(t *testing.T) {
	f := &fakeUsage{
		logs: []apitypes.UsageRequestsResponse{{Requests: usageKeyLog()[:2], Capacity: 500}},
		histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400, Hours: []apitypes.UsageHour{
			{Hour: utcAt(4, 13, 0, 0), Model: "tern-9b", Requests: 3, PromptTokens: 300, OutputTokens: 60},
		}}},
	}
	got := runUsageCLI(t, usageTestDeps(f), "--by", "key")
	wantUsageExit(t, got, ExitError)
	if strings.Contains(got.stderr, "--since") {
		t.Errorf("stderr = %q, want no span offered", got.stderr)
	}
	if !strings.Contains(got.stderr, "spork usage requests for the last requests") {
		t.Errorf("stderr = %q, want the sentence without a span", got.stderr)
	}
}

// TestUsageByKeyReadsAgain checks that a request which ends between the two
// reads is found on the next read, and that the command then succeeds.
func TestUsageByKeyReadsAgain(t *testing.T) {
	full := usageKeyLog()
	f := &fakeUsage{
		logs: []apitypes.UsageRequestsResponse{
			{Requests: full[:3], Capacity: 500},
			{Requests: full, Capacity: 500},
		},
		histories: []apitypes.UsageHistoryResponse{
			{Enabled: true, RetentionDays: 400, Hours: usageKeyHours()},
			{Enabled: true, RetentionDays: 400, Hours: usageKeyHours()},
		},
		keys: usageKeys(),
	}
	runUsageCLI(t, usageTestDeps(f), "--by", "key").wantCode(t, ExitOK)
	if f.logReads != 2 || f.historyReads != 2 {
		t.Errorf("reads = %d log and %d history, want 2 and 2", f.logReads, f.historyReads)
	}
}

// TestUsageByKeyCountsTheHourOfARequest checks that a request earlier than
// now minus the span counts when its hour is in the span, and that a request
// in an earlier hour does not.
func TestUsageByKeyCountsTheHourOfARequest(t *testing.T) {
	f := &fakeUsage{
		logs: []apitypes.UsageRequestsResponse{{Requests: []apitypes.UsageRequest{
			okRequest(utcAt(3, 13, 10, 0), "sourdough-7b", "ci-runner", 100, 10, 0.25, 0.75),
			okRequest(utcAt(3, 12, 50, 0), "sourdough-7b", "ci-runner", 100, 10, 0.25, 0.75),
		}, Capacity: 500}},
		histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400, Hours: []apitypes.UsageHour{
			{Hour: utcAt(3, 13, 0, 0), Model: "sourdough-7b", Requests: 1, PromptTokens: 100, OutputTokens: 10},
		}}},
		keys: usageKeys(),
	}
	got := runUsageCLI(t, usageTestDeps(f), "--by", "key", "--json")
	got.wantCode(t, ExitOK)
	var doc struct {
		Keys []struct {
			Requests int64 `json:"requests"`
		} `json:"keys"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Keys) != 1 || doc.Keys[0].Requests != 1 {
		t.Errorf("keys = %+v, want one key with one request", doc.Keys)
	}
}

// TestUsageKeyID checks when a key ID is shown for a name (D1610-2).
func TestUsageKeyID(t *testing.T) {
	one := usageKeys()
	twoSameName := append(usageKeys(), apitypes.GatewayKey{ID: "0f0f0f0f0f0f", Name: "ci-runner", CreatedAt: utcAt(2, 9, 0, 0)})
	young := []apitypes.GatewayKey{{ID: "9a9a9a9a9a9a", Name: "fresh", CreatedAt: utcAt(4, 13, 0, 0)}}
	at := utcAt(4, 12, 0, 0)
	tests := []struct {
		name string
		keys []apitypes.GatewayKey
		key  string
		at   time.Time
		want string
	}{
		{"one key of the name", one, "ci-runner", at, "a1b2c3d4e5f6"},
		{"two keys with one name", twoSameName, "ci-runner", at, ""},
		{"no key of the name", one, "old-job", at, ""},
		{"no name", one, "", at, ""},
		{"a key younger than the request", young, "fresh", at, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := usageKeyID(tt.keys, tt.key, tt.at)
			if tt.want == "" {
				if got != nil {
					t.Errorf("ID = %q, want none", *got)
				}
				return
			}
			if got == nil || *got != tt.want {
				t.Errorf("ID = %v, want %q", got, tt.want)
			}
		})
	}
}

// TestUsageHistoryOff checks that both values of --by end with 1 and the code
// when the history is off, and print nothing.
func TestUsageHistoryOff(t *testing.T) {
	for _, args := range [][]string{{}, {"--by", "key"}} {
		f := &fakeUsage{
			logs:      []apitypes.UsageRequestsResponse{{Requests: usageKeyLog(), Capacity: 500}},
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
			okRequest(utcAt(4, 13, 20, 11), "sourdough-7b", "ci-runner", 1204, 310, 0.5, 6.2),
			errRequest(utcAt(4, 13, 18, 40), "sourdough-7b", "", "model_load_failed"),
			okRequest(utcAt(4, 13, 10, 0), "tern-9b", "old-job", 50, 10, 0.25, 0.75),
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
	cellsInOrder(t, lines[3], localDay(utcAt(4, 13, 10, 0)), "old-job", "tern-9b", "50", "10", "0.8 s", "200")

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
// that key_id is a string or null.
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
	if doc.Requests[1]["key_id"] != nil {
		t.Errorf("key_id of a request without a key = %v, want null", doc.Requests[1]["key_id"])
	}
	if doc.Requests[2]["key_id"] != nil {
		t.Errorf("key_id of a revoked key = %v, want null", doc.Requests[2]["key_id"])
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
				f := usageKeyFake(false)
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
			okRequest(utcAt(4, 12, 10, 0), model, key, 10, 5, 0.25, 1.25),
		}}},
		histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 400, Hours: []apitypes.UsageHour{
			{Hour: utcAt(4, 12, 0, 0), Model: model, Requests: 1, PromptTokens: 10, OutputTokens: 5},
		}}},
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
// this process, after one streamed chat with a key. No output holds the key
// value, the prompt or the reply.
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
	var created apitypes.GatewayKeyCreated
	if err := c.Do(ctx, http.MethodPost, "/api/v1/gateway/keys",
		apitypes.GatewayKeyCreateRequest{Name: "ci-runner", Scope: apitypes.GatewayScopeInferenceModels}, &created); err != nil {
		t.Fatalf("create the key: %v", err)
	}
	info, err := client.ReadRunInfo(d.layout)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := streamedChat(info.GatewayAddr, created.Value, prompt)
	if err != nil {
		t.Fatalf("the chat request failed: %v", err)
	}
	if len(reply) < 8 {
		t.Fatalf("the reply is %d bytes, too short for a real check", len(reply))
	}

	// The record comes after the reply. Wait until the log holds it.
	deadline := time.Now().Add(processWait)
	for {
		answer, err := c.UsageRequests(ctx)
		if err != nil {
			t.Fatalf("read the request log: %v", err)
		}
		if len(answer.Requests) >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the request log holds no request")
		}
		time.Sleep(20 * time.Millisecond)
	}

	keyID := created.Key.ID
	for _, args := range [][]string{
		{}, {"--json"},
		{"--by", "key"}, {"--by", "key", "--json"},
		{"requests"}, {"requests", "--json"},
	} {
		got := runUsageCLI(t, nil, args...)
		if got.code != ExitOK {
			t.Fatalf("args %v: exit code = %d, want 0\nstdout:\n%s\nstderr:\n%s", args, got.code, got.stdout, got.stderr)
		}
		for _, secret := range []string{created.Value, prompt, reply} {
			if strings.Contains(got.stdout+got.stderr, secret) {
				t.Errorf("args %v: the output holds a secret, a prompt or a reply", args)
			}
		}
		if !strings.Contains(got.stdout, "mirepoix-9b") && !strings.Contains(got.stdout, "ci-runner") {
			t.Errorf("args %v: the output names neither the model nor the key: %q", args, got.stdout)
		}
	}
	byKey := runUsageCLI(t, nil, "--by", "key")
	byKey.wantCode(t, ExitOK)
	if !strings.Contains(byKey.stdout, "ci-runner ("+keyID+")") {
		t.Errorf("by key shows %q, want the name and the ID of the key", byKey.stdout)
	}
	list := runUsageCLI(t, nil, "requests")
	list.wantCode(t, ExitOK)
	if !strings.Contains(list.stdout, "ci-runner ("+keyID+")") || !strings.Contains(list.stdout, "200") {
		t.Errorf("requests shows %q, want the key and the status 200", list.stdout)
	}
}

// TestUsageByKeyStopsAtTheKeptDays checks that a span which starts before the
// kept days counts only the kept days, for both values of --by. The request log
// still holds an older request, and it is in no total. The start is the first
// kept day, at midnight UTC.
func TestUsageByKeyStopsAtTheKeptDays(t *testing.T) {
	newFake := func() *fakeUsage {
		return &fakeUsage{
			logs: []apitypes.UsageRequestsResponse{{Capacity: 500, Requests: []apitypes.UsageRequest{
				okRequest(utcAt(3, 13, 10, 0), "sourdough-7b", "ci-runner", 100, 10, 0.25, 0.75),
				okRequest(utcAt(2, 12, 0, 0), "sourdough-7b", "ci-runner", 700, 70, 0.25, 0.75),
			}}},
			histories: []apitypes.UsageHistoryResponse{{Enabled: true, RetentionDays: 1, Hours: []apitypes.UsageHour{
				{Hour: utcAt(3, 13, 0, 0), Model: "sourdough-7b", Requests: 1, PromptTokens: 100, OutputTokens: 10,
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
