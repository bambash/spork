package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/chats"
	"github.com/bambash/spork/internal/config"
)

// The real store is the service that the routes are written for.
var _ Chats = (*chats.Store)(nil)

// newChatsHarness builds a server whose conversations are a real store in the
// home folder of the harness. The store reads the setting from the config
// file, as the daemon does, and sends its events to the hub of the harness.
func newChatsHarness(t *testing.T) (*harness, *chats.Store) {
	t.Helper()
	var store *chats.Store
	h := newHarness(t, func(o *Options) {
		layout := o.Layout
		store = chats.Open(chats.Options{
			Dir:    layout.ChatsDir(),
			Events: o.Events,
			Keep: func() (bool, error) {
				cfg, err := config.Load(layout.ConfigFile())
				if err != nil {
					return false, err
				}
				return cfg.Chat.KeepHistory, nil
			},
		})
		o.Services.Chats = store
	})
	return h, store
}

// chatBody builds the JSON of a save with one title and no messages.
func chatBody(revision int, title string) string {
	return `{"revision":` + strconv.Itoa(revision) + `,"title":"` + title + `","model":"","messages":[]}`
}

// createChat makes a conversation through the route and returns its summary.
func createChat(t *testing.T, h *harness, title string) apitypes.ConversationSummary {
	t.Helper()
	rec := h.serve(request(http.MethodPost, "/api/v1/chats", withBearer(h.token), withHost(h.host),
		withJSON(`{"title":"`+title+`","model":"","messages":[]}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/chats = %d: %s", rec.Code, rec.Body.String())
	}
	var sum apitypes.ConversationSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	return sum
}

func TestChatRoutesWithoutTheService(t *testing.T) {
	h := newHarness(t)
	routes := []*http.Request{
		request(http.MethodGet, "/api/v1/chats", withBearer(h.token), withHost(h.host)),
		request(http.MethodPost, "/api/v1/chats", withBearer(h.token), withHost(h.host), withJSON(`{}`)),
		request(http.MethodDelete, "/api/v1/chats", withBearer(h.token), withHost(h.host)),
		request(http.MethodGet, "/api/v1/chats/c-0011223344556677", withBearer(h.token), withHost(h.host)),
		request(http.MethodPut, "/api/v1/chats/c-0011223344556677", withBearer(h.token), withHost(h.host), withJSON(`{}`)),
		request(http.MethodDelete, "/api/v1/chats/c-0011223344556677", withBearer(h.token), withHost(h.host)),
		request(http.MethodGet, "/api/v1/settings/chat", withBearer(h.token), withHost(h.host)),
		request(http.MethodPut, "/api/v1/settings/chat", withBearer(h.token), withHost(h.host), withJSON(`{}`)),
	}
	for _, req := range routes {
		info := wantError(t, h.serve(req), http.StatusServiceUnavailable, "not_available")
		if info.Detail["feature"] != "chats" {
			t.Errorf("%s: detail = %v, want the feature chats", req.URL.Path, info.Detail)
		}
	}
}

func TestChatRoutesNeedASignIn(t *testing.T) {
	h, _ := newChatsHarness(t)
	routes := []*http.Request{
		request(http.MethodGet, "/api/v1/chats", withHost(h.host)),
		request(http.MethodPost, "/api/v1/chats", withHost(h.host), withJSON(`{}`)),
		request(http.MethodDelete, "/api/v1/chats", withHost(h.host)),
		request(http.MethodGet, "/api/v1/chats/c-0011223344556677", withHost(h.host)),
		request(http.MethodPut, "/api/v1/chats/c-0011223344556677", withHost(h.host), withJSON(`{}`)),
		request(http.MethodDelete, "/api/v1/chats/c-0011223344556677", withHost(h.host)),
		request(http.MethodGet, "/api/v1/settings/chat", withHost(h.host)),
		request(http.MethodPut, "/api/v1/settings/chat", withHost(h.host), withJSON(`{}`)),
	}
	for _, req := range routes {
		wantError(t, h.serve(req), http.StatusUnauthorized, "unauthorized")
	}
}

func TestAConversationIsMadeReplacedReadAndDeleted(t *testing.T) {
	h, _ := newChatsHarness(t)
	auth := func(r *http.Request) { withBearer(h.token)(r); withHost(h.host)(r) }

	rec := h.serve(request(http.MethodGet, "/api/v1/chats", auth))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"chats":[]`) {
		t.Fatalf("empty list = %d %s; want chats []", rec.Code, rec.Body.String())
	}

	sum := createChat(t, h, "first")
	if sum.Revision != 1 {
		t.Fatalf("revision = %d, want 1", sum.Revision)
	}

	rec = h.serve(request(http.MethodGet, "/api/v1/chats/"+sum.ID, auth))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET one = %d: %s", rec.Code, rec.Body.String())
	}

	rec = h.serve(request(http.MethodPut, "/api/v1/chats/"+sum.ID, auth, withJSON(chatBody(1, "renamed"))))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d: %s", rec.Code, rec.Body.String())
	}
	var next apitypes.ConversationSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &next); err != nil {
		t.Fatal(err)
	}
	if next.Revision != 2 || next.Title != "renamed" {
		t.Errorf("after PUT = %+v, want revision 2 and the new title", next)
	}

	rec = h.serve(request(http.MethodGet, "/api/v1/chats", auth))
	if !strings.Contains(rec.Body.String(), sum.ID) {
		t.Errorf("list does not hold %s: %s", sum.ID, rec.Body.String())
	}

	if rec := h.serve(request(http.MethodDelete, "/api/v1/chats/"+sum.ID, auth)); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE one = %d: %s", rec.Code, rec.Body.String())
	}
	wantError(t, h.serve(request(http.MethodGet, "/api/v1/chats/"+sum.ID, auth)), http.StatusNotFound, apitypes.CodeChatNotFound)

	createChat(t, h, "second")
	if rec := h.serve(request(http.MethodDelete, "/api/v1/chats", auth)); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE all = %d: %s", rec.Code, rec.Body.String())
	}
	rec = h.serve(request(http.MethodGet, "/api/v1/chats", auth))
	if !strings.Contains(rec.Body.String(), `"chats":[]`) {
		t.Errorf("list after DELETE all = %s", rec.Body.String())
	}
}

