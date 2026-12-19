package apitypes

import (
	"encoding/json"
	"testing"
	"time"
)

func TestUsageWireForm(t *testing.T) {
	at := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	request, err := json.Marshal(UsageRequest{At: at, Model: "mirepoix-9b", Engine: "fake", API: UsageAPIOpenAIChat, Status: 200, TotalSeconds: 1.5})
	if err != nil {
		t.Fatal(err)
	}
	wantRequest := `{"at":"2031-03-04T05:06:07Z","model":"mirepoix-9b","engine":"fake","api":"openai_chat","status":200,` +
		`"prompt_tokens":null,"cached_tokens":null,"output_tokens":null,"load_wait_seconds":null,` +
		`"first_token_seconds":null,"total_seconds":1.5,"decode_tokens_per_second":null,"key_name":""}`
	if string(request) != wantRequest {
		t.Errorf("request:\n got %s\nwant %s", request, wantRequest)
	}

	history, err := json.Marshal(UsageHistoryResponse{Enabled: true, RetentionDays: 400, Hours: []UsageHour{}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"enabled":true,"retention_days":400,"hours":[]}`; string(history) != want {
		t.Errorf("history:\n got %s\nwant %s", history, want)
	}
}

func TestUsageParameterNames(t *testing.T) {
	if UsageFromParameter != "from" || UsageToParameter != "to" {
		t.Errorf("parameters are %q and %q, want \"from\" and \"to\"", UsageFromParameter, UsageToParameter)
	}
}
