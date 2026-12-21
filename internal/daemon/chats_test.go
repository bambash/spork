package daemon

import (
	"errors"
	"net/http"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// TestConversationsOutliveTheDaemon saves a conversation, stops the daemon,
// starts it again on the same home, and reads the same conversation.
func TestConversationsOutliveTheDaemon(t *testing.T) {
	opts := testOptions(t)
	first := start(t, opts)
	c := newClient(t, opts.Layout)
	ctx := callContext(t)

	var sum apitypes.ConversationSummary
	if err := c.Do(ctx, http.MethodPost, "/api/v1/chats", apitypes.ConversationCreateRequest{
		Title:    "kept across a restart",
		Model:    "model-a",
		Messages: []apitypes.ConversationMessage{{Role: apitypes.ConversationRoleUser, Content: "hello"}},
	}, &sum); err != nil {
		t.Fatalf("POST /api/v1/chats: %v", err)
	}
	c.Close()
	if err := first.stop(t); err != nil {
		t.Fatalf("stop: %v", err)
	}

	second := start(t, opts)
	defer func() {
		if err := second.stop(t); err != nil {
			t.Errorf("stop the second daemon: %v", err)
		}
	}()
	c = newClient(t, opts.Layout)
	var got apitypes.Conversation
	if err := c.Do(callContext(t), http.MethodGet, "/api/v1/chats/"+sum.ID, nil, &got); err != nil {
		t.Fatalf("GET after the restart: %v", err)
	}
	if got.Title != "kept across a restart" || got.Model != "model-a" || got.Revision != 1 ||
		len(got.Messages) != 1 || got.Messages[0].Content != "hello" {
		t.Errorf("conversation after the restart = %+v", got)
	}
}

// TestTheConfigFileTurnsTheHistoryOff changes chat.keep_history in the config
// file while the daemon runs. The next save is refused without a restart.
func TestTheConfigFileTurnsTheHistoryOff(t *testing.T) {
	opts := testOptions(t)
	d := start(t, opts)
	defer func() {
		if err := d.stop(t); err != nil {
			t.Errorf("stop: %v", err)
		}
	}()
	c := newClient(t, opts.Layout)
	t.Cleanup(c.Close)
	ctx := callContext(t)

	if _, err := config.Update(ctx, opts.Layout.ConfigFile(), func(cfg *config.Config) error {
		cfg.Chat.KeepHistory = false
		return nil
	}); err != nil {
		t.Fatalf("config.Update: %v", err)
	}

	err := c.Do(ctx, http.MethodPost, "/api/v1/chats", apitypes.ConversationCreateRequest{
		Title: "refused", Messages: []apitypes.ConversationMessage{},
	}, &apitypes.ConversationSummary{})
	var apiErr *client.Error
	if !errors.As(err, &apiErr) || apiErr.Code != apitypes.CodeChatHistoryOff {
		t.Fatalf("POST with the setting off = %v, want the code %s", err, apitypes.CodeChatHistoryOff)
	}
}
