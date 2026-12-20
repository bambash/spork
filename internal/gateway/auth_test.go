package gateway_test

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/gateway"
)

// keyed returns a change of the gateway options that sets the key store.
func keyed(k *gateway.Keys) func(*gateway.Options) {
	return func(o *gateway.Options) { o.Keys = k }
}

// invalidValue is a key of the right shape that no store holds.
var invalidValue = gateway.KeyPrefix + strings.Repeat("A", 43)

func TestWithoutAKeyLoopbackNeedsNone(t *testing.T) {
	r, _ := oneEngine(t, keyed(gateway.NewKeys(gateway.KeysOptions{Dir: t.TempDir()})))
	if st, _ := r.send(http.MethodGet, "/v1/models", ""); st.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/models with no key on loopback: status %d, want 200", st.StatusCode)
	}
	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4)); st.StatusCode != http.StatusOK {
		t.Fatalf("chat with no key on loopback: status %d, want 200", st.StatusCode)
	}
}

func TestOnceAKeyExistsEveryRouteButHealthNeedsOne(t *testing.T) {
	k := gateway.NewKeys(gateway.KeysOptions{Dir: t.TempDir()})
	mustCreate(t, k, "inference", gateway.ScopeInference)
	mustCreate(t, k, "models", gateway.ScopeInferenceModels)
	r, _ := oneEngine(t, keyed(k))

	if st, _ := r.send(http.MethodGet, "/health", ""); st.StatusCode != http.StatusOK {
		t.Fatalf("/health without a key: status %d, want 200", st.StatusCode)
	}
	st, body := r.send(http.MethodGet, "/v1/models", "")
	if st.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/v1/models without a key: status %d, want 401", st.StatusCode)
	}
	if _, typ, code := openAIError(t, body); code != "invalid_api_key" || typ != "invalid_request_error" {
		t.Fatalf("OpenAI shape: type %q code %q", typ, code)
	}
	st, body = r.send(http.MethodPost, "/v1/messages", messagesBody(model, false, 4))
	if st.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/v1/messages without a key: status %d, want 401", st.StatusCode)
	}
	if _, typ := anthropicError(t, body); typ != "authentication_error" {
		t.Fatalf("Anthropic shape: type %q, want authentication_error", typ)
	}

	_, noKeyBody := r.send(http.MethodGet, "/v1/models", "")
	_, wrongKeyBody := r.send(http.MethodGet, "/v1/models", "", "Authorization", "Bearer "+invalidValue)
	if noKeyBody != wrongKeyBody {
		t.Fatalf("the answer for a missing key and a wrong key differ:\n%s\n%s", noKeyBody, wrongKeyBody)
	}
	_, anthropicNoKey := r.send(http.MethodPost, "/v1/messages", messagesBody(model, false, 4))
	_, anthropicWrong := r.send(http.MethodPost, "/v1/messages", messagesBody(model, false, 4),
		"x-api-key", invalidValue)
	if anthropicNoKey != anthropicWrong {
		t.Fatalf("the Anthropic answer for a missing key and a wrong key differ:\n%s\n%s", anthropicNoKey, anthropicWrong)
	}
}

func TestBothHeaderForms(t *testing.T) {
	k := gateway.NewKeys(gateway.KeysOptions{Dir: t.TempDir()})
	_, value := mustCreate(t, k, "models", gateway.ScopeInferenceModels)
	r, _ := oneEngine(t, keyed(k))

	cases := []struct {
		name    string
		headers []string
		status  int
	}{
		{"Bearer", []string{"Authorization", "Bearer " + value}, http.StatusOK},
		{"bearer in lower case", []string{"Authorization", "bearer " + value}, http.StatusOK},
		{"x-api-key", []string{"x-api-key", value}, http.StatusOK},
		{"Basic scheme", []string{"Authorization", "Basic " + value}, http.StatusUnauthorized},
		{"x-api-key with a suffix", []string{"x-api-key", value + "x"}, http.StatusUnauthorized},
		{"Bearer with a suffix", []string{"Authorization", "Bearer " + value + "x"}, http.StatusUnauthorized},
	}
	for _, tc := range cases {
		if st, _ := r.send(http.MethodGet, "/v1/models", "", tc.headers...); st.StatusCode != tc.status {
			t.Errorf("%s: status %d, want %d", tc.name, st.StatusCode, tc.status)
		}
	}
	for _, headers := range [][]string{
		{"Authorization", "Bearer " + value},
		{"x-api-key", value},
	} {
		if st, _ := r.send(http.MethodPost, "/v1/messages", messagesBody(model, false, 4), headers...); st.StatusCode != http.StatusOK {
			t.Errorf("/v1/messages with %s: status %d, want 200", headers[0], st.StatusCode)
		}
	}
}

