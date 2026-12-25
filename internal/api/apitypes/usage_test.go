package apitypes

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestUsageWireForm(t *testing.T) {
	at := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	request, err := json.Marshal(UsageRequest{At: at, Model: "mirepoix-9b", Engine: "fake", API: UsageAPIOpenAIChat, Status: 200, TotalSeconds: 1.5})
	if err != nil {
		t.Fatal(err)
	}
	wantRequest := `{"at":"2031-03-04T05:06:07Z","model":"mirepoix-9b","engine":"fake","api":"openai_chat","status":200,"code":"",` +
		`"prompt_tokens":null,"cached_tokens":null,"output_tokens":null,"load_wait_seconds":null,` +
		`"first_token_seconds":null,"total_seconds":1.5,"decode_tokens_per_second":null,"key_name":"","key_id":""}`
	if string(request) != wantRequest {
		t.Errorf("request:\n got %s\nwant %s", request, wantRequest)
	}

	history, err := json.Marshal(UsageHistoryResponse{Enabled: true, RetentionDays: 400, Hours: []UsageHour{}, Keys: []UsageKeyTotals{}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"enabled":true,"retention_days":400,"hours":[],"keys":[]}`; string(history) != want {
		t.Errorf("history:\n got %s\nwant %s", history, want)
	}
}

func TestUsageKeyTotalsWireForm(t *testing.T) {
	id := "a1a1a1a1a1a1"
	empty := ""
	for _, tt := range []struct {
		name string
		id   *string
		want string
	}{
		{"a key", &id, `"key_id":"a1a1a1a1a1a1"`},
		{"no key", &empty, `"key_id":""`},
		{"not recorded", nil, `"key_id":null`},
	} {
		row, err := json.Marshal(UsageKeyTotals{KeyID: tt.id, Requests: 2})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(row), `{`+tt.want+`,"requests":2,`) {
			t.Errorf("%s: row = %s, want %s first", tt.name, row, tt.want)
		}
	}
}

func TestUsageHourWireForm(t *testing.T) {
	hour := time.Date(2031, 3, 4, 5, 0, 0, 0, time.UTC)
	row, err := json.Marshal(UsageHour{Hour: hour, Model: "mirepoix-9b", Requests: 4, Errors: 1,
		PromptTokens: 480, CachedTokens: 240, OutputTokens: 120, Seconds: 9.6,
		UncountedRequests: 1, DecodeRequests: 2, DecodeTokens: 98, DecodeSeconds: 2.45})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"hour":"2031-03-04T05:00:00Z","model":"mirepoix-9b","requests":4,"errors":1,"prompt_tokens":480,` +
		`"cached_tokens":240,"output_tokens":120,"seconds":9.6,"uncounted_requests":1,"decode_requests":2,` +
		`"decode_tokens":98,"decode_seconds":2.45}`
	if string(row) != want {
		t.Errorf("hour:\n got %s\nwant %s", row, want)
	}
}

func TestUsageParameterNames(t *testing.T) {
	if UsageFromParameter != "from" || UsageToParameter != "to" {
		t.Errorf("parameters are %q and %q, want \"from\" and \"to\"", UsageFromParameter, UsageToParameter)
	}
}