func TestAStaleSaveAnswers409(t *testing.T) {
	h, _ := newChatsHarness(t)
	sum := createChat(t, h, "first")
	rec := h.serve(request(http.MethodPut, "/api/v1/chats/"+sum.ID, withBearer(h.token), withHost(h.host),
		withJSON(chatBody(0, "stale"))))
	info := wantError(t, rec, http.StatusConflict, apitypes.CodeChatRevisionStale)
	if info.Detail["revision"] != float64(1) {
		t.Errorf("detail = %v, want revision 1", info.Detail)
	}
}

func TestEachChatLimitHasItsCode(t *testing.T) {
	h, _ := newChatsHarness(t)
	sum := createChat(t, h, "first")
	put := func(body string) *http.Request {
		return request(http.MethodPut, "/api/v1/chats/"+sum.ID, withBearer(h.token), withHost(h.host), withJSON(body))
	}

	titleOver := strings.Repeat("é", chats.MaxTitleRunes+1)
	rec := h.serve(put(chatBody(1, titleOver)))
	info := wantError(t, rec, http.StatusBadRequest, apitypes.CodeChatTitleTooLong)
	if info.Detail["limit"] != float64(chats.MaxTitleRunes) {
		t.Errorf("title detail = %v", info.Detail)
	}

	// A body between the store limit and the body limit gets the store code.
	big := `{"revision":1,"title":"t","model":"","messages":[{"role":"user","content":"` +
		strings.Repeat("a", 970<<10) + `"}]}`
	rec = h.serve(put(big))
	info = wantError(t, rec, http.StatusRequestEntityTooLarge, apitypes.CodeChatTooLarge)
	if info.Detail["limit_bytes"] != float64(chats.MaxConversationBytes) {
		t.Errorf("bytes detail = %v", info.Detail)
	}

	var many strings.Builder
	many.WriteString(`{"revision":1,"title":"t","model":"","messages":[`)
	for i := range chats.MaxMessages + 1 {
		if i > 0 {
			many.WriteString(",")
		}
		many.WriteString(`{"role":"user","content":"x"}`)
	}
	many.WriteString(`]}`)
	rec = h.serve(put(many.String()))
	info = wantError(t, rec, http.StatusRequestEntityTooLarge, apitypes.CodeChatTooLarge)
	if info.Detail["limit_messages"] != float64(chats.MaxMessages) {
		t.Errorf("messages detail = %v", info.Detail)
	}

	// A body over the body limit gets the code of the API.
	huge := `{"revision":1,"title":"t","model":"","messages":[{"role":"user","content":"` +
		strings.Repeat("a", 1100<<10) + `"}]}`
	wantError(t, h.serve(put(huge)), http.StatusRequestEntityTooLarge, apitypes.CodeBodyTooLarge)
}

