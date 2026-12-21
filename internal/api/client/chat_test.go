package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// TestChatStream checks the request, the streamed body, the error shapes, and
// the end of the body when the context ends.
func TestChatStream(t *testing.T) {
	const sse = "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hi\"}}]}\n\ndata: [DONE]\n\n"
	tests := []struct {
		name     string
		status   int
		body     string
		wantCode string
		wantMsg  string
	}{
		{name: "a streamed answer", status: http.StatusOK, body: sse},
		{
			name: "an OpenAI error with a code", status: http.StatusBadRequest,
			body:     `{"error":{"message":"The model is not loaded.","type":"invalid_request_error","code":"model_not_loaded"}}`,
			wantCode: "model_not_loaded", wantMsg: "The model is not loaded.",
		},
		{
			name: "an OpenAI error with a null code", status: http.StatusServiceUnavailable,
			body:     `{"error":{"message":"The engine is down.","type":"server_error","code":null}}`,
			wantCode: "server_error", wantMsg: "The engine is down.",
		},
		{
			name: "an admin error", status: http.StatusServiceUnavailable,
			body:     `{"error":{"code":"not_available","message":"The chat is not available.","detail":{"service":"chat"}}}`,
			wantCode: "not_available", wantMsg: "The chat is not available.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
				if answerPing(w, r) {
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			})
			c := newClient(t, stubLayout(t, s.addr))
			body, err := c.ChatStream(testContext(t), apitypes.ChatRequest{
				Model:    "mirepoix-9b",
				Messages: []apitypes.ChatMessage{{Role: "user", Content: "hello"}},
				Stream:   true,
			})
			// The stub reads the body before the handler runs, so the request
			// it kept is the one to check.
			var chat *seen
			for _, req := range s.seen() {
				if req.path == "/api/v1/chat/completions" {
					chat = &req
				}
			}
			if chat == nil {
				t.Fatal("the stub got no chat request")
			}
			var sent apitypes.ChatRequest
			_ = json.Unmarshal([]byte(chat.body), &sent)
			if chat.method != http.MethodPost || chat.header.Get("Accept") != "text/event-stream" {
				t.Errorf("request = %s, accept = %q", chat.method, chat.header.Get("Accept"))
			}
			if sent.Model != "mirepoix-9b" || !sent.Stream {
				t.Errorf("sent = %+v", sent)
			}
			if tt.wantCode == "" {
				if err != nil {
					t.Fatalf("ChatStream: %v", err)
				}
				got, rerr := io.ReadAll(body)
				body.Close()
				if rerr != nil || string(got) != tt.body {
					t.Errorf("body = %q, %v", got, rerr)
				}
				return
			}
			var ce *client.Error
			if !errors.As(err, &ce) {
				t.Fatalf("error = %v, want a *client.Error", err)
			}
			if ce.Status != tt.status || ce.Code != tt.wantCode || ce.Message != tt.wantMsg {
				t.Errorf("error = %d %q %q, want %d %q %q", ce.Status, ce.Code, ce.Message, tt.status, tt.wantCode, tt.wantMsg)
			}
		})
	}
}

// TestChatStreamCancelEndsTheBody checks that a cancel of the context ends a
// body that is still open, and does not wait for the daemon.
func TestChatStreamCancelEndsTheBody(t *testing.T) {
	s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"choices\":[]}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	c := newClient(t, stubLayout(t, s.addr))
	ctx, cancel := context.WithCancel(testContext(t))
	body, err := c.ChatStream(ctx, apitypes.ChatRequest{Model: "m", Messages: []apitypes.ChatMessage{{Role: "user", Content: "x"}}, Stream: true})
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	defer body.Close()
	buf := make([]byte, 64)
	if _, err := body.Read(buf); err != nil && !strings.Contains(err.Error(), "EOF") {
		t.Fatalf("first read: %v", err)
	}
	cancel()
	if _, err := io.ReadAll(body); err == nil {
		t.Error("the body went on after the cancel")
	}
}