func TestScopes(t *testing.T) {
	k := gateway.NewKeys(gateway.KeysOptions{Dir: t.TempDir()})
	_, inference := mustCreate(t, k, "inference", gateway.ScopeInference)
	_, models := mustCreate(t, k, "models", gateway.ScopeInferenceModels)
	r, _ := oneEngine(t, keyed(k))

	cases := []struct {
		name, value, method, path, body string
		status                          int
		code                            string
	}{
		{"inference key, chat", inference, http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4), http.StatusOK, ""},
		{"inference key, model list", inference, http.MethodGet, "/v1/models", "", http.StatusForbidden, "key_scope"},
		{"models key, chat", models, http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4), http.StatusOK, ""},
		{"models key, model list", models, http.MethodGet, "/v1/models", "", http.StatusOK, ""},
	}
	for _, tc := range cases {
		st, body := r.send(tc.method, tc.path, tc.body, "Authorization", "Bearer "+tc.value)
		if st.StatusCode != tc.status {
			t.Errorf("%s: status %d, want %d", tc.name, st.StatusCode, tc.status)
			continue
		}
		if tc.code != "" {
			if _, _, code := openAIError(t, body); code != tc.code {
				t.Errorf("%s: code %q, want %q", tc.name, code, tc.code)
			}
		}
	}
}

func TestAnInferenceKeyCannotLoadAModel(t *testing.T) {
	f := newFakeFleet(t, modelAlpha, modelBeta)
	f.freeAll()
	d, err := gateway.NewDemand(gateway.DemandOptions{
		Fleet: f, Enabled: true, Poll: time.Millisecond, KeepAlive: 20 * time.Millisecond,
		OnDemandEngines: []string{"fake"},
		Logger:          slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	k := gateway.NewKeys(gateway.KeysOptions{Dir: t.TempDir()})
	_, inference := mustCreate(t, k, "inference", gateway.ScopeInference)
	_, models := mustCreate(t, k, "models", gateway.ScopeInferenceModels)
	r := newRig(t, nil, func(o *gateway.Options) { o.Targets = d; o.Keys = k })

	st, body := r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4), "Authorization", "Bearer "+inference)
	if st.StatusCode != http.StatusForbidden {
		t.Fatalf("inference key, model not loaded: status %d, want 403", st.StatusCode)
	}
	if _, _, code := openAIError(t, body); code != "key_scope" {
		t.Fatalf("code %q, want key_scope", code)
	}
	if swaps, _ := f.counts(); swaps != 0 {
		t.Fatalf("the refused request loaded a model: %d swaps", swaps)
	}

	st, _ = r.send(http.MethodPost, "/v1/chat/completions", chatBody("beta-3b", false, 4), "Authorization", "Bearer "+models)
	if st.StatusCode != http.StatusOK {
		t.Fatalf("models key, model not loaded: status %d, want 200", st.StatusCode)
	}
	if swaps, _ := f.counts(); swaps != 1 {
		t.Fatalf("%d swaps after the models key's load, want 1", swaps)
	}
}

