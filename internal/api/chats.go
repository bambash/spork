package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/chats"
	"github.com/bambash/spork/internal/config"
)

// chatsFeature is the name of the conversations in Meta.Features.
const chatsFeature = "chats"

// Chats is what the API asks of the conversations of the workbench Chat.
// *chats.Store has these methods. A refusal is a *chats.Error, and an ID that
// names no conversation is the code chat_not_found.
type Chats interface {
	// List returns the conversations, the newest change first.
	List(ctx context.Context) (apitypes.ConversationList, error)
	// Get returns one conversation with its messages.
	Get(ctx context.Context, id string) (apitypes.Conversation, error)
	// Create makes a conversation.
	Create(ctx context.Context, req apitypes.ConversationCreateRequest) (apitypes.ConversationSummary, error)
	// Replace saves the title and the messages of a conversation.
	Replace(ctx context.Context, id string, req apitypes.ConversationSaveRequest) (apitypes.ConversationSummary, error)
	// Delete removes one conversation.
	Delete(ctx context.Context, id string) error
	// DeleteAll removes every conversation.
	DeleteAll(ctx context.Context) error
	// Stored returns the number of conversations in the store.
	Stored(ctx context.Context) (int, error)
	// KeepChanged tells the open pages that the setting changed.
	KeepChanged()
}

// chatStatus returns the status of the answer for a code of the conversation
// routes. It returns false for a code that is no code of these routes.
func chatStatus(code string) (int, bool) {
	switch code {
	case apitypes.CodeChatNotFound:
		return http.StatusNotFound, true
	case apitypes.CodeChatRevisionStale, apitypes.CodeChatHistoryOff, apitypes.CodeChatStoreFull:
		return http.StatusConflict, true
	case apitypes.CodeChatTooLarge:
		return http.StatusRequestEntityTooLarge, true
	case apitypes.CodeChatTitleTooLong, apitypes.CodeInvalidRequest:
		return http.StatusBadRequest, true
	}
	return 0, false
}

// writeChatError answers for an error of the conversations. A refusal with a
// code of these routes goes to the caller with its code, its message and its
// detail. Every other error is a failure of the daemon.
func writeChatError(w http.ResponseWriter, err error, failure string) {
	var refusal *chats.Error
	if errors.As(err, &refusal) {
		if status, ok := chatStatus(refusal.Code); ok {
			WriteErrorDetail(w, status, refusal.Code, refusal.Message, refusal.Detail)
			return
		}
	}
	writeFailure(w, err, failure)
}

// handleChats answers GET /api/v1/chats.
func (s *Server) handleChats(w http.ResponseWriter, r *http.Request) {
	service := s.services.Chats
	if service == nil {
		writeNotAvailable(w, chatsFeature)
		return
	}
	list, err := service.List(r.Context())
	if err != nil {
		writeChatError(w, err, "Spork could not list the conversations.")
		return
	}
	WriteJSON(w, http.StatusOK, list)
}

// handleChatCreate answers POST /api/v1/chats with the new conversation.
func (s *Server) handleChatCreate(w http.ResponseWriter, r *http.Request) {
	service := s.services.Chats
	if service == nil {
		writeNotAvailable(w, chatsFeature)
		return
	}
	var in apitypes.ConversationCreateRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	sum, err := service.Create(r.Context(), in)
	if err != nil {
		writeChatError(w, err, "Spork could not save the conversation.")
		return
	}
	WriteJSON(w, http.StatusCreated, sum)
}

// handleChatsDelete answers DELETE /api/v1/chats: it deletes every
// conversation.
func (s *Server) handleChatsDelete(w http.ResponseWriter, r *http.Request) {
	service := s.services.Chats
	if service == nil {
		writeNotAvailable(w, chatsFeature)
		return
	}
	if err := service.DeleteAll(r.Context()); err != nil {
		writeChatError(w, err, "Spork could not delete the conversations.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleChatGet answers GET /api/v1/chats/{id}. The ID goes to the store as
// it is: the store answers 404 for every ID that it did not make, so the path
// is never read as a file name.
func (s *Server) handleChatGet(w http.ResponseWriter, r *http.Request) {
	service := s.services.Chats
	if service == nil {
		writeNotAvailable(w, chatsFeature)
		return
	}
	conv, err := service.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeChatError(w, err, "Spork could not read the conversation.")
		return
	}
	WriteJSON(w, http.StatusOK, conv)
}

// handleChatPut answers PUT /api/v1/chats/{id} with the summary after the
// save.
func (s *Server) handleChatPut(w http.ResponseWriter, r *http.Request) {
	service := s.services.Chats
	if service == nil {
		writeNotAvailable(w, chatsFeature)
		return
	}
	var in apitypes.ConversationSaveRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	sum, err := service.Replace(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeChatError(w, err, "Spork could not save the conversation.")
		return
	}
	WriteJSON(w, http.StatusOK, sum)
}

// handleChatDelete answers DELETE /api/v1/chats/{id}.
func (s *Server) handleChatDelete(w http.ResponseWriter, r *http.Request) {
	service := s.services.Chats
	if service == nil {
		writeNotAvailable(w, chatsFeature)
		return
	}
	if err := service.Delete(r.Context(), r.PathValue("id")); err != nil {
		writeChatError(w, err, "Spork could not delete the conversation.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleChatSettings answers GET /api/v1/settings/chat.
func (s *Server) handleChatSettings(w http.ResponseWriter, r *http.Request) {
	service := s.services.Chats
	if service == nil {
		writeNotAvailable(w, chatsFeature)
		return
	}
	cfg, err := config.Load(s.configFile)
	if err != nil {
		writeControlSettingsError(w, err, "Spork could not read the conversation setting.")
		return
	}
	s.writeChatSettings(w, r, service, cfg.Chat.KeepHistory)
}

// handleChatSettingsPut sets chat.keep_history. The store reads the value at
// each call, so no restart is needed. A value that does not change sends no
// event.
func (s *Server) handleChatSettingsPut(w http.ResponseWriter, r *http.Request) {
	service := s.services.Chats
	if service == nil {
		writeNotAvailable(w, chatsFeature)
		return
	}
	var in apitypes.ChatSettingsRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	changed := false
	if _, err := config.Update(r.Context(), s.configFile, func(c *config.Config) error {
		if c.Chat.KeepHistory == in.KeepHistory {
			return config.ErrNoChange
		}
		c.Chat.KeepHistory = in.KeepHistory
		changed = true
		return nil
	}); err != nil {
		writeControlSettingsError(w, err, "Spork could not save the conversation setting.")
		return
	}
	s.log.InfoContext(r.Context(), "the keeping of conversations is changed", "keep_history", in.KeepHistory)
	if changed {
		service.KeepChanged()
	}
	s.writeChatSettings(w, r, service, in.KeepHistory)
}

// writeChatSettings answers the two settings routes. The count of the store
// is in the answer also with the setting off.
func (s *Server) writeChatSettings(w http.ResponseWriter, r *http.Request, service Chats, keep bool) {
	stored, err := service.Stored(r.Context())
	if err != nil {
		writeChatError(w, err, "Spork could not count the conversations.")
		return
	}
	WriteJSON(w, http.StatusOK, apitypes.ChatSettings{KeepHistory: keep, Stored: stored})
}