func TestAChatIDThatSporkDidNotMakeAnswers404(t *testing.T) {
	h, _ := newChatsHarness(t)
	ids := []string{"x", "%2e%2e", "..%2F..%2Fconfig.toml", "..%5Cconfig", "c-FFFFFFFFFFFFFFFF"}
	for _, id := range ids {
		path := "/api/v1/chats/" + id
		wantError(t, h.serve(request(http.MethodGet, path, withBearer(h.token), withHost(h.host))),
			http.StatusNotFound, apitypes.CodeChatNotFound)
		wantError(t, h.serve(request(http.MethodPut, path, withBearer(h.token), withHost(h.host), withJSON(chatBody(1, "t")))),
			http.StatusNotFound, apitypes.CodeChatNotFound)
		wantError(t, h.serve(request(http.MethodDelete, path, withBearer(h.token), withHost(h.host))),
			http.StatusNotFound, apitypes.CodeChatNotFound)
	}
}

// TestTheSettingsOfAConversationTravel checks that the settings go in with a
// create, come back on a read, stay on a save without them, and that a
// refused value names its field.
func TestTheSettingsOfAConversationTravel(t *testing.T) {
	h, _ := newChatsHarness(t)
	auth := func(r *http.Request) { withBearer(h.token)(r); withHost(h.host)(r) }

	rec := h.serve(request(http.MethodPost, "/api/v1/chats", auth, withJSON(
		`{"title":"soup","model":"Demo Chat 1B","settings":{"instructions":"Answer in two sentences.","temperature":0.7,"max_tokens":null},"messages":[]}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	var sum apitypes.ConversationSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}

	read := func() apitypes.ConversationSettings {
		t.Helper()
		rec := h.serve(request(http.MethodGet, "/api/v1/chats/"+sum.ID, auth))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET = %d: %s", rec.Code, rec.Body.String())
		}
		var conv apitypes.Conversation
		if err := json.Unmarshal(rec.Body.Bytes(), &conv); err != nil {
			t.Fatal(err)
		}
		return conv.Settings
	}
	got := read()
	if got.Instructions != "Answer in two sentences." || got.Temperature == nil || *got.Temperature != 0.7 || got.MaxTokens != nil {
		t.Fatalf("settings after the create = %+v", got)
	}

	// A save without settings keeps the stored ones.
	if rec := h.serve(request(http.MethodPut, "/api/v1/chats/"+sum.ID, auth, withJSON(chatBody(1, "renamed")))); rec.Code != http.StatusOK {
		t.Fatalf("PUT without settings = %d: %s", rec.Code, rec.Body.String())
	}
	if got := read(); got.Instructions != "Answer in two sentences." || got.Temperature == nil || *got.Temperature != 0.7 {
		t.Fatalf("settings after a save without them = %+v", got)
	}

	// A temperature of 3 is refused, and the detail names the field only.
	rec = h.serve(request(http.MethodPut, "/api/v1/chats/"+sum.ID, auth, withJSON(
		`{"revision":2,"title":"renamed","model":"","settings":{"instructions":"x","temperature":3,"max_tokens":null},"messages":[]}`)))
	info := wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
	if info.Detail["field"] != "settings.temperature" {
		t.Errorf("detail = %v, want the field settings.temperature", info.Detail)
	}
	if strings.Contains(rec.Body.String(), "Answer in two sentences.") {
		t.Errorf("the refusal holds the instructions: %s", rec.Body.String())
	}
}

func TestTheRequestLogHoldsNoConversationText(t *testing.T) {
	h, _ := newChatsHarness(t)
	const marker = "marker-chat-9241"
	const instructions = "marker-instructions-7735"
	// The instructions are text of the person: no log line may hold them.
	h.serve(request(http.MethodPost, "/api/v1/chats", withBearer(h.token), withHost(h.host),
		withJSON(`{"title":"`+marker+`","model":"","settings":{"instructions":"`+instructions+`","temperature":null,"max_tokens":null},"messages":[]}`)))
	h.serve(request(http.MethodPost, "/api/v1/chats", withBearer(h.token), withHost(h.host),
		withJSON(`{"title":"refused","model":"","settings":{"instructions":"`+instructions+`","temperature":3,"max_tokens":null},"messages":[]}`)))
	sum := createChat(t, h, marker)
	h.serve(request(http.MethodPut, "/api/v1/chats/"+sum.ID, withBearer(h.token), withHost(h.host),
		withJSON(`{"revision":1,"title":"`+marker+`","model":"","messages":[{"role":"user","content":"`+marker+`"}]}`)))
	h.serve(request(http.MethodPut, "/api/v1/chats/"+sum.ID, withBearer(h.token), withHost(h.host),
		withJSON(`{"revision":0,"title":"`+marker+`","model":"","messages":[]}`)))
	h.serve(request(http.MethodPost, "/api/v1/chats", withBearer(h.token), withHost(h.host),
		withJSON(`{"title":"`+marker+`\n","model":"","messages":[]}`)))

	// A damaged file answers 500. The text of the file reaches neither the
	// response nor the log, only the reason does.
	damaged := `{"version":1,"id":"` + sum.ID + `","title":"` + marker + `","model":"",` +
		`"created_at":"` + marker + `","updated_at":"2026-12-21T09:00:00Z","revision":2,` +
		`"settings":{"instructions":"` + instructions + `"},"messages":[]}`
	if err := os.WriteFile(filepath.Join(h.layout.ChatsDir(), sum.ID+".json"), []byte(damaged), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := h.serve(request(http.MethodGet, "/api/v1/chats/"+sum.ID, withBearer(h.token), withHost(h.host)))
	wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
	if strings.Contains(rec.Body.String(), marker) {
		t.Errorf("the response holds the text of a damaged conversation: %s", rec.Body.String())
	}
	if !strings.Contains(h.logs.String(), "the conversation file is not JSON") {
		t.Errorf("the request log lacks the reason of the damaged file:\n%s", h.logs.String())
	}
	if strings.Contains(h.logs.String(), marker) || strings.Contains(h.logs.String(), instructions) {
		t.Errorf("the request log holds the text of a conversation:\n%s", h.logs.String())
	}
}

func TestChatSettingsReadAndChange(t *testing.T) {
	h, _ := newChatsHarness(t)
	sum := createChat(t, h, "kept")
	sub := h.hub.Subscribe([]string{apitypes.TopicChats}, 16)
	t.Cleanup(sub.Close)

	read := func() apitypes.ChatSettings {
		t.Helper()
		rec := h.serve(request(http.MethodGet, "/api/v1/settings/chat", withBearer(h.token), withHost(h.host)))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET settings = %d: %s", rec.Code, rec.Body.String())
		}
		var out apitypes.ChatSettings
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	put := func(body string) apitypes.ChatSettings {
		t.Helper()
		rec := h.serve(request(http.MethodPut, "/api/v1/settings/chat", withBearer(h.token), withHost(h.host), withJSON(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT settings = %d: %s", rec.Code, rec.Body.String())
		}
		var out apitypes.ChatSettings
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	if got := read(); !got.KeepHistory || got.Stored != 1 {
		t.Fatalf("default settings = %+v, want keep on and one stored", got)
	}

	if got := put(`{"keep_history":false}`); got.KeepHistory || got.Stored != 1 {
		t.Fatalf("PUT off = %+v, want keep off and one stored", got)
	}
	cfg, err := config.Load(h.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Chat.KeepHistory {
		t.Error("the config file holds keep_history true after the PUT")
	}
	if _, err := os.Stat(filepath.Join(h.layout.ChatsDir(), sum.ID+".json")); err != nil {
		t.Errorf("turning the keeping off removed the conversation file: %v", err)
	}
	wantError(t, h.serve(request(http.MethodPost, "/api/v1/chats", withBearer(h.token), withHost(h.host),
		withJSON(`{"title":"refused","model":"","messages":[]}`))), http.StatusConflict, apitypes.CodeChatHistoryOff)

	if got := len(sub.Events()); got != 1 {
		t.Errorf("events after the change = %d, want 1", got)
	}
	put(`{"keep_history":false}`)
	if got := len(sub.Events()); got != 1 {
		t.Errorf("a PUT with the same value sent an event: %d events", got)
	}
}