func TestRequireKeyRefusesEveryRequestWhileNoKeyExists(t *testing.T) {
	k := gateway.NewKeys(gateway.KeysOptions{Dir: t.TempDir()})
	r, _ := oneEngine(t, keyed(k), func(o *gateway.Options) { o.RequireKey = true })
	if st, _ := r.send(http.MethodGet, "/v1/models", ""); st.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/v1/models with RequireKey and no key: status %d, want 401", st.StatusCode)
	}
	if st, _ := r.send(http.MethodGet, "/health", ""); st.StatusCode != http.StatusOK {
		t.Fatalf("/health with RequireKey: status %d, want 200", st.StatusCode)
	}
	if _, err := gateway.New(gateway.Options{Targets: &staticTargets{}, RequireKey: true}); err == nil {
		t.Fatal("New with RequireKey and no Keys gave no error")
	}
}

func TestARevokedKeyIsRefusedAtOnce(t *testing.T) {
	dir := t.TempDir()
	first := gateway.NewKeys(gateway.KeysOptions{Dir: dir})
	second := gateway.NewKeys(gateway.KeysOptions{Dir: dir})
	r, _ := oneEngine(t, keyed(first))

	info, value := mustCreate(t, second, "runner", gateway.ScopeInference)
	mustCreate(t, second, "spare", gateway.ScopeInference)
	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4), "Authorization", "Bearer "+value); st.StatusCode != http.StatusOK {
		t.Fatalf("before the revoke: status %d, want 200", st.StatusCode)
	}
	if _, err := second.Revoke(info.ID, false); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.send(http.MethodPost, "/v1/chat/completions", chatBody(model, false, 4), "Authorization", "Bearer "+value); st.StatusCode != http.StatusUnauthorized {
		t.Fatalf("after the revoke: status %d, want 401", st.StatusCode)
	}
}

func TestTheInternalHandlerNeedsNoKey(t *testing.T) {
	k := gateway.NewKeys(gateway.KeysOptions{Dir: t.TempDir()})
	mustCreate(t, k, "runner", gateway.ScopeInference)
	r, _ := oneEngine(t, keyed(k), func(o *gateway.Options) { o.RequireKey = true })
	rec := httptest.NewRecorder()
	r.gw.Internal().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("internal handler without a key: status %d, want 200", rec.Code)
	}
}

func TestTheLogNamesTheKeyAndNeverItsValue(t *testing.T) {
	k := gateway.NewKeys(gateway.KeysOptions{Dir: t.TempDir()})
	info, value := mustCreate(t, k, "runner", gateway.ScopeInferenceModels)
	r, _ := oneEngine(t, keyed(k))
	if st, _ := r.send(http.MethodGet, "/v1/models", "", "Authorization", "Bearer "+value); st.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", st.StatusCode)
	}
	if st, _ := r.send(http.MethodGet, "/v1/models", "", "Authorization", "Bearer "+invalidValue); st.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong key: status %d, want 401", st.StatusCode)
	}
	log := r.logs.String()
	if !strings.Contains(log, "key="+info.ID) {
		t.Fatalf("the log does not name the key:\n%s", log)
	}
	for _, secret := range []string{value, value[len(gateway.KeyPrefix):], invalidValue[len(gateway.KeyPrefix):]} {
		if strings.Contains(log, secret) {
			t.Fatalf("the log holds a key value:\n%s", log)
		}
	}
}

func TestTheHeadIsLimited(t *testing.T) {
	r, _ := oneEngine(t)
	many := func(n int) []string {
		var headers []string
		for i := range n {
			headers = append(headers, fmt.Sprintf("X-Extra-%d", i), "1")
		}
		return headers
	}
	st, body := r.send(http.MethodGet, "/health", "", many(101)...)
	if st.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Fatalf("101 header lines: status %d, want 431", st.StatusCode)
	}
	if _, _, code := openAIError(t, body); code != "headers_too_many" {
		t.Fatalf("code %q, want headers_too_many", code)
	}
	if st, _ := r.send(http.MethodGet, "/health", "", many(90)...); st.StatusCode != http.StatusOK {
		t.Fatalf("90 header lines: status %d, want 200", st.StatusCode)
	}
	if st, _ := r.send(http.MethodGet, "/health", "", "X-Big", strings.Repeat("a", 80<<10)); st.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Fatalf("a head of 80 KiB: status %d, want 431", st.StatusCode)
	}
}
